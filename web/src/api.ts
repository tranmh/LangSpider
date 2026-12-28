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
  id: string; // "file:<path>", "package:<language>:<name>", "function:…" or "type:…"
  label: string; // file name, full name of a package, or bare name of a function or type
  kind: "file" | "package" | "function" | "type";
  language: string; // of a package its ecosystem, see ecosystemOf
  path: string; // of the file, also for functions and types; empty for packages
  loc: number;
  inDegree: number; // in the whole repo, not only in this view
  outDegree: number;
  package?: string; // the name of the package that contains it
  // Packages only
  external?: boolean;
  builtin?: boolean; // standard library or platform, also external
  version?: string;
  files?: number;
  // Functions and types only
  qualifiedName?: string;
  functionKind?: "function" | "method" | "constructor" | "module"; // module: calls outside of any function
  typeKind?: string;
  file?: string;
  startLine?: number;
  endLine?: number;
  type?: string; // id of the type that a method belongs to
  externalCalls?: number;
};

/** How sure it is that a call reaches a function; see internal/resolve. */
export type Confidence = "exact" | "import" | "name";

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
  // Between functions, with count and line
  confidence?: Confidence;
  candidates?: number; // functions that the call may reach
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
  functions: number;
  types: number;
  callEdges: Record<Confidence, number>;
  callSites: CallCounts;
};

export type CallCounts = Record<Confidence | "external" | "unresolved", number>;

export type FileCount = { path: string; count: number };

/** The other end of a call. */
export type CalledNode = GraphNode & Required<Pick<GraphEdge, "count" | "line" | "confidence" | "candidates">>;

/** What the details panel shows beyond the neighbours of a node. */
export type Details = {
  node: GraphNode;
  packages?: (GraphNode & { count: number })[]; // of a file: the external packages it uses
  files?: FileCount[]; // of a package: its files with their lines
  importers?: FileCount[]; // the files elsewhere that import it most
  importedBy?: number; // all of them
  dependencies?: Record<string, FileCount[]>; // by package, the files that import it most
  calls?: CallCounts; // in a file or package
  functions?: GraphNode[]; // of a file, or the methods of a type
  types?: GraphNode[]; // of a file
  // Of a function: the first ones, whatever the confidence.
  callers?: CalledNode[];
  callees?: CalledNode[];
  totalCallers?: number;
  totalCallees?: number;
  type?: GraphNode;
  // Of a type
  bases?: GraphNode[];
  subtypes?: GraphNode[];
};

/** A question of the catalogue. The values of a parameter of type "node" are node ids. */
export type Question = { id: string; title: string; description: string; group: string; views: GraphName[]; params: Param[] };

export type GraphName = "files" | "packages" | "calls";
export type ParamValue = string | number | boolean;
export type Params = Record<string, ParamValue>;

export type Param = {
  name: string;
  label: string;
  type: "node" | "int" | "enum" | "bool";
  default?: ParamValue; // missing for nodes
  options?: { value: string; label: string }[];
  min: number;
  max?: number;
  zero?: string; // what an int of 0 means
  views?: GraphName[]; // where it applies; everywhere if missing
};

/** How to draw the graph of an answer. */
export type Highlight = {
  groups: string[] | null; // labels
  ordered: boolean; // the groups after the first are steps of a scale
  groupOf: Record<string, number> | null; // by node id
  path: string[] | null; // ids of edges to emphasise
  root?: string;
  chain?: string[]; // node ids to lay out one after the other
};

export type Chart = { title: string; ordered: boolean; axis: string; unit: string; bars: { label: string; value: number }[] };

export type Answer = {
  summary: string;
  columns: string[];
  rows: Cell[][];
  totalRows: number;
  charts: Chart[];
  graph: Graph | null;
  highlight: Highlight;
  cypher: string;
  moved?: Record<string, string>; // new ids of functions in the parameters, by parameter
  ms: number;
};

export type CypherResult = {
  columns: string[];
  rows: Cell[][];
  graph: Graph;
  stats: { rows: number; truncated: boolean; ms: number };
};

export type NodeCell = { _node: string; labels: string[]; props: Record<string, Cell> };
export type RelationshipCell = { _rel: string; props: Record<string, Cell>; reversed?: boolean };
export type PathCell = { _path: (NodeCell | RelationshipCell)[] };
export type Cell = string | number | boolean | null | NodeCell | RelationshipCell | PathCell | Cell[] | { [key: string]: Cell };

export type Provider = { id: string; label: string; available: boolean; reason?: string; hint?: string; model: string; default: boolean };

export type AskPhase = "thinking" | "querying" | "correcting" | "summarising";

export type AskRequest = {
  repo: string;
  question: string;
  provider?: string;
  history: { question: string; cypher: string; builtin?: { id: string; params: Params }; result: string }[];
  context: { view: GraphName; selected: string };
  summarise: boolean;
};

/** What the model has made of a question: a query or a built-in question with its result, or clarify or cannot. */
export type ModelAnswer = Partial<CypherResult> & {
  clarify?: string; // a question back
  candidates?: { id: string; label: string; question: string }[]; // what may be meant; question names it in full
  cannot?: string; // the reason
  title?: string;
  kind?: "table" | "graph" | "number";
  cypher?: string;
  builtin?: { id: string; title: string; params: Params }; // what has the answer, in place of the query
  charts?: Chart[]; // of a built-in question, as highlight
  highlight?: Highlight;
  explanation?: string;
  summary?: string;
  corrected?: string; // what was wrong with the first query
  attempts: number;
  provider: string;
  model: string;
  ms: number;
  usage: { inputTokens: number; outputTokens: number; costUSD?: number };
};

