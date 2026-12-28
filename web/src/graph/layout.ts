import { UndirectedGraph } from "graphology";
import forceAtlas2, { type ForceAtlas2Settings } from "graphology-layout-forceatlas2";
import noverlap from "graphology-layout-noverlap";
import FA2Worker from "graphology-layout-forceatlas2/worker";
import type { GraphNode } from "../api";
import { lessMotion } from "../theme";
import { edgeWeights, seededRandom, type LoadedGraph } from "./model";

export type Point = { x: number; y: number };

const GOLDEN_ANGLE = Math.PI * (3 - Math.sqrt(5));

/**
 * Starting positions: each community is a disc, and the discs are spread over a
 * larger one, biggest in the centre. The force layout then has little to untangle.
 */
export function initialPositions(g: LoadedGraph): Map<string, Point> {
  const random = seededRandom(7);
  const members = new Map<number, string[]>();
  for (const [id, c] of g.communities) {
    if (!members.has(c)) members.set(c, []);
    members.get(c)!.push(id);
  }
  const positions = new Map<string, Point>();
  let placed = 0;
  for (const [i, c] of [...members.keys()].sort((a, b) => a - b).entries()) {
    const ids = members.get(c)!;
    const distance = i === 0 ? 0 : 14 * Math.sqrt(placed + ids.length);
    const cx = distance * Math.cos(i * GOLDEN_ANGLE);
    const cy = distance * Math.sin(i * GOLDEN_ANGLE);
    placed += ids.length;
    ids.forEach((id, j) => {
      const r = 9 * Math.sqrt(j) + random();
      positions.set(id, { x: cx + r * Math.cos(j * GOLDEN_ANGLE), y: cy + r * Math.sin(j * GOLDEN_ANGLE) });
    });
  }
  return positions;
}

/** The room for columns of nodes with labels to their right, in pixels, and how wide the labels are. */
export type Frame = { width: number; height: number; labelWidth: (id: string) => number };

/** Positions in columns. In a frame that is large enough a unit is a pixel. */
export type Columns = {
  positions: Map<string, Point>;
  /** The nodes from top to bottom, and how much room their labels have up to the next column. */
  columns: { ids: string[]; room: number }[];
  rowHeight: number;
  /** Of the last column. */
  labelRoom: number;
};

/** One above the other, with blanks; gap is what lies to its left in addition. The labels of some must not be cut. */
type Column = { ids: (string | undefined)[]; gap: number; shift?: number; whole?: boolean };

const MARK = 30; // a mark, and what is around it
const [MIN_LABEL, MAX_LABEL] = [64, 200];
const LEVEL_GAP = 34; // for the edges between two levels

/**
 * Places the columns that build makes for a number of rows. It chooses the number
 * with which most fits into the frame, first the rows and then the labels: those
 * that are too long for their column are cut, which is up to the caller.
 */
