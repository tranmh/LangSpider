import type { GraphNode } from "../api";

// What separates the parts of a package name. Packages without a namespace are
// named after their directory, so a slash counts in every language.
const separators: Record<string, RegExp> = { csharp: /[./]/, python: /[./]/, php: /[\\/]/ };

type Named = Pick<GraphNode, "kind" | "label" | "path" | "language" | "qualifiedName" | "functionKind">;

/** The path of a file, the full name of a package, or the qualified name of a function or type. */
export const fullName = (n: Named) => (n.kind === "function" || n.kind === "type" ? symbolName(n) : n.path || n.label);

/** Code outside of any function goes by its file. */
const symbolName = (n: Named) => (n.functionKind === "module" ? fileName(n.path) : n.qualifiedName || n.label);

/** With its directory, as a dozen files may be called "index.ts". */
export const fileName = (path: string) => path.split("/").slice(-2).join("/");

/** The qualified name in the id of a function or type, for when its node is not at hand. */
export function nameInId(id: string): string {
  const [path, symbol = ""] = id.split("#");
  const name = symbol.replace(/@\d+:\d+$/, "");
  return name === "<module>" ? fileName(path.replace("function:", "")) : name;
}

/** Splits a full name before its last part, which is what readers look for. */
export function splitName(n: Named): [parent: string, name: string] {
  const name = fullName(n);
  if (n.functionKind === "module") return ["", name];
  const separator = n.kind === "function" || n.kind === "type" ? /[.:\\]/ : (n.kind === "package" && separators[n.language]) || /\//;
  for (let i = name.length - 2; i > 0; i--) if (separator.test(name[i])) return [name.slice(0, i + 1), name.slice(i + 1)];
  return ["", name];
}

/** The parts of a package name; none for the root directory. */
export function segments(n: Named): string[] {
  return n.label === "." ? [] : n.label.split(separators[n.language] ?? /\//);
}

/**
 * Package names without the part that most packages of their language start
 * with, as in "github.com/owner/repo/" or "Company.Product.".
 */
export class PackageNames {
  private readonly prefix = new Map<string, number>(); // by its text, its length

  constructor(nodes: Iterable<GraphNode>) {
    const byLanguage = new Map<string, GraphNode[]>();
    for (const n of nodes) {
      if (n.kind !== "package" || n.external) continue;
      byLanguage.set(n.language, [...(byLanguage.get(n.language) ?? []), n]);
    }
    for (const [language, packages] of byLanguage) {
      const counts = new Map<string, number>();
      for (const n of packages) {
        const parts = segments(n);
        let length = 0;
        for (const part of parts.slice(0, -1)) {
          length += part.length + 1;
          const text = n.label.slice(0, length);
          counts.set(text, (counts.get(text) ?? 0) + 1);
        }
      }
      const shared = [...counts].filter(([, c]) => c > 2 && c >= packages.length * 0.75).map(([text]) => text);
      const longest = shared.sort((a, b) => b.length - a.length)[0];
      if (longest) this.prefix.set(`${language} ${longest}`, longest.length);
    }
  }

  /** The name without the shared prefix; nothing for the package at its root. */
  relative(n: GraphNode): string {
    if (n.label === ".") return "";
    if (n.external) return n.label;
    for (const [key, length] of this.prefix) {
      if (key === `${n.language} ${n.label.slice(0, length)}`) return n.label.slice(length);
      if (key.slice(0, -1) === `${n.language} ${n.label}`) return "";
    }
    return n.label;
  }

  /** For the canvas, where long names cover their neighbours. */
  label(n: GraphNode): string {
    if (n.label === ".") return "(root)";
    const short = this.relative(n) || splitName(n)[1];
    if (short.length <= 30) return short;
    const [parent, name] = splitName({ ...n, label: short });
    const above = parent && splitName({ ...n, label: parent })[1];
    return above && above.length + name.length <= 34 ? "…" + above + name : name;
  }
}

const MAX_FUNCTION_LABEL = 30;

/** The function with the type that it belongs to, unless that takes too much room. Names of tests can be whole sentences. */
function functionLabel(n: GraphNode): string {
  const [parent, name] = splitName(n);
  const end = parent.search(/[.:\\]+$/);
  const above = parent && splitName({ ...n, qualifiedName: parent.slice(0, end) })[1] + parent.slice(end);
  if (above.length + name.length <= MAX_FUNCTION_LABEL) return above + name;
  return name.length <= MAX_FUNCTION_LABEL ? name : name.slice(0, MAX_FUNCTION_LABEL - 1) + "…";
}

/** What the canvas shows next to each node. */
export function canvasLabels(nodes: Map<string, GraphNode>): Map<string, string> {
  const names = new PackageNames(nodes.values());
  const uses = new Map<string, number>();
  const functions = new Map<string, string>();
  for (const n of nodes.values()) {
    const label = n.kind === "function" ? functionLabel(n) : n.label;
    if (n.kind === "function") functions.set(n.id, label);
    uses.set(label, (uses.get(label) ?? 0) + 1);
  }
  return new Map(
    [...nodes.values()].map((n) => {
      if (n.kind === "package") return [n.id, names.label(n)];
      const label = functions.get(n.id);
      if (label && n.functionKind === "module") return [n.id, label];
      if (label) return [n.id, uses.get(label)! > 1 ? `${label} · ${n.path.split("/").at(-1)}` : label];
      // A dozen "index.ts" labels are of no use without their directory.
      return [n.id, uses.get(n.label)! > 1 ? fileName(n.path) : n.label];
    }),
  );
}
