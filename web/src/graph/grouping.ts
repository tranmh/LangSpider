import type { DirectoryStats, GraphNode, Highlight, Stats } from "../api";
import { ecosystemName, ecosystemOf, languageName } from "../format";
import type { ColorBy } from "../viewState";
import type { LoadedGraph } from "./model";
import { fileName, fullName, nameInId, segments, type PackageNames } from "./names";

export type Group = {
  key: string;
  label: string;
  /** Index into the categorical palette, or null for the neutral "other" colour. */
  slot: number | null;
  mark?: Mark;
  count: number; // nodes on the canvas
};

/** The shape of a node says what it is, so that its colour is free for the group. */
export type Mark = "disc" | "ring" | "diamond" | "soft" | "square" | "triangle";

export function markOf(n: GraphNode): Mark {
  if (n.kind === "type") return "triangle";
  if (n.functionKind === "method") return "soft";
  if (n.functionKind === "module") return "square";
  return n.builtin || n.functionKind === "constructor" ? "diamond" : n.external ? "ring" : "disc";
}

export type Grouping = {
  groups: Group[]; // in legend order, only those on the canvas
  groupOf: (node: GraphNode) => string;
  slotOf: (node: GraphNode) => number | null;
};

const SLOTS = 8;
const OTHER = "other";
const MIN_WEIGHT = 0.02; // of 2; smaller directories are not worth a colour

// Colours belong to a language, so they are the same in every repo. The first
// three slots are the most distinct and go to the languages that share repos.
export const languageSlots: Record<string, number> = {
  typescript: 0,
  javascript: 1,
  go: 2,
  python: 3,
  csharp: 4,
  c: 5,
  cpp: 6,
  php: 7,
};

type Scheme = { groups: Omit<Group, "count">[]; groupOf: Grouping["groupOf"] };

const SCALE_START = SLOTS; // the slots of a scale follow those of the categories
const SCALE_STEPS = 6;

/** The groups that an answer comes with, or else the kinds of its nodes, or their directories. */
export function resultGrouping(graph: LoadedGraph, stats: Stats, names: PackageNames): Grouping {
  const { highlight } = graph;
  if (highlight?.groups?.length) return grouping(byHighlight(highlight), graph);
  const kinds = new Set([...graph.nodes.values()].map((n) => n.kind));
  if (kinds.size > 1) return grouping(byKind, graph);
  return grouping(kinds.has("package") ? byNamespace(graph, names) : byFolder(stats, ""), graph);
}

function byHighlight({ groups, groupOf, ordered }: Highlight): Scheme {
  const steps = groups!.length - 1;
  const slotOf = (i: number) => {
    if (!ordered) return i;
    if (i === 0) return 1;
    // The start and the end of the scale are the easiest to tell apart.
    return SCALE_START + (steps === 1 ? 0 : Math.round(((i - 1) * (SCALE_STEPS - 1)) / (steps - 1)));
  };
  return {
    groups: groups!.slice(0, ordered ? undefined : SLOTS).map((label, i) => ({ key: String(i), label, slot: slotOf(i) })),
    groupOf: (n) => String(groupOf?.[n.id] ?? OTHER),
  };
}

const byKind: Scheme = {
  groups: [
    { key: "file", label: "Files", slot: 0 },
    { key: "package", label: "Packages", slot: 1 },
    { key: "function", label: "Functions", slot: 2 },
    { key: "type", label: "Types", slot: 3, mark: "triangle" },
  ],
  groupOf: (n) => n.kind,
};

export function computeGrouping(colorBy: ColorBy, graph: LoadedGraph, stats: Stats, folder: string, names: PackageNames): Grouping {
  const packages = graph.kind === "packages";
  const schemes: Record<ColorBy, () => Scheme> = {
    language: () => byLanguage(stats, packages),
    community: () => byCommunity(graph, names),
    directory: () => (packages ? byNamespace(graph, names) : byFolder(stats, folder)),
    package: () => byPackage(graph, names),
    file: () => byLargest(graph, (n) => n.path, (n) => fileName(n.path)),
    type: () => byLargest(graph, (n) => n.type ?? "", (n) => nameInId(n.type!)),
  };
  return grouping(schemes[colorBy](), graph);
}

