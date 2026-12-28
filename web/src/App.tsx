import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { api, type GraphNode, type GraphQuery, type Repo } from "./api";
import { AddRepoDialog } from "./components/AddRepoDialog";
import { FileDetails, RepoDetails } from "./components/DetailsPanel";
import { Dialog } from "./components/Dialog";
import { Drawer } from "./components/Drawer";
import { FunctionDetails } from "./components/FunctionDetails";
import { FilterRail } from "./components/FilterRail";
import { GraphCanvas } from "./components/GraphCanvas";
import { Icon, Logo } from "./components/Icon";
import { Legend } from "./components/Legend";
import { PackageDetails } from "./components/PackageDetails";
import { ScopeBar } from "./components/ScopeBar";
import { TopBar } from "./components/TopBar";
import { count, plural } from "./format";
import { computeGrouping } from "./graph/grouping";
import { expandGraph, loadedGraph, type LoadedGraph } from "./graph/model";
import { nameInId } from "./graph/names";
import { toApiError, useAsync, useIngest } from "./hooks";
import { useTheme } from "./theme";
import { callFocus, callScope, coloringOf, LIMITS, openRepo, openView, useViewState, type CallScope } from "./viewState";

const LAST_REPO = "langspider.repo";
const EXPAND_LIMIT = 150; // nodes added at once
const NEIGHBOR_LIMIT = 10_000; // the details panel lists all of them

