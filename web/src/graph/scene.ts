import { DirectedGraph } from "graphology";
import Sigma from "sigma";
import { extremityArrow, layerDashed, pathLine, pathLoop, sdfCircle, sdfDiamond, sdfSquare, sdfTriangle, type FragmentLayer } from "sigma/rendering";
import type { Confidence, GraphNode } from "../api";
import type { GraphColors } from "../theme";
import type { SizeBy } from "../viewState";
import { markOf, type Grouping, type Mark } from "./grouping";
import { lessMotion } from "../theme";
import { boundingBox, chainPositions, ForceLayout, initialPositions, layeredPositions, listPositions, positionsAround, removeOverlaps, shelfPositions, type Columns, type Point } from "./layout";
import { edgeWeights, isFixed, isList, multiplicity, type LoadedGraph } from "./model";
import { canvasLabels, cutName, fullName, splitName, type PackageNames } from "./names";

type NodeAttributes = Point & {
  size: number;
  color: string;
  core: string; // the inside; other than color for hollow nodes
  dimColor: string;
  dimCore: string;
  shape: "circle" | "diamond" | "square" | "triangle";
  label: string;
};
type EdgeAttributes = {
  size: number;
  color: string;
  opacity: number;
  dash: number;
  gap: number;
  head: string;
  litColor: string;
  litSize: number;
  litOpacity: number;
};

export type Appearance = { grouping: Grouping; names: PackageNames; sizeBy: SizeBy; colors: GraphColors };
export type Filters = { typeOnly: boolean; isolated: boolean };
export type Hover = { node: GraphNode; x: number; y: number };

type Callbacks = {
  onHover: (hover: Hover | undefined) => void;
  onSelect: (id: string) => void; // "" for the background
  onExpand: (id: string) => void;
  onLayout: (running: boolean) => void;
};

// Sigma splits a leading weight off this.
const LABEL_FONT = '500 Inter, "Segoe UI", system-ui, sans-serif';
// The layer draws nothing where the gap is zero, so solid means one endless dash.
const SOLID = { dash: 100_000, gap: 0.2 };
const DASHED = { dash: 5, gap: 4 };
const shapes: Record<Mark, NodeAttributes["shape"]> = { disc: "circle", soft: "circle", ring: "circle", diamond: "diamond", square: "square", triangle: "triangle" };
// Ink of a call by how sure it is; dashes set the least sure ones apart as well.
const callInk: Record<Confidence, { opacity: number; size: number }> = {
  exact: { opacity: 1, size: 1 },
  import: { opacity: 0.6, size: 0.75 },
  name: { opacity: 0.6, size: 0.75 },
};
const CAMERA_HOME = { x: 0.5, y: 0.5, angle: 0, ratio: 1 };
const FIT_PADDING = 48;
// Columns reach into the corners: room for the bar above, and for the controls.
const COLUMNS_PADDING = { top: 72, right: 60 };
const MAX_COLUMN_SCALE = 1.25; // pixels per unit
const RESULT_PADDING = { top: 72, right: 110 };
const LABEL_SIZE = 11.5;
const FOCUS_LABEL_SIZE = 13;
const LABEL_MARGIN = 3; // between a node and its label
const LABEL_SPACING = { x: 10, y: 5 }; // kept free between labels
const RING_WIDTH = 3;
const MIN_LABELED_SIZE = 5.5;
const MAX_NEIGHBOR_LABELS = 30;
const PATH_WIDTH = 2.4;
const CROWD = 120; // more edges than this around a node are drawn thinner

// Going back to an earlier view of a repo restores its picture; a new view of the
// same repo starts from the last one, so that files stay roughly where they were.
const settledViews = new Map<string, Map<string, Point>>();
const lastPositions = new Map<string, Map<string, Point>>();

/** Fills a node, or with another colour for the core draws it as a ring. */
function layerRing(): FragmentLayer {
  const color = (name: string, source: string) => ({
    name,
    size: 4 as const,
    type: WebGL2RenderingContext.UNSIGNED_BYTE,
    normalized: true,
    source,
  });
  return {
    name: "ring",
    uniforms: [],
    attributes: [color("ringColor", "color"), color("coreColor", "core")],
    glsl: `
vec4 layer_ring(vec4 v_ringColor, vec4 v_coreColor) {
  float width = min(${RING_WIDTH.toFixed(1)} * context.pixelToUV, 0.45 * context.shapeSize);
  float inside = smoothstep(-context.aaWidth, context.aaWidth, -context.sdf - width);
  return mix(v_ringColor, v_coreColor, inside);
}
`,
  };
}