function grouping(scheme: Scheme, graph: LoadedGraph): Grouping {
  const known = new Map(scheme.groups.map((g) => [g.key, g]));
  const groupOf = (n: GraphNode) => {
    const key = scheme.groupOf(n);
    return known.has(key) ? key : OTHER;
  };
  const counts = new Map<string, number>();
  for (const n of graph.nodes.values()) counts.set(groupOf(n), (counts.get(groupOf(n)) ?? 0) + 1);
  return {
    groups: [...scheme.groups, { key: OTHER, label: "Other", slot: null }]
      .map((g) => ({ ...g, count: counts.get(g.key) ?? 0 }))
      .filter((g) => g.count > 0),
    groupOf,
    slotOf: (n) => known.get(groupOf(n))?.slot ?? null,
  };
}

function byLanguage(stats: Stats, packages: boolean): Scheme {
  const [languages, name] = packages ? [stats.packages.languages, ecosystemName] : [stats.languages, languageName];
  return {
    groups: languages
      .filter((l) => l.name in languageSlots)
      .map((l) => ({ key: l.name, label: name(l.name), slot: languageSlots[l.name] })),
    groupOf: (n) => n.language,
  };
}

function byFolder(stats: Stats, folder: string): Scheme {
  const top = stats.directories.find((d) => d.path + "/" === folder) ?? {
    path: "",
    files: stats.files,
    importedBy: stats.importEdges,
  };
  return byDirectory(stats.directories, top, (n) => parentOf(n.path), (path) => path + "/");
}

/** Like directories, but by the parts of package names and counting packages. */
function byNamespace(graph: LoadedGraph, names: PackageNames): Scheme {
  const directories = new Map<string, DirectoryStats>();
  const labels = new Map<string, string>();
  const top = { path: "", files: 0, importedBy: 0 };
  const pathOf = (n: GraphNode) => {
    const label = names.relative(n);
    return label && segments({ ...n, label }).join("/");
  };
  for (const n of graph.nodes.values()) {
    if (n.external) continue;
    top.files++;
    top.importedBy += n.inDegree;
    for (let path = pathOf(n); path; path = parentOf(path)) {
      const d = directories.get(path) ?? { path, files: 0, importedBy: 0 };
      directories.set(path, { path, files: d.files + 1, importedBy: d.importedBy + n.inDegree });
      // Separators are one character each, so both have the same length.
      labels.set(path, names.relative(n).slice(0, path.length));
    }
  }
  const scheme = byDirectory([...directories.values()], top, pathOf, (path) => labels.get(path)!);
  const members = new Map<string, GraphNode[]>();
  for (const n of graph.nodes.values()) {
    if (!n.external) members.set(scheme.groupOf(n), [...(members.get(scheme.groupOf(n)) ?? []), n]);
  }
  // A group of one is called like its package.
  const labelOf = ({ key, label }: Scheme["groups"][number]) => (members.get(key)?.length === 1 ? names.short(members.get(key)![0]) : label);
  return {
    groups: [
      ...scheme.groups.map((g) => ({ ...g, label: labelOf(g) })),
      { key: "external", label: "External packages", slot: null, mark: "ring" },
      { key: "builtin", label: "Standard library", slot: null, mark: "diamond" },
    ],
    groupOf: (n) => (n.builtin ? "builtin" : n.external ? "external" : scheme.groupOf(n)),
  };
}

/**
 * The directories below the open folder that matter most, by their share of the
 * files and of the imports, so that a small directory everything depends on gets
 * a colour too. A file belongs to the nearest chosen directory above it: large
 * directories are divided by choosing some of their subdirectories as well.
 * Other filters do not matter, so they do not change the colours.
 */
