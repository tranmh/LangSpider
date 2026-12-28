import type { GraphNode, Params } from "../api";
import { graphOf } from "../questions";

/** Questions about a node, filled in with it. */
export function AskActions({ node, onAsk }: { node: GraphNode; onAsk: (question: string, params: Params) => void }) {
  const on = graphOf(node.id);
  if (!on) return null;
  return (
    <div className="actions" role="group" aria-label="Questions">
      {!node.external && (
        <button className="button" title="Everything that it needs, by distance" onClick={() => onAsk("dependencies", { on, node: node.id })}>
          Dependencies…
        </button>
      )}
      <button className="button" title="Everything that needs it: the impact of a change" onClick={() => onAsk("dependents", { on, node: node.id })}>
        Dependents…
      </button>
      {!node.external && (
        <button className="button" title="The shortest path to another one" onClick={() => onAsk("shortest-path", { on, from: node.id })}>
          Path to…
        </button>
      )}
    </div>
  );
}