function createSigma(container: HTMLElement, colors: GraphColors) {
  return new Sigma(new DirectedGraph<NodeAttributes, EdgeAttributes>(), container, {
    settings: {
      stagePadding: FIT_PADDING,
      itemSizesReference: "screen",
      enableCameraRotation: false,
      nodePickingPadding: 4,
      minCameraRatio: 0.02,
      maxCameraRatio: 4,
      minEdgeThickness: 0.6,
      zoomDuration: 180,
    },
    primitives: {
      nodes: {
        shapes: [sdfCircle(), sdfDiamond(), sdfSquare(), sdfTriangle()],
        variables: { core: { type: "color", default: "#000000" } },
        layers: [layerRing()],
        label: { margin: LABEL_MARGIN },
      },
      edges: {
        paths: [pathLine(), pathLoop()],
        extremities: [extremityArrow({ lengthRatio: 5, widthRatio: 4 })],
        variables: { dash: { type: "number", default: 0 }, gap: { type: "number", default: 0 } },
        layers: [
          layerDashed({
            dashSize: { attribute: "dash", default: 0, mode: "pixels" },
            gapSize: { attribute: "gap", default: 0, mode: "pixels" },
            align: 1, // puts the seam of a "solid" edge under its arrow
          }),
        ],
      },
    },
    customNodeState: { dim: false, lit: false, focus: false, labeled: false },
    customEdgeState: { dim: false, lit: false, crowded: false },
    styles: styles(colors),
  });
}

/**
 * Only attribute bindings and state conditions, no functions: sigma can then
 * update just the nodes and edges whose state changed, and skips restyling the
 * whole graph while panning.
 */
function styles(colors: GraphColors) {
  return {
    nodes: [
      {
        x: { attribute: "x" },
        y: { attribute: "y" },
        size: { attribute: "size", defaultValue: 3 },
        color: { attribute: "color", defaultValue: colors.other },
        core: { attribute: "core", defaultValue: colors.other },
        shape: { attribute: "shape", defaultValue: "circle" },
        label: { attribute: "label" },
        labelColor: colors.label,
        labelSize: LABEL_SIZE,
        labelFont: LABEL_FONT,
        labelBackgroundColor: colors.surface + "b0",
        labelBackgroundPadding: 1,
        // Sigma limits labels per area but lets them overlap; see placeLabels.
        labelVisibility: { whenState: "labeled" as const, then: "visible" as const, else: "hidden" as const },
        cursor: "pointer",
        visibility: { whenState: "isHidden" as const, then: "hidden" as const, else: "visible" as const },
        depth: "nodes" as const,
      },
      {
        whenState: "dim" as const,
        then: { color: { attribute: "dimColor" }, core: { attribute: "dimCore" } },
      },
      { whenState: "lit" as const, then: { depth: "topNodes" as const, labelColor: colors.ink } },
      {
        whenState: "focus" as const,
        then: {
          labelColor: colors.ink,
          labelSize: FOCUS_LABEL_SIZE,
          zIndex: 1,
          backdropVisibility: "visible" as const,
          backdropColor: colors.surface,
          backdropShadowBlur: 0,
          backdropPadding: 4,
          backdropBorderColor: colors.ink,
          backdropBorderWidth: 1.5,
          backdropArea: "node" as const,
        },
      },
    ],
    edges: [
      {
        path: "straight",
        selfLoopPath: "loop",
        size: { attribute: "size", defaultValue: 1 },
        color: { attribute: "color", defaultValue: colors.edge },
        opacity: { attribute: "opacity", defaultValue: 1 },
        head: { attribute: "head", defaultValue: "none" },
        dash: { attribute: "dash", defaultValue: 0 },
        gap: { attribute: "gap", defaultValue: 0 },
        visibility: { whenState: "isHidden" as const, then: "hidden" as const, else: "visible" as const },
        depth: "edges" as const,
      },
      { whenState: "dim" as const, then: { visibility: "hidden" as const } },
      {
        whenState: "lit" as const,
        then: { color: { attribute: "litColor" }, opacity: { attribute: "litOpacity" }, size: { attribute: "litSize" }, head: "arrow", depth: "topEdges" as const },
      },
      { whenState: "crowded" as const, then: { opacity: 0.4 } },
    ],
  };
}