function byDirectory(
  directories: DirectoryStats[],
  top: DirectoryStats,
  directoryOf: (n: GraphNode) => string,
  labelOf: (path: string) => string,
): Scheme {
  const inside = (path: string, dir: string) => dir === "" || path.startsWith(dir + "/");
  const weight = (d: DirectoryStats) => d.files / Math.max(1, top.files) + d.importedBy / Math.max(1, top.importedBy);
  // Parents first: of a chain of single subdirectories the shortest path wins.
  const candidates = directories
    .filter((d) => inside(d.path, top.path))
    .sort((a, b) => a.path.length - b.path.length || a.path.localeCompare(b.path));

  // The files directly in the open folder are a group of their own.
  const own = { ...top };
  for (const d of candidates) {
    if (candidates.some((parent) => inside(d.path, parent.path))) continue;
    own.files -= d.files;
    own.importedBy -= d.importedBy;
  }
  // By path, the weight of a chosen directory without the chosen ones below it.
  const rest = new Map<string, number>();
  if (own.files > 0) rest.set(top.path, weight(own));
  const chosenAbove = (path: string) => {
    let dir = parentOf(path);
    while (dir.length > top.path.length && !rest.has(dir)) dir = parentOf(dir);
    return dir.length > top.path.length ? dir : undefined;
  };
  while ([...rest.values()].filter((w) => w >= MIN_WEIGHT).length < SLOTS) {
    let best: { path: string; weight: number; parent?: string } | undefined;
    let gain = MIN_WEIGHT;
    for (const d of candidates) {
      if (rest.has(d.path)) continue;
      const parent = chosenAbove(d.path);
      let w = weight(d);
      for (const [path, below] of rest) if (inside(path, d.path)) w -= below;
      // Dividing a group is worth as much as the smaller of its two parts.
      const g = parent === undefined ? w : Math.min(w, rest.get(parent)! - w);
      if (g > gain) [best, gain] = [{ path: d.path, weight: w, parent }, g];
    }
    if (!best) break;
    rest.set(best.path, best.weight);
    if (best.parent !== undefined) rest.set(best.parent, rest.get(best.parent)! - best.weight);
  }
  const chosen = [...rest].filter(([, w]) => w > 1e-9).sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]));
  const divided = (path: string) => path !== top.path && [...rest.keys()].some((p) => inside(p, path));
  return {
    groups: chosen.slice(0, SLOTS).map(([path], i) => ({
      key: "/" + path,
      label: (path ? labelOf(path) : "(root)") + (divided(path) ? " (rest)" : ""),
      slot: i,
    })),
    groupOf: (n) => {
      const dir = directoryOf(n);
      if (dir === top.path) return "/" + dir;
      const group = rest.has(dir) ? dir : chosenAbove(dir);
      return group === undefined ? OTHER : "/" + group;
    },
  };
}

function parentOf(path: string) {
  return path.slice(0, Math.max(0, path.lastIndexOf("/")));
}

/** The groups with the most functions on the canvas; those without a key are "other". */
function byLargest(graph: LoadedGraph, keyOf: (n: GraphNode) => string, labelOf: (n: GraphNode) => string): Scheme {
  const members = new Map<string, { n: GraphNode; count: number }>();
  for (const n of graph.nodes.values()) {
    const key = keyOf(n);
    if (key) members.set(key, { n, count: (members.get(key)?.count ?? 0) + 1 });
  }
  return {
    groups: [...members]
      // A colour for a single function among many says nothing.
      .filter(([, { count }]) => count > 1 || members.size <= SLOTS)
      .sort((a, b) => b[1].count - a[1].count || a[0].localeCompare(b[0]))
      .slice(0, SLOTS)
      .map(([key, { n }], i) => ({ key, label: labelOf(n), slot: i })),
    groupOf: keyOf,
  };
}

function byPackage(graph: LoadedGraph, names: PackageNames): Scheme {
  const packageOf = (n: GraphNode): GraphNode => ({ ...n, kind: "package", label: n.package ?? "", language: ecosystemOf(n.language), path: "" });
  const keyOf = (n: GraphNode) => n.package && `${ecosystemOf(n.language)}:${n.package}`;
  return byLargest(graph, (n) => keyOf(n) || "", (n) => names.label(packageOf(n)));
}

/** The largest Louvain communities, named after their most connected file. */
function byCommunity(graph: LoadedGraph, names: PackageNames): Scheme {
  const nameOf = (n: GraphNode) => (n.kind === "package" ? names.label(n) : n.kind === "function" ? fullName(n) : fileName(n.path));
  const hubs = new Map<number, GraphNode>();
  for (const n of graph.nodes.values()) {
    const c = graph.communities.get(n.id);
    if (c === undefined || c >= SLOTS) continue;
    const hub = hubs.get(c);
    if (!hub || n.inDegree + n.outDegree > hub.inDegree + hub.outDegree) hubs.set(c, n);
  }
  return {
    groups: [...hubs]
      .sort((a, b) => a[0] - b[0])
      .map(([c, hub]) => ({ key: String(c), label: "around " + nameOf(hub), slot: c })),
    groupOf: (n) => String(graph.communities.get(n.id) ?? OTHER),
  };
}
