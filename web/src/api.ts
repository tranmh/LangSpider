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
  id: string; // "<kind>:<key>", for files "file:<path>"
  label: string;
  kind: string;
  language: string;
  path: string;
  loc: number;
  inDegree: number; // in the whole repo, not only in this view
  outDegree: number;
};

export type GraphEdge = {
  id: string;
  source: string;
  target: string;
  kind: string;
  count: number;
  raw: string;
  line: number;
  importKind: string;
  typeOnly: boolean;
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

export type Stats = {
  files: number;
  loc: number;
  importEdges: number;
  languages: { name: string; files: number; loc: number }[];
  directories: DirectoryStats[];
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

export type GraphQuery = { languages: string[]; pathPrefix: string; limit: number };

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
    const params = new URLSearchParams({ view: "files", limit: String(q.limit) });
    if (q.languages.length) params.set("lang", q.languages.join(","));
    if (q.pathPrefix) params.set("pathPrefix", q.pathPrefix);
    return request<Graph>(`${repoPath(id)}/graph?${params}`, { signal });
  },
  neighbors: (id: string, node: string, limit: number, signal?: AbortSignal) => {
    const params = new URLSearchParams({ node, depth: "1", direction: "both", limit: String(limit) });
    return request<Graph>(`${repoPath(id)}/neighbors?${params}`, { signal });
  },
};
