import { UndirectedGraph } from "graphology";
import louvain from "graphology-communities-louvain";
import type { Graph, GraphEdge, GraphNode, Highlight } from "../api";
import type { ViewName } from "../viewState";

/** The part of a repo that is on the canvas: a server response plus expansions. */
export type LoadedGraph = {
  repo: string;
  /** Identifies the content: repo, version and filters. */
  view: string;
  kind: ViewName | "result";
  /** Changes on every fetch, but not when nodes are added by an expansion. */
  key: number;
  nodes: Map<string, GraphNode>;
  edges: Map<string, GraphEdge>;
  total: Graph["total"];
  truncated: boolean;
  /** The node in the centre, whose callers and callees these are. */
  root?: string;
  /** Only one side of the root is of interest: what it leads to, or what leads to it. */
  side?: "in" | "out";
  /** Of a result: what stands out. */
  highlight?: Highlight;
  /** Edges that are emphasised. */
  path?: Set<string>;
  communities: Map<string, number>;
  /** The node that the last expansion started from. */
  origin?: string;
};

let nextKey = 1;

export function loadedGraph(repo: string, view: string, kind: LoadedGraph["kind"], g: Graph, root?: string): LoadedGraph {
  const nodes = new Map(g.nodes.map((n) => [n.id, n]));
  const edges = new Map(g.edges.filter((e) => nodes.has(e.source) && nodes.has(e.target)).map((e) => [e.id, e]));
  return {
    repo,
    view,
    kind,
    key: nextKey++,
    nodes,
    edges,
    total: g.total,
    truncated: g.truncated,
    root,
    communities: detectCommunities(nodes, edges),
  };
}

/** Its nodes are in columns, so there is nothing to arrange. */
export const isFixed = (g: LoadedGraph | undefined) => g !== undefined && (g.highlight?.chain !== undefined || isList(g) || (g.root !== undefined && g.nodes.has(g.root)));

/** A result without any links between its nodes. */
export const isList = (g: LoadedGraph) => g.kind === "result" && g.edges.size === 0 && g.nodes.size > 0 && !(g.root && g.nodes.has(g.root));

/** The answer to a question or the nodes and relationships that a query found. */
export function resultGraph(repo: string, view: string, g: Graph, highlight?: Highlight, side?: "in" | "out"): LoadedGraph {
  return { ...loadedGraph(repo, view, "result", g, highlight?.root), side, highlight, path: new Set(highlight?.path) };
}

/** Adds nodes around origin, and those edges that have both ends in the result. */
export function expandGraph(g: LoadedGraph, origin: string, nodes: GraphNode[], edges: GraphEdge[]): LoadedGraph {
  const next = { ...g, nodes: new Map(g.nodes), edges: new Map(g.edges), communities: new Map(g.communities), origin };
  for (const n of nodes) {
    if (next.nodes.has(n.id)) continue;
    next.nodes.set(n.id, n);
    // Detecting communities anew would recolour the whole canvas.
    const community = g.communities.get(origin);
    if (community !== undefined) next.communities.set(n.id, community);
  }
  for (const e of edges) {
    if (next.nodes.has(e.source) && next.nodes.has(e.target)) next.edges.set(e.id, e);
  }
  return next;
}

/** How many imports or calls an edge between packages or functions stands for. */
export const multiplicity = (e: GraphEdge) => e.weight ?? (e.kind === "calls" ? e.count : undefined);

/**
 * Weight of each edge by id, so that every import statement counts the same:
 * one Go import links to all files of a package, which would otherwise pull as
 * strongly as that many imports. Between packages and functions their number
 * counts, but a hundred do not pull a hundred times as strongly as one.
 */
export function edgeWeights(edges: Iterable<GraphEdge>): Map<string, number> {
  const statement = (e: GraphEdge) => `${e.source}\n${e.line}\n${e.raw}`;
  const fanOut = new Map<string, number>();
  const all = [...edges];
  for (const e of all) fanOut.set(statement(e), (fanOut.get(statement(e)) ?? 0) + 1);
  return new Map(
    all.map((e) => {
      const n = multiplicity(e);
      return [e.id, n ? (1 + Math.log2(n)) * (e.confidence === "name" ? 0.4 : 1) : 1 / fanOut.get(statement(e))!];
    }),
  );
}

/** Louvain communities, numbered by size. Files without imports are left out. */
function detectCommunities(nodes: Map<string, GraphNode>, edges: Map<string, GraphEdge>): Map<string, number> {
  const g = new UndirectedGraph();
  const weights = edgeWeights(edges.values());
  for (const e of edges.values()) {
    if (e.source === e.target) continue;
    g.mergeNode(e.source);
    g.mergeNode(e.target);
    g.updateEdge(e.source, e.target, (attr) => ({ weight: (attr.weight ?? 0) + weights.get(e.id)! }));
  }
  if (g.size === 0) return new Map();
  const found = louvain(g, { rng: seededRandom(1) });
  const sizes = new Map<number, number>();
  for (const c of Object.values(found)) sizes.set(c, (sizes.get(c) ?? 0) + 1);
  const rank = new Map([...sizes].sort((a, b) => b[1] - a[1] || a[0] - b[0]).map(([c], i) => [c, i]));
  return new Map([...nodes.keys()].filter((id) => id in found).map((id) => [id, rank.get(found[id])!]));
}

/** Mulberry32: layouts and communities must not change between reloads. */
export function seededRandom(seed: number): () => number {
  return () => {
    seed = (seed + 0x6d2b79f5) | 0;
    let t = Math.imul(seed ^ (seed >>> 15), 1 | seed);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}
