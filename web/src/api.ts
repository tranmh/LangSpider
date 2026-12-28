// Typed client for the backend; the shapes mirror internal/graph and internal/ingest.

export type Repo = {
  id: string;
  name: string;
  url: string;
  commit: string;
  ingestedAt: string | null;
  files: number;
};

export type GraphNode = {
  id: string; // "file:<path>" or "package:<language>:<name>"
  label: string; // file name, or the full name of a package
  kind: "file" | "package";
  language: string; // of a package its ecosystem, see ecosystemOf
  path: string; // empty for packages
  loc: number;
  inDegree: number; // in the whole repo, not only in this view
  outDegree: number;
  package?: string; // of a file: the name of its package
  // Packages only
  external?: boolean;
  builtin?: boolean; // standard library or platform, also external
  version?: string;
  files?: number;
};

export type GraphEdge = {
  id: string;
  source: string;
  target: string;
  kind: string;
  // Between files; the server leaves out zero values.
  count?: number;
  raw?: string;
  line?: number;
  importKind?: string;
  typeOnly?: boolean;
  ambiguous?: boolean; // the most likely of several candidates
  // Between packages
  weight?: number; // number of imports
  files?: number; // that contain them
};

export type Graph = {
  nodes: GraphNode[];
  edges: GraphEdge[];
  total: { nodes: number; edges: number };
  truncated: boolean;
};

export type DirectoryStats = {
  path: string;
  files: number; // including subdirectories
  importedBy: number; // imports of these files
};

type PackageCounts = { internal: number; external: number; builtin: number };

export type DeclaredDependency = {
  id: string; // of the package node
  name: string;
  language: string;
  version: string;
  scope: "runtime" | "dev" | "optional" | "peer" | "indirect";
  manifest: string;
  used: boolean;
};

export type Stats = {
  files: number;
  loc: number;
  importEdges: number;
  languages: { name: string; files: number; loc: number }[];
  directories: DirectoryStats[];
  packages: PackageCounts & { dependencies: number; languages: (PackageCounts & { name: string })[] };
  dependencies: DeclaredDependency[];
};

export type FileCount = { path: string; count: number };

/** What the details panel shows beyond the neighbours of a node. */
export type Details = {
  packages?: (GraphNode & { count: number })[]; // of a file: the external packages it uses
  files?: FileCount[]; // of a package: its files with their lines
  importers?: FileCount[]; // the files elsewhere that import it most
  importedBy?: number; // all of them
  dependencies?: Record<string, FileCount[]>; // by package, the files that import it most
};

export type Health = {
  status: "ok" | "degraded";
  neo4j: { connected: boolean; error?: string };
};

export type IngestSummary = {
  files: Record<string, number>;
  importEdges: number;
  imports: number;
  internalImports: number;
  assetImports: number;
  externalImports: number;
  unresolved: number;
  packages: number;
  externalPackages: number;
  parseErrors: number;
  durationMs: number;
};

export type IngestEvent = {
  phase: "clone" | "list" | "parse" | "resolve" | "write" | "done" | "error";
  done: number;
  total: number;
  error?: string;
  summary?: IngestSummary;
};

export class ApiError extends Error {
  constructor(
    readonly status: number, // 0 if the server could not be reached
    message: string,
    readonly body: Record<string, unknown> = {},
  ) {
    super(message);
  }
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  let res: Response;
  try {
    res = await fetch(path, init);
  } catch (err) {
    if (init?.signal?.aborted) throw err;
    throw new ApiError(0, "The LangSpider server is not reachable.");
  }
  if (res.status === 204) return undefined as T;
  const body = await res.json().catch(() => undefined);
  if (!res.ok) {
    throw new ApiError(res.status, body?.error ?? `The server answered with HTTP ${res.status}.`, body);
  }
  return body as T;
}

const repoPath = (id: string) => `/api/repos/${encodeURIComponent(id)}`;

export type GraphQuery =
  | { view: "files"; languages: string[]; pathPrefix: string; limit: number }
  | { view: "packages"; languages: string[]; external: boolean; builtin: boolean; limit: number };

export const api = {
  health: () => request<Health>("/api/health"),
  repos: (signal?: AbortSignal) => request<Repo[]>("/api/repos", { signal }),
  addRepo: (source: string) =>
    request<{ id: string }>("/api/repos", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ source }),
    }),
  deleteRepo: (id: string) => request<void>(repoPath(id), { method: "DELETE" }),
  eventsUrl: (id: string) => `${repoPath(id)}/events`,
  stats: (id: string, signal?: AbortSignal) => request<Stats>(`${repoPath(id)}/stats`, { signal }),
  graph: (id: string, q: GraphQuery, signal?: AbortSignal) => {
    const params = new URLSearchParams({ view: q.view, limit: String(q.limit) });
    if (q.languages.length) params.set("lang", q.languages.join(","));
    if (q.view === "packages") {
      params.set("external", String(q.external));
      params.set("builtin", String(q.builtin));
    } else if (q.pathPrefix) params.set("pathPrefix", q.pathPrefix);
    return request<Graph>(`${repoPath(id)}/graph?${params}`, { signal });
  },
  neighbors: (id: string, node: string, limit: number, signal?: AbortSignal) => {
    const params = new URLSearchParams({ node, depth: "1", direction: "both", limit: String(limit) });
    return request<Graph>(`${repoPath(id)}/neighbors?${params}`, { signal });
  },
  details: (id: string, node: string, signal?: AbortSignal) =>
    request<Details>(`${repoPath(id)}/details?${new URLSearchParams({ node })}`, { signal }),
};
