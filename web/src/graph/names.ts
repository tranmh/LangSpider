import type { GraphNode } from "../api";
import { ecosystemOf } from "../format";

// What separates the parts of a package name. Packages without a namespace are
// named after their directory, so a slash counts in every language.
const separators: Record<string, RegExp> = { csharp: /[./]/, python: /[./]/, php: /[\\/]/ };

type Named = Pick<GraphNode, "kind" | "label" | "path" | "language" | "qualifiedName" | "functionKind" | "external">;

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

/** The internal package that a node is or belongs to. */
function packageOf(n: GraphNode): Named | undefined {
  if (n.kind === "package") return n.external ? undefined : n;
  return n.package ? { kind: "package", label: n.package, language: ecosystemOf(n.language), path: "" } : undefined;
}

/**
 * Package names without the part that most packages of their language start
 * with, as in "github.com/owner/repo/" or "Company.Product.".
 */
export class PackageNames {
  private readonly prefix = new Map<string, number>(); // by its text, its length

  /** Learns from packages, or from what is in them. */
  constructor(nodes: Iterable<GraphNode> = []) {
    const byLanguage = new Map<string, Map<string, Named>>();
    for (const n of nodes) {
      const p = packageOf(n);
      if (!p) continue;
      if (!byLanguage.has(p.language)) byLanguage.set(p.language, new Map());
      byLanguage.get(p.language)!.set(p.label, p);
    }
    for (const [language, packages] of byLanguage) {
      const counts = new Map<string, { packages: number; parts: number }>();
      for (const p of packages.values()) {
        let length = 0;
        for (const [i, part] of segments(p).slice(0, -1).entries()) {
          length += part.length + 1;
          const text = p.label.slice(0, length);
          counts.set(text, { packages: (counts.get(text)?.packages ?? 0) + 1, parts: i + 1 });
        }
      }
      // Where packages are directories, one that only most have in common, like "src", is worth reading.
      const directories = !(language in separators) && language !== "go";
      const shared = [...counts].filter(
        ([, c]) => c.packages > 1 && (c.packages === packages.size || ((c.parts > 1 || !directories) && c.packages >= packages.size * 0.75)),
      );
      const longest = shared.map(([text]) => text).sort((a, b) => b.length - a.length)[0];
      if (longest) this.prefix.set(`${language} ${longest}`, longest.length);
    }
  }

  /** The name without the shared prefix; nothing for the package at its root. */
  relative(n: Named): string {
    if (n.label === ".") return "";
    if (n.external) return n.label;
    for (const [key, length] of this.prefix) {
      if (key === `${n.language} ${n.label.slice(0, length)}`) return n.label.slice(length);
      if (key.slice(0, -1) === `${n.language} ${n.label}`) return "";
    }
    return n.label;
  }

  /** For lists: like relative, but the package at the root has its own name. */
  short(n: Named): string {
    return n.label === "." ? "(root)" : this.relative(n) || splitName(n)[1];
  }

  /** For the canvas, where long names cover their neighbours. */
  label(n: GraphNode): string {
    const short = this.short(n);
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

/** As much of a name as fits into so many pixels. */
export function cutName(name: string, width: number, measure: (text: string) => number): string {
  if (measure(name) <= width) return name;
  let [low, high] = [0, name.length]; // letters that fit, and that do not
  while (high - low > 1) {
    const middle = (low + high) >> 1;
    if (measure(name.slice(0, middle) + "…") <= width) low = middle;
    else high = middle;
  }
  return low < 3 ? "" : name.slice(0, low) + "…";
}

/** What the canvas shows next to each node. */
export function canvasLabels(nodes: Map<string, GraphNode>, names: PackageNames): Map<string, string> {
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