/** Owns the graphology graph, its renderer and its layout. */
export class Scene {
  private readonly sigma: ReturnType<typeof createSigma>;
  private readonly layout: ForceLayout;
  private data?: LoadedGraph;
  private appearance?: Appearance;
  private filters: Filters = { typeOnly: true, isolated: true };
  private selected = "";
  private hovered = "";
  private legendGroup = "";
  /** What the camera returns to when the layout ends; nothing once the user moved it. */
  private cameraGoal: { node?: string } | undefined = {};
  private readonly resize: ResizeObserver;
  private refit = 0;
  private focus = "";
  /** The nodes that may have a label, most important first. */
  private labelCandidates: string[] = [];
  private labelLimit = Infinity;
  private labeled = new Set<string>();
  private labelsStale = false;
  /** Set if the nodes are in columns, which marks and labels have to fit into. */
  private columns?: Columns;
  private columnScale = 0; // pixels per unit that they are made for
  private labels = new Map<string, string>(); // in full
  private readonly sizes = new Map<string, number>(); // of the marks if there is room
  private readonly labelWidths = new Map<string, number>();
  private readonly textMeasure = document.createElement("canvas").getContext("2d")!;

  constructor(
    container: HTMLElement,
    colors: GraphColors,
    private readonly callbacks: Callbacks,
  ) {
    this.sigma = createSigma(container, colors);
    this.layout = new ForceLayout(
      (positions, settled) => {
        if (settled) {
          this.separate(positions);
          this.settle(positions);
        }
        this.move(positions);
      },
      (running) => {
        if (!running && this.cameraGoal) {
          if (this.cameraGoal.node) this.flyTo(this.cameraGoal.node);
          else this.fit();
        }
        callbacks.onLayout(running);
      },
    );
    const touch = () => {
      this.cameraGoal = undefined;
    };
    container.addEventListener("wheel", touch, { passive: true });
    this.sigma
      .on("enterNode", ({ node }) => this.setHover(node))
      .on("leaveNode", () => this.setHover(""))
      .on("downStage", touch)
      .on("clickNode", ({ node }) => callbacks.onSelect(node))
      .on("clickStage", () => callbacks.onSelect(""))
      .on("doubleClickNode", ({ node, preventSigmaDefault }) => {
        preventSigmaDefault();
        callbacks.onExpand(node);
      });
    this.sigma.getCamera().on("updated", () => {
      this.labelsStale = true;
      this.reportHover();
    });
    this.sigma.on("resize", () => {
      this.labelsStale = true;
    });
    // Positions on screen are only up to date after rendering.
    this.sigma.on("afterRender", () => this.labelsStale && !this.fitIntoColumns() && this.placeLabels());
    this.resize = new ResizeObserver(() => {
      if (container.offsetWidth === 0 || container.offsetHeight === 0) return;
      this.sigma.resize();
      clearTimeout(this.refit);
      // The drawer takes room from the canvas; a view that the user chose stays.
      this.refit = window.setTimeout(() => {
        if (!this.data || !this.cameraGoal || this.cameraGoal.node || this.layout.running) return;
        if (this.columns) this.move(this.arrange(this.data));
        this.fit();
      }, 150);
    });
    this.resize.observe(container);
  }

  kill() {
    this.resize.disconnect();
    clearTimeout(this.refit);
    this.layout.stop();
    this.sigma.kill();
  }

  private get graph() {
    return this.sigma.getGraph() as DirectedGraph<NodeAttributes, EdgeAttributes>;
  }

  /** Shows a graph. The same key means that nodes were added to the current one. */
  show(data: LoadedGraph, appearance: Appearance) {
    const restyled = this.appearance !== appearance;
    if (this.data === data) {
      if (restyled) this.setAppearance(appearance);
      return;
    }
    const added = this.data?.key === data.key;
    this.data = data;
    this.appearance = appearance;
    if (added) this.addNodes(data);
    else this.replaceGraph(data);
  }

  private replaceGraph(data: LoadedGraph) {
    this.layout.stop();
    this.hovered = "";
    this.callbacks.onHover(undefined);

    this.labels = canvasLabels(data.nodes, this.appearance!.names);
    this.columns = undefined;
    if (isFixed(data)) {
      const fixed = this.arrange(data);
      this.shelve(data, fixed);
      this.draw(data, fixed);
      this.fit();
      return;
    }
    const settled = settledViews.get(data.view);
    const last = data.kind === "result" ? undefined : lastPositions.get(data.repo);
    const connected = this.connectedIds(data);
    const familiar = last !== undefined && connected.filter((id) => last.has(id)).length > connected.length * 0.9;
    const positions = new Map(settled ?? initialPositions(data));
    if (!settled && familiar) for (const id of connected) positions.set(id, last.get(id) ?? { x: 0, y: 0 });
    this.shelve(data, positions);
    this.draw(data, positions);
    if (settled) {
      this.settle(settled);
      this.fit();
    } else this.startLayout();
  }

