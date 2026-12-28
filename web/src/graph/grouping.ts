import type { DirectoryStats, GraphNode, Stats } from "../api";
import { languageName } from "../format";
import type { ColorBy } from "../viewState";
import type { LoadedGraph } from "./model";

export type Group = {
  key: string;
  label: string;
  /** Index into the categorical palette, or null for the neutral "other" colour. */
  slot: number | null;
  count: number; // nodes on the canvas
};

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

type Scheme = { groups: { key: string; label: string; slot: number | null }[]; groupOf: Grouping["groupOf"] };

export function computeGrouping(colorBy: ColorBy, graph: LoadedGraph, stats: Stats, folder: string): Grouping {
  const scheme =
    colorBy === "language" ? byLanguage(stats) : colorBy === "directory" ? byDirectory(stats, folder) : byCommunity(graph);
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

function byLanguage(stats: Stats): Scheme {
  return {
    groups: stats.languages
      .filter((l) => l.name in languageSlots)
      .map((l) => ({ key: l.name, label: languageName(l.name), slot: languageSlots[l.name] })),
    groupOf: (n) => n.language,
  };
}

/**
 * The directories below the open folder that matter most, by their share of the
 * files and of the imports, so that a small directory everything depends on gets
 * a colour too. A file belongs to the nearest chosen directory above it: large
 * directories are divided by choosing some of their subdirectories as well.
 * Other filters do not matter, so they do not change the colours.
 */
function byDirectory(stats: Stats, folder: string): Scheme {
  const top = stats.directories.find((d) => d.path + "/" === folder) ?? {
    path: "",
    files: stats.files,
    importedBy: stats.importEdges,
  };
  const inside = (path: string, dir: string) => dir === "" || path.startsWith(dir + "/");
  const weight = (d: DirectoryStats) => d.files / Math.max(1, top.files) + d.importedBy / Math.max(1, top.importedBy);
  // Parents first: of a chain of single subdirectories the shortest path wins.
  const candidates = stats.directories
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
      label: (path ? path + "/" : "(root)") + (divided(path) ? " (rest)" : ""),
      slot: i,
    })),
    groupOf: (n) => {
      const dir = parentOf(n.path);
      if (dir === top.path) return "/" + dir;
      const group = rest.has(dir) ? dir : chosenAbove(dir);
      return group === undefined ? OTHER : "/" + group;
    },
  };
}

function parentOf(path: string) {
  return path.slice(0, Math.max(0, path.lastIndexOf("/")));
}

/** The largest Louvain communities, named after their most connected file. */
function byCommunity(graph: LoadedGraph): Scheme {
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
      .map(([c, hub]) => ({ key: String(c), label: "around " + hub.path.split("/").slice(-2).join("/"), slot: c })),
    groupOf: (n) => String(graph.communities.get(n.id) ?? OTHER),
  };
}
