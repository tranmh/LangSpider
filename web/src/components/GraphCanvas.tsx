import { useEffect, useMemo, useRef, useState } from "react";
import { count, plural } from "../format";
import type { Grouping } from "../graph/grouping";
import { isFixed, type LoadedGraph } from "../graph/model";
import { Scene, type Hover } from "../graph/scene";
import { readGraphColors, type Theme } from "../theme";
import type { SizeBy } from "../viewState";
import { fullName, type PackageNames } from "../graph/names";
import { Icon } from "./Icon";
import { languageLabel } from "./Swatch";

type Props = {
  graph: LoadedGraph;
  grouping: Grouping;
  names: PackageNames;
  sizeBy: SizeBy;
  typeOnly: boolean;
  isolated: boolean;
  selected: string;
  /** The group whose legend entry has the pointer. */
  legendGroup: string;
  /** Centres a node; a new object repeats it for the same node. */
  flight: { node: string } | undefined;
  theme: Theme;
  stale: boolean; // another graph is loading
  onSelect: (id: string) => void;
  onExpand: (id: string) => void;
};

export function GraphCanvas(props: Props) {
  const { graph, grouping, names, sizeBy, typeOnly, isolated, selected, legendGroup, flight, theme } = props;
  const container = useRef<HTMLDivElement>(null);
  const [scene, setScene] = useState<Scene>();
  const [hover, setHover] = useState<Hover>();
  const [running, setRunning] = useState(false);

  const callbacks = useRef(props);
  callbacks.current = props;
  useEffect(() => {
    const s = new Scene(container.current!, readGraphColors(), {
      onHover: setHover,
      onSelect: (id) => callbacks.current.onSelect(id),
      onExpand: (id) => callbacks.current.onExpand(id),
      onLayout: setRunning,
    });
    setScene(s);
    return () => s.kill();
  }, []);

  const appearance = useMemo(() => ({ grouping, names, sizeBy, colors: readGraphColors() }), [grouping, names, sizeBy, theme]);
  useEffect(() => scene?.setFilters({ typeOnly, isolated }), [scene, typeOnly, isolated]);
  useEffect(() => scene?.show(graph, appearance), [scene, graph, appearance]);
  useEffect(() => scene?.setSelected(selected), [scene, selected]);
  useEffect(() => scene?.setLegendGroup(legendGroup), [scene, legendGroup]);
  useEffect(() => {
    if (flight) scene?.flyTo(flight.node);
  }, [scene, flight]);

  return (
    <div className={props.stale ? "canvas is-stale" : "canvas"} data-layout={running ? "running" : "idle"}>
      <div
        className="canvas-stage"
        ref={container}
        role="img"
        aria-label={
          graph.kind === "result"
            ? `Result of ${plural(graph.nodes.size, "node")} and ${plural(graph.edges.size, "link")}. The panel below lists it as a table.`
            : graph.kind === "calls"
            ? `Call graph of ${plural(graph.nodes.size, "function")} and ${plural(graph.edges.size, "call")}. The side panel lists the callers and callees of the selected function.`
            : graph.kind === "packages"
              ? `Dependency graph of ${plural(graph.nodes.size, "package")} with ${plural(graph.edges.size, "dependency", "dependencies")}. The search box and the side panel list the same packages.`
              : `Dependency graph of ${plural(graph.nodes.size, "file")} and ${plural(graph.edges.size, "import")}. The search box and the side panel list the same files.`
        }
      />
      <div className="controls">
        <button onClick={() => scene?.zoomIn()} aria-label="Zoom in" title="Zoom in">
          <Icon name="plus" />
        </button>
        <button onClick={() => scene?.zoomOut()} aria-label="Zoom out" title="Zoom out">
          <Icon name="minus" />
        </button>
        <button onClick={() => scene?.fit()} aria-label="Fit to view" title="Fit to view">
          <Icon name="fit" />
        </button>
        {!isFixed(graph) && (
          <button
            onClick={() => scene?.toggleLayout()}
            aria-label={running ? "Pause layout" : "Resume layout"}
            title={running ? "Pause layout" : "Resume layout"}
          >
            <Icon name={running ? "pause" : "play"} />
          </button>
        )}
      </div>
      {hover && <Tooltip hover={hover} />}
    </div>
  );
}

function Tooltip({ hover: { node, x, y } }: { hover: Hover }) {
  return (
    <div className="tooltip" role="tooltip" style={{ left: x, top: y }}>
      <p className="mono">
        {fullName(node)} {node.version && <span className="muted">{node.version}</span>}
      </p>
      {node.kind === "function" ? (
        <>
          <p className="mono tooltip-path">
            {node.path}:{node.startLine}
          </p>
          <p>
            callers <strong>{count(node.inDegree)}</strong> calls <strong>{count(node.outDegree)}</strong> lines{" "}
            <strong>{count(node.loc)}</strong> <span className="muted">{languageLabel(node)}</span>
          </p>
        </>
      ) : node.kind === "type" ? (
        <p>
          {node.typeKind} <strong>{node.path}</strong> <span className="muted">{languageLabel(node)}</span>
        </p>
      ) : node.kind === "package" ? (
        <p>
          used by <strong>{count(node.inDegree)}</strong>{" "}
          {!node.external && (
            <>
              depends on <strong>{count(node.outDegree)}</strong> files <strong>{count(node.files ?? 0)}</strong>{" "}
            </>
          )}
          <span className="muted">
            {node.builtin ? "standard library" : node.external ? "external" : ""} {languageLabel(node)}
          </span>
        </p>
      ) : (
      <p>
        imported by <strong>{count(node.inDegree)}</strong> imports <strong>{count(node.outDegree)}</strong> lines{" "}
        <strong>{count(node.loc)}</strong> <span className="muted">{languageLabel(node)}</span>
      </p>
      )}
    </div>
  );
}