  /** Puts a chain, or what is around the root, into columns. */
  private arrange(data: LoadedGraph): Map<string, Point> {
    const { width, height } = this.sigma.getDimensions();
    const frame = {
      width: Math.max(300, width - FIT_PADDING - COLUMNS_PADDING.right),
      height: Math.max(120, height - FIT_PADDING - COLUMNS_PADDING.top),
      labelWidth: (id: string) => this.labelWidth(this.labels.get(id)!) * (id === data.root ? FOCUS_LABEL_SIZE : LABEL_SIZE),
    };
    const chain = data.highlight?.chain;
    this.columns = chain ? chainPositions(chain, frame) : isList(data) ? listPositions([...data.nodes.keys()], frame) : layeredPositions(data, data.root!, frame);
    this.columnScale = 0;
    return new Map(this.columns.positions);
  }

  private draw(data: LoadedGraph, positions: Map<string, Point>) {
    const graph = new DirectedGraph<NodeAttributes, EdgeAttributes>();
    for (const n of data.nodes.values()) graph.addNode(n.id, this.nodeAttributes(n, positions.get(n.id)!));
    for (const e of data.edges.values()) graph.addDirectedEdgeWithKey(e.id, e.source, e.target, this.edgeAttributes(e.id));
    // Setting the graph may render, and then nothing may refer to old nodes.
    this.labeled.clear();
    this.labelCandidates = [];
    this.focus = "";
    this.sigma.setCustomBBox(null);
    this.sigma.setGraph(graph);
    this.sigma.setNodesState(graph.nodes(), { labeled: false });
    this.setAppearance(this.appearance!);
    this.applyFilters();
    this.cameraGoal = {};
    this.sigma.getCamera().setState(CAMERA_HOME);
  }

  private addNodes(data: LoadedGraph) {
    const graph = this.graph;
    const fresh = [...data.nodes.values()].filter((n) => !graph.hasNode(n.id));
    const origin = data.origin && graph.hasNode(data.origin) ? graph.getNodeAttributes(data.origin) : { x: 0, y: 0 };
    const box = this.sigma.getBBox();
    const spacing = (box.x[1] - box.x[0]) / 90;
    const positions = positionsAround(origin, fresh.map((n) => n.id), spacing);
    // Otherwise the new extent would rescale the view under the reader.
    this.sigma.setCustomBBox(box);
    for (const n of fresh) graph.addNode(n.id, this.nodeAttributes(n, positions.get(n.id)!));
    for (const e of data.edges.values()) {
      if (!graph.hasEdge(e.id)) graph.addDirectedEdgeWithKey(e.id, e.source, e.target, this.edgeAttributes(e.id));
    }
    this.setAppearance(this.appearance!);
    this.applyFilters();
  }

  private connectedIds(data: LoadedGraph): string[] {
    const ids = new Set<string>();
    for (const e of data.edges.values()) if (e.source !== e.target) ids.add(e.source).add(e.target);
    return [...ids];
  }

  private shelve(data: LoadedGraph, positions: Map<string, Point>) {
    const isolated = [...data.nodes.values()].filter((n) => !positions.has(n.id));
    isolated.sort((a, b) => fullName(a).localeCompare(fullName(b)));
    shelfPositions(isolated, positions, data.kind === "result" ? 5 : undefined);
  }

  private move(connected: Map<string, Point>) {
    const positions = new Map(connected);
    this.shelve(this.data!, positions);
    this.graph.updateEachNodeAttributes(
      (id, attr) => {
        const p = positions.get(id);
        return p ? { ...attr, x: p.x, y: p.y } : attr;
      },
      { attributes: ["x", "y"] },
    );
    this.labelsStale = true;
  }

  /** Pushes overlapping nodes apart, by their size on screen when all fit in view. */
  private separate(positions: Map<string, Point>) {
    const { width, height } = this.sigma.getDimensions();
    const box = boundingBox(positions.values());
    const unitsPerPixel = Math.max(
      (box.x2 - box.x1) / Math.max(1, width - 2 * FIT_PADDING),
      (box.y2 - box.y1) / Math.max(1, height - 2 * FIT_PADDING),
    );
    removeOverlaps(positions, (id) => (this.graph.getNodeAttribute(id, "size") + 1) * unitsPerPixel);
  }

