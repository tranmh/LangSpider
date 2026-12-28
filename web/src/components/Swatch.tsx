import type { GraphNode } from "../api";
import { ecosystemName, languageName } from "../format";
import { markOf, type Mark } from "../graph/grouping";
import { splitName } from "../graph/names";

/** The mark of a node on the canvas. */
export function Swatch({ slot, mark = "disc" }: { slot: number | null; mark?: Mark }) {
  const color = slot === null ? "var(--series-other)" : `var(--series-${slot + 1})`;
  return <span className={`swatch swatch-${mark}`} style={{ color }} />;
}

/** The shape alone, as colours on the canvas depend on the grouping. */
export const PackageMark = ({ node }: { node: GraphNode }) => <Swatch slot={null} mark={markOf(node)} />;

export const languageLabel = (n: GraphNode) => (n.kind === "package" ? ecosystemName(n.language) : languageName(n.language));

/** A path or package name with its last part emphasised; the rest is cut first. */
export function Name({ node }: { node: Pick<GraphNode, "kind" | "label" | "path" | "language"> }) {
  const [parent, name] = splitName(node);
  return (
    <span className="path" title={parent + name}>
      {parent && (
        <span className="path-dir">
          <bdi>{parent}</bdi>
        </span>
      )}
      <span className="path-name">{name}</span>
    </span>
  );
}

export const Path = ({ path }: { path: string }) => <Name node={{ kind: "file", label: path, language: "", path }} />;
