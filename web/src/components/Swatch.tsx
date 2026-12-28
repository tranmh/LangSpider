import { createContext, useContext } from "react";
import type { GraphNode } from "../api";
import { ecosystemName, languageName } from "../format";
import { markOf, type Mark } from "../graph/grouping";
import { PackageNames, splitName } from "../graph/names";

/** The mark of a node on the canvas. */
export function Swatch({ slot, mark = "disc" }: { slot: number | null; mark?: Mark }) {
  const color = slot === null ? "var(--series-other)" : `var(--series-${slot + 1})`;
  return <span className={`swatch swatch-${mark}`} style={{ color }} />;
}

/** The shape alone, as colours on the canvas depend on the grouping. */
export const NodeMark = ({ node }: { node: GraphNode }) => <Swatch slot={null} mark={markOf(node)} />;

export const languageLabel = (n: GraphNode) => (n.kind === "package" ? ecosystemName(n.language) : languageName(n.language));

/** The names of the packages of the open repo, which lists shorten like the canvas does. */
export const Names = createContext(new PackageNames());

/** A path or package name with its last part emphasised; the rest is cut first. */
export function Name({ node }: { node: Parameters<typeof splitName>[0] }) {
  const names = useContext(Names);
  const [parent, name] = splitName(node.kind === "package" ? { ...node, label: names.short(node) } : node);
  return (
    <span className="path" title={splitName(node).join("")}>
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