  /** Keeps the positions of the connected files; the others only fill the shelf. */
  private settle(positions: Map<string, Point>) {
    settledViews.set(this.data!.view, positions);
    if (this.data!.kind !== "result") lastPositions.set(this.data!.repo, positions);
  }

  private startLayout() {
    const data = this.data;
    if (!data) return;
    this.sigma.setCustomBBox(null);
    const connected = new Set(this.connectedIds(data));
    const positions = new Map<string, Point>();
    this.graph.forEachNode((id, { x, y }) => connected.has(id) && positions.set(id, { x, y }));
    this.layout.start(data, positions);
  }

  toggleLayout() {
    if (this.layout.running) this.layout.stop();
    else this.startLayout();
  }

  // Appearance

  private nodeAttributes(n: GraphNode, p: Point): NodeAttributes {
    return { ...p, size: 3, color: "", core: "", dimColor: "", dimCore: "", shape: shapes[markOf(n)], label: n.label };
  }

  private edgeAttributes(id: string): EdgeAttributes {
    const { typeOnly, confidence } = this.data!.edges.get(id)!;
    const dashed = typeOnly || confidence === "name";
    return { size: 1, color: "", litColor: "", litSize: 1, opacity: 1, litOpacity: 0.9, head: "none", ...(dashed ? DASHED : SOLID) };
  }

  private setAppearance(appearance: Appearance) {
    const data = this.data!;
    this.appearance = appearance;
    const { grouping, sizeBy, colors } = appearance;
    const values: Record<SizeBy, (n: GraphNode) => number> = {
      degree: (n) => n.inDegree + n.outDegree,
      in: (n) => n.inDegree,
      out: (n) => n.outDegree,
      files: (n) => n.files ?? 0,
      loc: (n) => n.loc,
    };
    const value = values[sizeBy];
    let max = 1;
    for (const n of data.nodes.values()) max = Math.max(max, value(n));
    const order = data.nodes.size;
    // Smaller marks in larger graphs; area is proportional to the value.
    const smallest = clamp(6.5 - Math.log2(order) * 0.42, 2, 4.5);
    const largest = clamp(24 - Math.log2(order) * 1.1, 12, 17);

    this.labels = canvasLabels(data.nodes, appearance.names);
    this.columnScale = 0;
    this.sizes.clear();
    const color = new Map<string, string>();
    this.sigma.setStyles(styles(colors) as Parameters<typeof this.sigma.setStyles>[0]);
    this.graph.updateEachNodeAttributes(
      (id, attr) => {
        const n = data.nodes.get(id)!;
        const slot = grouping.slotOf(n);
        const c = slot === null ? colors.other : colors.series[slot];
        color.set(id, c);
        const dimColor = mix(c, colors.surface, 0.82);
        const mark = markOf(n);
        const core = (color: string) => (mark === "disc" ? color : mark === "soft" ? mix(color, colors.surface, 0.55) : colors.surface);
        this.sizes.set(id, smallest + (largest - smallest) * Math.sqrt(value(n) / max));
        return {
          ...attr,
          size: this.sizes.get(id)!,
          color: c,
          core: core(c),
          dimColor,
          dimCore: core(dimColor),
          label: this.labels.get(id)!,
        };
      },
      { attributes: ["size", "color", "core", "dimColor", "dimCore", "label"] },
    );

    const edges = this.graph.size;
    const opacity = clamp(12 / Math.sqrt(edges), 0.1, data.root ? 0.85 : 0.6);
    const weights = edgeWeights(data.edges.values());
    const arrows = edges <= 1500;
    this.graph.updateEachEdgeAttributes(
      (id, attr, source, target) => {
        // An import of a whole package shares the ink of one import, or dense
        // Go graphs turn into fog.
        const e = data.edges.get(id)!;
        const weight = multiplicity(e);
        const ink = e.confidence ? callInk[e.confidence] : { opacity: e.typeOnly ? 0.7 : 1, size: 1 };
        const share = edges > 1000 && !weight ? Math.max(0.35, Math.sqrt(weights.get(id)!)) : 1;
        const sameGroup = color.get(source) === color.get(target);
        const onPath = data.path?.has(id);
        const size = onPath ? PATH_WIDTH : (edges > 4000 ? 0.7 : 1) * ink.size * (weight ? 0.8 + 0.5 * Math.min(6, Math.log2(weight)) : 1);
        return {
          ...attr,
          // Links between groups are neutral, so that the groups stand out.
          color: onPath ? mix(color.get(source)!, colors.ink, 0.35) : sameGroup ? color.get(source)! : colors.edge,
          litColor: mix(color.get(source)!, colors.ink, 0.35),
          opacity: onPath ? 0.95 : opacity * share * ink.opacity,
          litOpacity: e.confidence ? 0.95 * ink.opacity : 0.9,
          size,
          litSize: weight ? Math.max(1.2, size) : Math.max(1.4, size),
          head: arrows || onPath ? "arrow" : "none",
        };
      },
      { attributes: ["color", "litColor", "litSize", "litOpacity", "opacity", "size", "head"] },
    );
    this.highlight();
  }