export function App() {
  const [theme, toggleTheme] = useTheme();
  const [view, patch] = useViewState();
  const [version, setVersion] = useState(0); // of the data on the server
  const reload = useCallback(() => setVersion((v) => v + 1), []);

  const repos = useAsync(api.repos, [version]);
  const repo = repos.data?.find((r) => r.id === view.repo);
  useEffect(() => {
    if (!repos.data) return;
    if (repo) localStorage.setItem(LAST_REPO, repo.id);
    else {
      const last = localStorage.getItem(LAST_REPO);
      const next = repos.data.find((r) => r.id === last) ?? repos.data[0];
      if (next || view.repo) patch(openRepo(next?.id ?? ""));
    }
  }, [repos.data, repo]);

  // An ingest changes ingestedAt and with it everything below.
  const repoKey = repo && `${repo.id} ${repo.ingestedAt}`;
  const { languages, pathPrefix, external, builtin, limit, focus, confidence } = view;
  const packages = view.view === "packages";
  const calls = view.view === "calls";
  const stats = useAsync(
    repo ? async (signal) => ({ repo: repo.id, ...(await api.stats(repo.id, signal)) }) : null,
    [repoKey, version],
  );
  const query: GraphQuery = calls
    ? focus
      ? { view: "calls", focus, depth: view.depth, direction: view.direction, confidence, limit }
      : { view: "calls", languages, pathPrefix, file: view.file, package: view.package, confidence, limit }
    : packages
      ? { view: "packages", languages, external, builtin, limit }
      : { view: "files", languages, pathPrefix, limit };
  const viewKey = `${repoKey} ${JSON.stringify(query)}`;
  const fetched = useAsync(
    repo ? async (signal) => loadedGraph(repo.id, viewKey, query.view, await api.graph(repo.id, query, signal), focus) : null,
    [viewKey, version],
  );
  // The fetched graph plus what the user expanded since.
  const [expanded, setExpanded] = useState<LoadedGraph>();
  const latest = expanded && expanded.key === fetched.data?.key ? expanded : fetched.data;

  // Swap repos in one go, once both parts have arrived.
  const [shown, setShown] = useState<{ graph: LoadedGraph; stats: NonNullable<typeof stats.data>; repo: Repo; folder: string }>();
  if (repo && latest && stats.data && latest.view === viewKey && stats.data.repo === repo.id) {
    if (shown?.graph !== latest || shown.stats !== stats.data || shown.repo !== repo) {
      setShown({ graph: latest, stats: stats.data, repo, folder: pathPrefix });
    }
  } else if (shown && repos.data && !repos.data.some((r) => r.id === shown.repo.id)) {
    setShown(undefined); // deleted
  }
  const graph = shown?.graph;
  const loading = repos.loading || fetched.loading || stats.loading;

  const coloring = coloringOf(view);
  const grouping = useMemo(
    () => shown && computeGrouping(coloring, shown.graph, shown.stats, shown.folder),
    [shown, coloring],
  );
  const hasTypeOnly = useMemo(() => [...(graph?.edges.values() ?? [])].some((e) => e.typeOnly), [graph]);
  const [legendGroup, setLegendGroup] = useState("");
  const nodes = useMemo(() => [...(graph?.nodes.values() ?? [])], [graph]);

  // Selection

  const [flight, setFlight] = useState<{ node: string }>();
  const [notice, setNotice] = useState("");
  useEffect(() => {
    if (!notice) return;
    const timer = setTimeout(() => setNotice(""), 4000);
    return () => clearTimeout(timer);
  }, [notice]);

  const selected = graph && view.repo === graph.repo ? graph.nodes.get(view.node) : undefined;
  const neighbors = useAsync(
    selected && selected.kind !== "function" && graph
      ? (signal) => api.neighbors(graph.repo, selected.id, { limit: NEIGHBOR_LIMIT }, signal)
      : null,
    [graph?.repo, selected?.id, version],
  );
  const details = useAsync(
    selected && graph
      ? async (signal) => (api.details(graph.repo, selected.id, signal))
      : null,
    [graph?.repo, selected?.id, version],
  );
  const selectedDetails = details.data?.node.id === selected?.id ? details.data : undefined;

  /** Selects a node and centres it, adding it to the canvas or changing the view if needed. */
  async function navigate(id: string) {
    if (!graph) return;
    const kind = id.startsWith("package:") ? "packages" : id.startsWith("function:") ? "calls" : "files";
    if (kind !== graph.kind) {
      if (kind === "calls") {
        patch({ ...openView(view, kind), ...callFocus(id) });
        return;
      }
      linked.current = id;
      patch({ ...openView(view, kind), node: id });
      return;
    }
    if (!graph.nodes.has(id)) {
      try {
        const around = await api.neighbors(graph.repo, id, { limit: NEIGHBOR_LIMIT, confidence });
        // Place it next to where the user came from, or to any neighbour.
        const known = around.nodes.filter((n) => graph.nodes.has(n.id));
        const origin = known.find((n) => n.id === selected?.id) ?? known[0];
        setExpanded(expandGraph(graph, origin?.id ?? selected?.id ?? "", around.nodes.slice(0, 1), around.edges));
      } catch (err) {
        patch({ node: "" });
        setNotice(toApiError(err).message);
        return;
      }
    }
    patch({ node: id });
    setFlight({ node: id });
  }

  const focusOn = (id: string) => patch(callFocus(id));
  const openCalls = (scope: CallScope) => patch({ ...openView(view, "calls"), ...callScope(scope) });

  async function expand(id: string) {
    const node = graph?.nodes.get(id);
    if (!graph || !node) return;
    try {
      const around = await api.neighbors(graph.repo, id, { limit: NEIGHBOR_LIMIT, confidence });
      const wanted = (n: GraphNode) => !n.external || (n.builtin ? builtin : external);
      const fresh = around.nodes.filter((n) => !graph.nodes.has(n.id) && wanted(n));
      if (fresh.length === 0) {
        setNotice(
          around.nodes.every(wanted)
            ? `All neighbours of ${node.label} are already shown`
            : `The other neighbours of ${node.label} are of a kind that is switched off`,
        );
        return;
      }
      const added = fresh.slice(0, EXPAND_LIMIT);
      setExpanded(expandGraph(graph, id, added, around.edges));
      setNotice(
        added.length < fresh.length
          ? `Added the ${added.length} most connected of ${count(fresh.length)} missing neighbours`
          : `Added ${plural(added.length, "neighbour")} of ${node.label}`,
      );
    } catch (err) {
      setNotice(toApiError(err).message);
    }
  }

  // A link may name a node beyond the limit: bring it in once. After a
  // filter change, a selected node that is filtered out is deselected instead.
  const linked = useRef(view.node);
  useEffect(() => {
    if (!graph || !view.node || view.repo !== graph.repo || view.view !== graph.kind || loading) return;
    if (linked.current) {
      linked.current = "";
      if (view.node !== graph.root) void navigate(view.node); // all around the root is in view already
    } else if (!graph.nodes.has(view.node)) patch({ node: "" });
  }, [graph, loading]);

  // The id of a function has its line, so an old link may lead nowhere.
  const missing = calls && focus !== "" && fetched.error?.status === 404;
  useEffect(() => {
    if (!missing) return;
    patch({ focus: "", node: "" });
    setNotice(`${nameInId(focus)} is no longer at that place in the code`);
  }, [missing]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape" && !document.querySelector("dialog[open]")) patch({ node: "" });
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, []);

  // Dialogs

  const [adding, setAdding] = useState(false);
  const [deleting, setDeleting] = useState<Repo>();
  const ingest = useIngest((id) => {
    patch(openRepo(id));
    reload();
  });
  const openAdd = () => setAdding(true);

  const error = repos.error ?? (missing ? undefined : fetched.error) ?? stats.error;

  let main: ReactNode;
  if (error) main = <Failure message={error.message} onRetry={reload} />;
  else if (repos.data?.length === 0) {
    main = (
      <Message title="No repositories yet" icon={<Logo />}>
        <p>Add a git repository to see how its files depend on each other and which functions call which.</p>
        <button className="button button-primary" onClick={openAdd}>
          <Icon name="plus" size={14} /> Add repository
        </button>
      </Message>
    );
  } else if (!shown || !graph || !grouping) {
    main = (
      <Message title="Loading graph">
        <span className="spinner" />
      </Message>
    );
  } else {
    const filtered = languages.length > 0 || (packages ? !external : pathPrefix !== "" || (calls && view.file + view.package !== ""));
    const noun = packages ? "package" : calls ? "function" : "file";
    main = (
      <>
        <GraphCanvas
          graph={graph}
          grouping={grouping}
          sizeBy={view.sizeBy}
          typeOnly={view.typeOnly}
          isolated={view.isolated}
          selected={selected?.id ?? ""}
          legendGroup={legendGroup}
          flight={flight}
          theme={theme}
          stale={loading}
          onSelect={(node) => patch({ node })}
          onExpand={(id) => (graph.kind === "calls" ? focusOn(id) : void expand(id))}
        />
        {graph.nodes.size === 0 && !loading && (
          <div className="canvas-message">
            <Message title={filtered ? `No ${noun} matches the filters` : `No ${noun === "file" ? "source file" : noun}s`}>
              {filtered ? (
                <button className="button" onClick={() => patch({ languages: [], pathPrefix: "", file: "", package: "", external: true })}>
                  Clear filters
                </button>
              ) : (
                <p>{shown.repo.name} has none in a supported language.</p>
              )}
            </Message>
          </div>
        )}
        <div className="canvas-top">
          {calls && <ScopeBar view={view} onSelect={navigate} onChange={patch} />}
          {graph.nodes.size < graph.total.nodes && (
            <Truncation
              noun={`${noun}s`}
              order={graph.root ? "the nearest" : "the most connected"}
              shown={graph.nodes.size}
              total={graph.total.nodes}
              limit={limit}
              onLimit={(n) => patch({ limit: n })}
            />
          )}
        </div>
      </>
    );
  }

  return (
    <div className="app">
      <TopBar
        repos={repos.data ?? []}
        repo={repo}
        job={ingest.job}
        view={view.view}
        nodes={nodes}
        truncated={graph !== undefined && graph.nodes.size < graph.total.nodes}
        theme={theme}
        onRepo={(id) => patch(openRepo(id))}
        onView={(v) => v !== view.view && patch(openView(view, v))}
        onAdd={openAdd}
        onDelete={setDeleting}
        onNode={(id) => (calls && !graph?.nodes.has(id) ? focusOn(id) : void navigate(id))}
        onTheme={toggleTheme}
      />
      <FilterRail
        stats={shown?.stats}
        view={view}
        total={graph?.kind === view.view ? graph.total.nodes : undefined}
        legend={
          grouping &&
          graph &&
          !error && (
            <Legend
              kind={graph.kind}
              grouping={grouping}
              typeOnly={hasTypeOnly && view.typeOnly}
              confidence={confidence}
              onHover={setLegendGroup}
            />
          )
        }
        onChange={patch}
      />
      <main>
        {main}
        <div className="toast" role="status">
          {notice && <span>{notice}</span>}
        </div>
      </main>
      {selected?.kind === "function" ? (
        <FunctionDetails
          key={selected.id}
          node={selected}
          details={selectedDetails}
          focused={graph?.root === selected.id}
          onNavigate={navigate}
          onFocus={focusOn}
          onExpand={expand}
          onClose={() => patch({ node: "" })}
        />
      ) : selected?.kind === "package" && shown ? (
        <PackageDetails
          key={selected.id}
          node={selected}
          neighbors={neighbors}
          details={selectedDetails}
          declared={shown.stats.dependencies}
          onNavigate={navigate}
          onExpand={expand}
          onCalls={openCalls}
          onClose={() => patch({ node: "" })}
        />
      ) : selected ? (
        <FileDetails
          key={selected.id}
          node={selected}
          neighbors={neighbors}
          details={selectedDetails}
          onNavigate={navigate}
          onExpand={expand}
          onFolder={(pathPrefix) => patch({ pathPrefix })}
          onCalls={openCalls}
          onClose={() => patch({ node: "" })}
        />
      ) : shown && !error ? (
        <RepoDetails kind={shown.graph.kind} repo={shown.repo} stats={shown.stats} nodes={nodes} onNavigate={navigate} />
      ) : (
        <aside className="details" />
      )}
      <Drawer />
      {adding && (
        <AddRepoDialog
          job={ingest.job}
          onStart={ingest.start}
          onReset={ingest.clear}
          onClose={() => {
            setAdding(false);
            const phase = ingest.job?.event?.phase;
            if (ingest.job?.error || phase === "done" || phase === "error") ingest.clear();
          }}
        />
      )}
      {deleting && (
        <DeleteDialog
          repo={deleting}
          onClose={() => setDeleting(undefined)}
          onDeleted={() => {
            setDeleting(undefined);
            reload();
          }}
        />
      )}
    </div>
  );
}