function placeColumns(build: (rows: number) => Column[], most: number, { width, height, labelWidth }: Frame, [least, tallest]: [number, number]): Columns {
  const wanted = (c: Column) => Math.min(MAX_LABEL, Math.max(0, ...c.ids.map((id) => (id === undefined ? 0 : labelWidth(id)))));
  const total = (columns: Column[], labels: number[]) => columns.reduce((sum, c, i) => sum + MARK + labels[i] + (i > 0 ? c.gap : 0), 0);
  let best: { columns: Column[]; labels: number[]; scale: number; value: number } | undefined;
  for (let rows = 1; rows <= most; rows += Math.max(1, Math.floor(rows / 12))) {
    const columns = build(rows);
    const labels = columns.map(wanted);
    const smallest = total(columns, labels.map((l, i) => (columns[i].whole ? l : Math.min(l, MIN_LABEL))));
    const scale = Math.min(1, width / smallest, height / (Math.max(...columns.map((c) => c.ids.length)) * least));
    const value = scale + 0.3 * Math.min(1, width / scale / total(columns, labels));
    if (!best || value >= best.value) best = { columns, labels, scale, value };
  }
  const { columns, scale } = best!;
  let { labels } = best!;
  const rows = Math.max(...columns.map((c) => c.ids.length));
  const rowHeight = Math.min(tallest, Math.max(least, height / scale / rows));

  // What is missing the longest labels have to give; what is left goes between the levels.
  let limit = MAX_LABEL;
  while (limit > MIN_LABEL && total(columns, labels) > width / scale) {
    limit--;
    labels = labels.map((l, i) => (columns[i].whole ? l : Math.min(l, limit)));
  }
  const gaps = columns.slice(1).filter((c) => c.gap > 0).length;
  const spare = gaps > 0 ? Math.min(120, Math.max(0, width / scale - total(columns, labels)) / gaps) : 0;

  const positions = new Map<string, Point>();
  let x = 0;
  columns.forEach(({ ids, gap, shift = 0 }, i) => {
    if (i > 0) x += MARK + labels[i - 1] + (gap > 0 ? gap + spare : 0);
    ids.forEach((id, row) => {
      if (id !== undefined) positions.set(id, { x, y: -(row + shift - (ids.length - 1) / 2) * rowHeight });
    });
  });
  return {
    positions,
    columns: columns.map((c, i) => ({
      ids: c.ids.filter((id) => id !== undefined),
      room: labels[i] + (columns[i + 1]?.gap ?? 0) / 2,
    })),
    rowHeight,
    labelRoom: labels.at(-1)!,
  };
}

/**
 * Callers of a function to its left and callees to its right, a column for each
 * step away from it, so that calls read from left to right. Long columns are
 * broken into several.
 */
export function layeredPositions(g: LoadedGraph, root: string, frame: Frame): Columns {
  const [callees, callers] = [new Map<string, string[]>(), new Map<string, string[]>()];
  for (const { source, target } of g.edges.values()) {
    callees.set(source, [...(callees.get(source) ?? []), target]);
    callers.set(target, [...(callers.get(target) ?? []), source]);
  }
  const level = new Map([[root, 0]]);
  let sides = [
    { links: callees, step: 1, front: [root] },
    { links: callers, step: -1, front: [root] },
  ].filter((s) => !g.side || (g.side === "out") === s.step > 0);
  for (let distance = 1; sides.length > 0; distance++) {
    for (const side of sides) {
      const next = side.front.flatMap((id) => side.links.get(id) ?? []).filter((id) => !level.has(id));
      side.front = [...new Set(next)];
      for (const id of side.front) level.set(id, distance * side.step);
    }
    sides = sides.filter((s) => s.front.length > 0);
  }
  const columns = new Map<number, string[]>();
  // The limit may drop a node that is the only link to others; those have no level.
  for (const id of g.nodes.keys()) if (level.has(id)) columns.set(level.get(id)!, [...(columns.get(level.get(id)!) ?? []), id]);

  // Each node near the middle of those it is linked to one step closer to the root.
  const order = new Map([[root, 0]]);
  for (const l of [...columns.keys()].sort((a, b) => Math.abs(a) - Math.abs(b))) {
    if (l === 0) continue;
    const ids = columns.get(l)!;
    const towards = l > 0 ? callers : callees;
    const middle = new Map(
      ids.map((id) => {
        const near = (towards.get(id) ?? []).filter((n) => level.get(n) === l - Math.sign(l)).map((n) => order.get(n)!);
        return [id, near.reduce((a, b) => a + b, 0) / near.length];
      }),
    );
    const name = (id: string) => g.nodes.get(id)!.path + id;
    ids.sort((a, b) => middle.get(a)! - middle.get(b)! || name(a).localeCompare(name(b)));
    ids.forEach((id, i) => order.set(id, i - (ids.length - 1) / 2));
  }

  const levels = [...columns.keys()].sort((a, b) => a - b);
  const build = (rows: number) =>
    levels.flatMap((l): Column[] => {
      const ids = columns.get(l)!;
      const parts = Math.ceil(ids.length / rows);
      // Neighbours in order stay close: they are next to each other or half a row apart.
      return Array.from({ length: parts }, (_, part) => ({
        ids: ids.filter((_, i) => i % parts === part),
        gap: part === 0 ? LEVEL_GAP : 0,
        shift: part / parts,
        whole: l === 0,
      }));
    });
  const placed = placeColumns(build, Math.max(...[...columns.values()].map((ids) => ids.length)), frame, [20, 44]);
  shelfPositions([...g.nodes.values()].filter((n) => !placed.positions.has(n.id)), placed.positions);
  return placed;
}