type AskEvent = { phase: AskPhase } | { phase: "done"; result: ModelAnswer } | ({ phase: "error"; status: number; error: string } & Record<string, unknown>);

type SchemaEntry = { name: string; properties: { name: string; type: string }[] };
export type Schema = { nodes: SchemaEntry[]; relationships: (SchemaEntry & { patterns: [from: string, to: string][] })[] };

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
  functions: number;
  callEdges: Record<Confidence, number>;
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
  | { view: "packages"; languages: string[]; external: boolean; builtin: boolean; limit: number }
  | { view: "calls"; focus: string; depth: number; direction: Direction; confidence: Confidence; limit: number }
  | {
      view: "calls";
      focus?: undefined;
      languages: string[];
      pathPrefix: string;
      file: string;
      package: string;
      confidence: Confidence;
      limit: number;
    };

export type Direction = "in" | "out" | "both";

type NeighborQuery = { depth?: number; direction?: Direction; limit: number; confidence?: Confidence };

/** Asks the model, which takes a while; the server tells what it is doing. */
async function askModel(body: AskRequest, onPhase: (phase: AskPhase) => void, signal: AbortSignal): Promise<ModelAnswer> {
  const lost = "The connection to the LangSpider server was lost.";
  let text = "";
  try {
    const res = await fetch("/api/ask", {
      method: "POST",
      headers: { "Content-Type": "application/json", Accept: "text/event-stream" },
      body: JSON.stringify(body),
      signal,
    });
    if (!res.ok || !res.body) {
      const problem = await res.json().catch(() => undefined);
      throw new ApiError(res.status, problem?.error ?? `The server answered with HTTP ${res.status}.`, problem);
    }
    const reader = res.body.pipeThrough(new TextDecoderStream()).getReader();
    for (;;) {
      const { done, value } = await reader.read();
      if (done) throw new ApiError(0, lost);
      const events = (text + value).split("\n\n");
      text = events.pop()!;
      for (const line of events) {
        const event = JSON.parse(line.slice("data: ".length)) as AskEvent;
        if (event.phase === "done") return event.result;
        if (event.phase === "error") throw new ApiError(event.status, event.error, event);
        onPhase(event.phase);
      }
    }
  } catch (err) {
    if (signal.aborted || err instanceof ApiError) throw err;
    throw new ApiError(0, lost);
  }
}

const post = <T>(path: string, body: unknown, signal?: AbortSignal) =>
  request<T>(path, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body), signal });

export const api = {
  questions: async () => (await request<{ questions: Question[] }>("/api/queries")).questions,
  ask: (id: string, repo: string, params: Params, signal?: AbortSignal) =>
    post<Answer>(`/api/queries/${encodeURIComponent(id)}`, { repo, params }, signal),
  cypher: (repo: string, query: string, signal?: AbortSignal) => post<CypherResult>("/api/cypher", { repo, query }, signal),
  providers: () => request<Provider[]>("/api/ask/providers"),
  askModel,
  schema: () => request<Schema>("/api/cypher/schema"),
  health: () => request<Health>("/api/health"),
  repos: (signal?: AbortSignal) => request<Repo[]>("/api/repos", { signal }),
  addRepo: (source: string) =>
    post<{ id: string }>("/api/repos", { source }),
  deleteRepo: (id: string) => request<void>(repoPath(id), { method: "DELETE" }),
  eventsUrl: (id: string) => `${repoPath(id)}/events`,
  stats: (id: string, signal?: AbortSignal) => request<Stats>(`${repoPath(id)}/stats`, { signal }),
  graph: (id: string, q: GraphQuery, signal?: AbortSignal) => {
    if (q.view === "calls" && q.focus) return api.neighbors(id, q.focus, q, signal);
    const params = new URLSearchParams({ view: q.view, limit: String(q.limit) });
    if ("languages" in q && q.languages.length) params.set("lang", q.languages.join(","));
    if ("pathPrefix" in q && q.pathPrefix) params.set("pathPrefix", q.pathPrefix);
    if (q.view === "calls" && q.focus === undefined) {
      params.set("minConfidence", q.confidence);
      if (q.file) params.set("file", q.file);
      if (q.package) params.set("package", q.package);
    }
    if (q.view === "packages") {
      params.set("external", String(q.external));
      params.set("builtin", String(q.builtin));
    }
    return request<Graph>(`${repoPath(id)}/graph?${params}`, { signal });
  },
  neighbors: (id: string, node: string, q: NeighborQuery, signal?: AbortSignal) => {
    const { depth = 1, direction = "both", limit, confidence = "import" } = q;
    const params = new URLSearchParams({ node, depth: String(depth), direction, limit: String(limit), minConfidence: confidence });
    return request<Graph>(`${repoPath(id)}/neighbors?${params}`, { signal });
  },
  search: async (id: string, kind: "file" | "package" | "function", q: string, limit: number, signal?: AbortSignal) => {
    const params = new URLSearchParams({ kind, q, limit: String(limit) });
    return (await request<{ nodes: GraphNode[] }>(`${repoPath(id)}/search?${params}`, { signal })).nodes;
  },
  details: (id: string, node: string, signal?: AbortSignal) =>
    request<Details>(`${repoPath(id)}/details?${new URLSearchParams({ node })}`, { signal }),
};