function Message({ title, icon, children }: { title: string; icon?: ReactNode; children: ReactNode }) {
  return (
    <div className="message">
      {icon}
      <h2>{title}</h2>
      {children}
    </div>
  );
}

/** Asks the server what is wrong and retries by itself once it is healthy. */
function Failure({ message, onRetry }: { message: string; onRetry: () => void }) {
  const [cause, setCause] = useState<"server" | "database" | "request">();
  useEffect(() => {
    let previous: typeof cause;
    const check = async () => {
      const health = await api.health().catch(() => undefined);
      const now = !health ? "server" : !health.neo4j.connected ? "database" : "request";
      if (now === "request" && previous && previous !== "request") onRetry();
      previous = now;
      setCause(now);
    };
    void check();
    const timer = setInterval(check, 3000);
    return () => clearInterval(timer);
  }, [onRetry]);
  if (!cause) return null;
  return (
    <Message title={{ server: "Server not reachable", database: "Neo4j is not reachable", request: "Could not load the graph" }[cause]}>
      <p>
        {cause === "server" && (
          <>
            LangSpider is not running or has stopped. Start it with <code>bin/langspider serve</code>.
          </>
        )}
        {cause === "database" && (
          <>
            The server is up but cannot connect to its database. Start it with <code>make up</code>.
          </>
        )}
        {cause === "request" && message}
      </p>
      {cause !== "request" && <p className="muted">This page continues as soon as it is back.</p>}
      <button className="button" onClick={onRetry}>
        Try again
      </button>
    </Message>
  );
}