  setFilters(filters: Filters) {
    this.filters = filters;
    if (this.data) this.applyFilters();
  }

  private applyFilters() {
    const { edges } = this.data!;
    const connected = new Set<string>();
    const [shownEdges, hiddenEdges]: string[][] = [[], []];
    this.graph.forEachEdge((id, _, source, target) => {
      if (!this.filters.typeOnly && edges.get(id)!.typeOnly) {
        hiddenEdges.push(id);
        return;
      }
      shownEdges.push(id);
      if (source !== target) connected.add(source).add(target);
    });
    const [shownNodes, hiddenNodes]: string[][] = [[], []];
    this.graph.forEachNode((id) => (this.filters.isolated || connected.has(id) ? shownNodes : hiddenNodes).push(id));
    this.sigma
      .setEdgesState(shownEdges, { isHidden: false })
      .setEdgesState(hiddenEdges, { isHidden: true })
      .setNodesState(shownNodes, { isHidden: false })
      .setNodesState(hiddenNodes, { isHidden: true });
    this.highlight();
  }

  // Highlighting

  private setHover(id: string) {
    this.hovered = id;
    this.reportHover();
    this.highlight();
  }

  private reportHover() {
    const node = this.hovered && this.data?.nodes.get(this.hovered);
    if (!node || !this.graph.hasNode(this.hovered)) {
      this.callbacks.onHover(undefined);
      return;
    }
    const { x, y } = this.sigma.graphToViewport(this.graph.getNodeAttributes(this.hovered));
    this.callbacks.onHover({ node, x, y });
  }

  setSelected(id: string) {
    if (this.selected === id) return;
    this.selected = id;
    this.highlight();
  }

  /** Emphasises one group while the pointer is on its legend entry. */
  setLegendGroup(key: string) {
    this.legendGroup = key;
    this.highlight();
  }

  /** Dims everything but the focused node, its neighbours and their edges. */
  private highlight() {
    const { graph, sigma, data } = this;
    if (!data) return;
    const focus = [this.hovered, this.selected, data.root].find((id) => id && graph.hasNode(id)) ?? "";
    const litNodes = new Set<string>();
    const litEdges = new Set<string>();
    if (this.legendGroup) {
      const { groupOf } = this.appearance!.grouping;
      for (const n of data.nodes.values()) if (groupOf(n) === this.legendGroup) litNodes.add(n.id);
      graph.forEachEdge((id, _, s, t) => litNodes.has(s) && litNodes.has(t) && litEdges.add(id));
    } else if (focus) {
      litNodes.add(focus);
      graph.forEachEdge(focus, (id, _, source, target) => {
        if (sigma.getEdgeState(id).isHidden) return;
        litEdges.add(id);
        litNodes.add(source).add(target);
      });
    }
    // The function in the centre is always marked, but all around it is of interest.
    const resting = !this.legendGroup && focus !== "" && focus === data.root;
    if (resting) {
      litNodes.clear();
      litEdges.clear();
    }
    const active = litNodes.size > 0;
    const off = { dim: false, lit: false, focus: false };
    const nodeGroups = { plain: [] as string[], dim: [] as string[], lit: [] as string[] };
    graph.forEachNode((id) => {
      const state = id === focus && !this.legendGroup ? null : !active ? "plain" : litNodes.has(id) ? "lit" : "dim";
      if (state) nodeGroups[state].push(id);
    });
    sigma
      .setNodesState(nodeGroups.plain, off)
      .setNodesState(nodeGroups.dim, { ...off, dim: true })
      .setNodesState(nodeGroups.lit, { ...off, lit: true });
    if (focus && !this.legendGroup) sigma.setNodesState([focus], { ...off, lit: true, focus: true });

    const [plain, dim, lit]: string[][] = [[], [], []];
    // With only a legend group lit its edges keep their normal look.
    graph.forEachEdge((id) => (!active || (this.legendGroup && litEdges.has(id)) ? plain : litEdges.has(id) ? lit : dim).push(id));
    sigma
      .setEdgesState(plain, { dim: false, lit: false, crowded: false })
      .setEdgesState(dim, { dim: true, lit: false, crowded: false })
      .setEdgesState(lit, { dim: false, lit: true, crowded: lit.length > CROWD });

    this.focus = this.legendGroup ? "" : focus;
    this.labelLimit = this.focus && !resting ? MAX_NEIGHBOR_LABELS + 1 : Infinity;
    const size = (id: string) => graph.getNodeAttribute(id, "size");
    this.labelCandidates = (active ? [...litNodes] : graph.nodes())
      .filter((id) => id !== this.focus && !sigma.getNodeState(id).isHidden)
      .sort((a, b) => size(b) - size(a) || (a < b ? -1 : 1));
    this.labelsStale = true;
    sigma.scheduleRender();
  }