/** One node after the other, down one column and up the next, so that edges cross few labels. */
export function chainPositions(chain: string[], frame: Frame): Columns {
  const build = (rows: number) =>
    Array.from({ length: Math.ceil(chain.length / rows) }, (_, i): Column => {
      const ids: Column["ids"] = Array.from({ length: rows }, (_, row) => chain[i * rows + row]);
      return { ids: i % 2 ? ids.reverse() : ids, gap: LEVEL_GAP };
    });
  return placeColumns(build, chain.length, frame, [34, 56]);
}

/** Nodes that nothing links, in columns that are read from top to bottom. */
export function listPositions(ids: string[], frame: Frame): Columns {
  const build = (rows: number) => Array.from({ length: Math.ceil(ids.length / rows) }, (_, i): Column => ({ ids: Array.from({ length: rows }, (_, row) => ids[i * rows + row]), gap: LEVEL_GAP }));
  return placeColumns(build, ids.length, frame, [26, 48]);
}

export function boundingBox(points: Iterable<Point>) {
  const box = { x1: Infinity, x2: -Infinity, y1: Infinity, y2: -Infinity };
  for (const p of points) {
    box.x1 = Math.min(box.x1, p.x);
    box.x2 = Math.max(box.x2, p.x);
    box.y1 = Math.min(box.y1, p.y);
    box.y2 = Math.max(box.y2, p.y);
  }
  return box;
}

/** Positions for nodes added around a node, spiralling outwards from it. */
export function positionsAround(center: Point, ids: string[], spacing: number): Map<string, Point> {
  return new Map(
    ids.map((id, i) => {
      const r = spacing * Math.sqrt(i + 6);
      return [id, { x: center.x + r * Math.cos(i * GOLDEN_ANGLE), y: center.y + r * Math.sin(i * GOLDEN_ANGLE) }];
    }),
  );
}

/**
 * Files without any import say nothing in a force layout except clutter, so
 * they are parked in rows below the graph, grouped by path. Few columns leave room
 * for large marks and their labels.
 */
export function shelfPositions(isolated: GraphNode[], positions: Map<string, Point>, minColumns = 24): void {
  if (isolated.length === 0) return;
  const { x1, x2, y1 } = positions.size > 0 ? boundingBox(positions.values()) : { x1: 0, x2: 100, y1: 0 };
  const n = isolated.length;
  const total = positions.size + n;
  const columns = positions.size === 0 ? Math.ceil(Math.sqrt(n * 1.6)) : Math.max(minColumns, Math.ceil(Math.sqrt(total) * 1.6));
  const step = (x2 - x1) / columns;
  const width = Math.min(n, columns) - 1;
  isolated.forEach((node, i) => {
    positions.set(node.id, {
      x: (x1 + x2) / 2 + ((i % columns) - width / 2) * step,
      y: y1 - (3 + Math.floor(i / columns)) * step,
    });
  });
}

export function removeOverlaps(positions: Map<string, Point>, radius: (id: string) => number) {
  const graph = new UndirectedGraph<Point & { size: number }>();
  for (const [id, p] of positions) graph.addNode(id, { ...p, size: radius(id) });
  const moved = noverlap(graph, { maxIterations: 120, settings: { margin: 0, ratio: 1, expansion: 1.05 } });
  for (const id in moved) positions.set(id, moved[id]);
}