function Truncation(props: { noun: string; order: string; shown: number; total: number; limit: number; onLimit: (limit: number) => void }) {
  const next = LIMITS.find((l) => l > props.limit);
  return (
    <div className="truncation">
      Showing {count(props.shown)} of {count(props.total)} {props.noun}, {props.order} first
      {next && (
        <button className="link" onClick={() => props.onLimit(next)}>
          {next >= props.total ? "Show all" : `Show ${count(next)}`}
        </button>
      )}
    </div>
  );
}

function DeleteDialog({ repo, onClose, onDeleted }: { repo: Repo; onClose: () => void; onDeleted: () => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  async function remove() {
    setBusy(true);
    setError("");
    try {
      await api.deleteRepo(repo.id);
      onDeleted();
    } catch (err) {
      const e = toApiError(err);
      if (e.status === 404) onDeleted();
      setError(e.message);
      setBusy(false);
    }
  }
  return (
    <Dialog title={`Delete ${repo.name}?`} onClose={onClose}>
      <p>
        This removes its graph of {plural(repo.files, "file")} from the database. The repository itself at{" "}
        <span className="mono">{repo.url}</span> is not touched.
      </p>
      {error && (
        <p className="notice notice-error" role="alert">
          <Icon name="alert" /> {error}
        </p>
      )}
      <footer>
        <button className="button" onClick={onClose} autoFocus>
          Cancel
        </button>
        <button className="button button-danger" onClick={remove} disabled={busy}>
          {busy ? "Deleting…" : "Delete graph"}
        </button>
      </footer>
    </Dialog>
  );
}