  /**
   * Makes marks as small as the rows and labels as short as the columns are at this
   * zoom. Returns whether that changed anything, which is then drawn first.
   */
  private fitIntoColumns(): boolean {
    if (!this.columns || !this.data) return false;
    const { sigma, columns, data } = this;
    const at = (x: number) => sigma.graphToViewport({ x, y: 0 }).x;
    const scale = (at(1000) - at(0)) / 1000;
    if (!(scale > 0) || Math.abs(scale / this.columnScale - 1) < 0.01) return false;
    this.columnScale = scale;
    const largest = Math.max(1.5, (0.44 * columns.rowHeight * scale) / sigma.scaleSize(1));
    const cut = new Map<string, string>();
    for (const { ids, room } of columns.columns) {
      const measure = (text: string) => this.labelWidth(text) * (ids[0] === data.root ? FOCUS_LABEL_SIZE : LABEL_SIZE);
      // If some do not fit, all of a column go without what is in front of the name.
      if (ids.every((id) => measure(this.labels.get(id)!) <= room * scale)) continue;
      for (const id of ids) cut.set(id, cutName(splitName(data.nodes.get(id)!)[1], room * scale, measure));
    }
    this.graph.updateEachNodeAttributes(
      (id, attr) => ({
        ...attr,
        size: id === data.root ? this.sizes.get(id)! : Math.min(this.sizes.get(id)!, largest),
        label: cut.get(id) ?? this.labels.get(id)!,
      }),
      { attributes: ["size", "label"] },
    );
    sigma.scheduleRender();
    return true;
  }

  /**
   * Labels nodes in order of importance, skipping labels that would touch one
   * already placed. The focused node comes first, so it always has its label.
   */
  private placeLabels() {
    this.labelsStale = false;
    const { graph, sigma } = this;
    const { width, height } = sigma.getDimensions();
    const placed: { x1: number; x2: number; y1: number; y2: number }[] = [];
    const next = new Set<string>();
    const place = (id: string) => {
      const attr = graph.getNodeAttributes(id);
      if (!attr.label) return;
      const radius = sigma.scaleSize(attr.size);
      const isFocus = id === this.focus;
      if (!this.focus && !this.columns && radius < MIN_LABELED_SIZE) return;
      const { x, y } = sigma.graphToViewport(attr);
      if (!isFocus && (x < -200 || x > width || y < 0 || y > height)) return;
      const fontSize = isFocus ? FOCUS_LABEL_SIZE : LABEL_SIZE;
      const halfHeight = Math.max(radius, fontSize * 0.6);
      const box = {
        x1: x - radius,
        x2: x + radius + LABEL_MARGIN + this.labelWidth(attr.label) * fontSize + LABEL_SPACING.x,
        y1: y - halfHeight,
        y2: y + halfHeight + LABEL_SPACING.y,
      };
      if (placed.some((p) => p.x1 < box.x2 && p.x2 > box.x1 && p.y1 < box.y2 && p.y2 > box.y1)) return;
      placed.push(box);
      next.add(id);
    };
    if (this.focus) place(this.focus);
    for (const id of this.labelCandidates) {
      if (next.size >= this.labelLimit) break;
      place(id);
    }
    const added = [...next].filter((id) => !this.labeled.has(id));
    const removed = [...this.labeled].filter((id) => !next.has(id));
    this.labeled = next;
    if (added.length > 0) sigma.setNodesState(added, { labeled: true });
    if (removed.length > 0) sigma.setNodesState(removed, { labeled: false });
  }