function settingsFor(order: number, gravity: number): ForceAtlas2Settings {
  return {
    ...forceAtlas2.inferSettings(order),
    barnesHutOptimize: order > 1000,
    barnesHutTheta: 0.8,
    linLogMode: true,
    outboundAttractionDistribution: false,
    strongGravityMode: false,
    gravity,
    scalingRatio: 4,
  };
}

/**
 * Runs ForceAtlas2 in a web worker until the graph stops moving.
 * Package graphs fall into several parts, which more gravity keeps together.
 */
export class ForceLayout {
  private worker?: FA2Worker;
  private frame = 0;

  constructor(
    private readonly onMove: (positions: Map<string, Point>, settled: boolean) => void,
    private readonly onRunning: (running: boolean) => void,
  ) {}

  get running() {
    return this.worker !== undefined;
  }

  start(g: LoadedGraph, positions: Map<string, Point>) {
    this.stop();
    const graph = new UndirectedGraph<Point, { weight: number }>();
    const weights = edgeWeights(g.edges.values());
    for (const [id, p] of positions) graph.addNode(id, { ...p });
    for (const e of g.edges.values()) {
      if (e.source === e.target || !graph.hasNode(e.source) || !graph.hasNode(e.target)) continue;
      const weight = weights.get(e.id)! * (e.typeOnly ? 0.6 : 1);
      graph.updateEdge(e.source, e.target, (attr) => ({ weight: (attr.weight ?? 0) + weight }));
    }
    if (graph.size === 0) return;

    const worker = new FA2Worker(graph, { settings: settingsFor(graph.order, g.kind === "packages" ? 4 : 1) });
    // Mostly bounded by iterations, so that a reload ends in the same picture.
    const maxIterations = Math.min(2000, Math.max(500, 1_000_000 / graph.order));
    const deadline = performance.now() + 15_000;
    let iterations = 0;
    let calm = 0;
    let previous: Float64Array | undefined;
    const publish = (settled: boolean) => {
      this.frame = 0;
      this.onMove(new Map(graph.mapNodes((id, attr) => [id, { x: attr.x, y: attr.y }])), settled);
    };
    graph.on("eachNodeAttributesUpdated", () => {
      iterations++;
      if (!lessMotion()) this.frame ||= requestAnimationFrame(() => publish(false));
      if (iterations % 10 === 0) {
        const current = new Float64Array(graph.order * 2);
        let i = 0;
        graph.forEachNode((_, attr) => {
          current[i++] = attr.x;
          current[i++] = attr.y;
        });
        calm = previous && relativeMotion(previous, current) < 0.001 ? calm + 1 : 0;
        previous = current;
      }
      if (iterations >= maxIterations || (iterations > 200 && calm >= 3) || performance.now() > deadline) {
        cancelAnimationFrame(this.frame);
        publish(true);
        // The worker's own handler still needs its state until it returns.
        queueMicrotask(() => this.worker === worker && this.stop());
      }
    });
    this.worker = worker;
    this.onRunning(true);
    worker.start();
  }

  stop() {
    if (!this.worker) return;
    this.worker.kill();
    // By then another graph may be on the canvas.
    cancelAnimationFrame(this.frame);
    this.frame = 0;
    this.worker = undefined;
    this.onRunning(false);
  }
}

/** Mean distance moved, relative to the size of the graph. */
function relativeMotion(a: Float64Array, b: Float64Array): number {
  let [moved, spread] = [0, 0];
  for (let i = 0; i < a.length; i += 2) {
    moved += Math.hypot(a[i] - b[i], a[i + 1] - b[i + 1]);
    spread += Math.hypot(b[i], b[i + 1]);
  }
  return moved / (spread || 1);
}