  /** The width of a label at a font size of one pixel. */
  private labelWidth(label: string) {
    let width = this.labelWidths.get(label);
    if (width === undefined) {
      this.textMeasure.font = LABEL_FONT.replace("500", "500 100px");
      width = this.textMeasure.measureText(label).width / 100;
      this.labelWidths.set(label, width);
    }
    return width;
  }

  // Camera

  zoomIn() {
    this.cameraGoal = undefined;
    void this.sigma.getCamera().zoomIn({ duration: lessMotion() ? 0 : 200 });
  }

  zoomOut() {
    this.cameraGoal = undefined;
    void this.sigma.getCamera().zoomOut({ duration: lessMotion() ? 0 : 200 });
  }

  /** Frames everything that is visible. */
  fit() {
    this.cameraGoal = {};
    const ids = this.graph.filterNodes((id) => !this.sigma.getNodeState(id).isHidden);
    this.frame(ids);
  }

  /** Centres a node and zooms so that most of its neighbourhood is in view. */
  flyTo(id: string) {
    if (!this.graph.hasNode(id)) return;
    this.cameraGoal = { node: id };
    this.frame([id, ...this.graph.neighbors(id)], id);
  }

  private frame(ids: string[], center?: string) {
    if (ids.length === 0) return;
    // Sigma normalises coordinates while rendering, so moved or added nodes
    // have to be on screen first.
    this.sigma.once("afterRender", () => this.moveCamera(ids, center));
    this.sigma.scheduleRender();
  }

  private moveCamera(ids: string[], center?: string) {
    const graph = this.graph;
    if (!ids.every((id) => graph.hasNode(id))) return;
    const points = ids.map((id) => this.sigma.graphToFramedGraph(graph.getNodeAttributes(id)));
    const { width, height } = this.sigma.getDimensions();
    const onScreen = points.map((p) => this.sigma.framedGraphToViewport(p, { cameraState: CAMERA_HOME }));
    const box = boundingBox(onScreen);
    const { columns } = this;
    // The width of a unit in columns without any zoom
    const unit = this.sigma.graphToFramedGraph({ x: 1000, y: 0 }).x - this.sigma.graphToFramedGraph({ x: 0, y: 0 }).x;
    const home = (x: number) => this.sigma.framedGraphToViewport({ x, y: 0 }, { cameraState: CAMERA_HOME }).x;
    const { top, right } = columns ? { ...COLUMNS_PADDING, right: COLUMNS_PADDING.right + columns.labelRoom } : this.data?.kind === "result" ? RESULT_PADDING : { top: FIT_PADDING, right: FIT_PADDING };
    let ratio = Math.max(
      (box.x2 - box.x1) / (width - FIT_PADDING - right),
      (box.y2 - box.y1) / (height - FIT_PADDING - top),
      columns ? (home(unit) - home(0)) / 1000 / MAX_COLUMN_SCALE : 0.05,
    );
    let target = this.sigma.viewportToFramedGraph(
      {
        x: (box.x1 + box.x2) / 2 + ((right - FIT_PADDING) / 2) * ratio,
        y: (box.y1 + box.y2) / 2 - ((top - FIT_PADDING) / 2) * ratio,
      },
      { cameraState: CAMERA_HOME },
    );
    if (center) {
      target = points[0];
      ratio = clamp(ratio, 0.12, this.data?.kind === "result" ? 1 : 0.5);
    }
    void this.sigma.getCamera().animate({ ...target, ratio, angle: 0 }, { duration: lessMotion() ? 0 : 450 });
  }
}

function clamp(value: number, min: number, max: number) {
  return Math.min(max, Math.max(min, value));
}

/** Mixes two #rrggbb colours; amount is the share of b. */
function mix(a: string, b: string, amount: number): string {
  const channel = (c: string, i: number) => parseInt(c.slice(1 + 2 * i, 3 + 2 * i), 16);
  return (
    "#" +
    [0, 1, 2]
      .map((i) => Math.round(channel(a, i) * (1 - amount) + channel(b, i) * amount).toString(16).padStart(2, "0"))
      .join("")
  );
}
