import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { api, type Graph, type Highlight, type GraphNode, type GraphQuery, type Params, type Repo } from "./api";
import { FileDetails, RepoDetails } from "./components/DetailsPanel";
import { Dialog } from "./components/Dialog";
import { Drawer } from "./components/Drawer";
import { FunctionDetails } from "./components/FunctionDetails";
import { FilterRail } from "./components/FilterRail";
import { Icon, Logo } from "./components/Icon";
import { Legend } from "./components/Legend";
import { PackageDetails } from "./components/PackageDetails";
import { ScopeBar } from "./components/ScopeBar";
import { Names } from "./components/Swatch";
import { TopBar } from "./components/TopBar";
import { TypeDetails } from "./components/TypeDetails";
import { count, plural } from "./format";
import { computeGrouping, resultGrouping } from "./graph/grouping";
import { expandGraph, loadedGraph, resultGraph, type LoadedGraph } from "./graph/model";
import { nameInId, PackageNames } from "./graph/names";
import { isRunning, toApiError, useAsync, useIngest } from "./hooks";
import { isComplete, startParams } from "./questions";
import { useTheme } from "./theme";
import { callFocus, callScope, coloringOf, LIMITS, openRepo, openView, useViewState, type CallScope, type ViewState } from "./viewState";

// The canvas loads next to the data, the drawer starts closed, and the editor is large.
const canvas = import("./components/GraphCanvas");
const GraphCanvas = lazy(() => canvas.then((m) => ({ default: m.GraphCanvas })));
const AddRepoDialog = lazy(() => import("./components/AddRepoDialog").then((m) => ({ default: m.AddRepoDialog })));
const QuestionsPanel = lazy(() => import("./components/QuestionsPanel").then((m) => ({ default: m.QuestionsPanel })));
const CypherPanel = lazy(() => import("./components/CypherPanel").then((m) => ({ default: m.CypherPanel })));
const AskPanel = lazy(() => import("./components/AskPanel").then((m) => ({ default: m.AskPanel })));

const loadingGraph = (
  <Message title="Loading graph">
    <span className="spinner" />
  </Message>
);

const viewTitles = { files: "Files", packages: "Packages", calls: "Calls" };

const LAST_REPO = "langspider.repo";
const EXPAND_LIMIT = 150; // nodes added at once
const NEIGHBOR_LIMIT = 10_000; // the details panel lists all of them

/** On which side of its root the answer of a built-in question lies. */
const sideOf = (question: string) => (question === "dependents" ? "in" : question === "dependencies" || question === "shortest-path" ? "out" : undefined);

export function App() {
  const [theme, toggleTheme] = useTheme();
  const [view, patch, correct] = useViewState();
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
    repo
      ? async (signal) => {
          const found = await api.graph(repo.id, query, signal);
          // The function in the focus comes first, and may have a new id.
          return loadedGraph(repo.id, viewKey, query.view, found, calls && focus ? found.nodes[0]?.id : undefined);
        }
      : null,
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
  const base = shown?.graph; // of the view
  const loading = repos.loading || fetched.loading || stats.loading;

  // Questions. The answer is for the question in the URL.
  const wantsQuestions = view.panel === "questions" || view.question !== "";
  const questions = useAsync(wantsQuestions ? api.questions : null, [wantsQuestions, version]);
  const question = questions.data?.find((q) => q.id === view.question);
  const [asked, setAsked] = useState(0); // to ask the same again
  const questionKey = `${repoKey} ${view.question} ${JSON.stringify(view.params)}`;
  const answering =
    repo && question && (view.panel === "questions" || view.show) && isComplete(question, view.params) ? `${questionKey} ${asked}` : "";
  const answered = useAsync(
    answering && repo && question
      ? async (signal) => ({ key: questionKey, id: question.id, repo: repo.id, data: await api.ask(question.id, repo.id, view.params, signal) })
      : null,
    [answering],
  );
  const current = answered.data?.id === view.question && answered.data.repo === view.repo ? answered.data : undefined;
  const answer = { ...answered, data: current?.data };
  useEffect(() => {
    if (current?.data.moved) correct({ params: { ...view.params, ...current.data.moved } });
  }, [answered.data]);

  // Results on the canvas, in place of the view
  const [queried, setQueried] = useState<LoadedGraph>(); // by the Cypher console or the model
  const [queriedBy, setQueriedBy] = useState({ by: "", title: "" }); // "console" or the id of an answer
  const answerGraph = useMemo(() => {
    if (!current?.data.graph) return undefined;
    return resultGraph(current.repo, `result ${current.key}`, current.data.graph, current.data.highlight, sideOf(current.id));
  }, [answered.data]);
  const plainResult = queried?.repo === view.repo ? queried : view.show ? answerGraph : undefined;
  const [expandedResult, setExpandedResult] = useState<LoadedGraph>();
  const result = shown?.repo.id !== plainResult?.repo ? undefined : expandedResult?.key === plainResult?.key ? expandedResult : plainResult;
  const graph = result ?? base;
  const showingResult = result !== undefined || view.show;

  /** Changes the view, which takes the place of a result. */
  const open = (changes: Partial<ViewState>) => {
    setQueried(undefined);
    patch({ show: false, ...changes });
  };
  const showAnswer = (show: boolean) => {
    setQueried(undefined);
    patch({ show, node: "" });
  };
  const ask = (id: string, params: Params) => {
    setQueried(undefined);
    patch({ panel: "questions", question: id, params: confidence !== "import" && params.on === "calls" ? { ...params, confidence } : params, show: true });
  };
  const queries = useRef(0); // shown so far
  const [opened, setOpened] = useState<{ query: string }>(); // in the console
  const openInConsole = (query: string) => {
    setOpened({ query });
    patch({ panel: "cypher" });
  };
  const showQueried = (by: string, title: string, found: Graph | undefined, builtin?: { id: string; highlight?: Highlight }) => {
    setQueried(found && resultGraph(view.repo, `query ${++queries.current}`, found, builtin?.highlight, builtin && sideOf(builtin.id)));
    setQueriedBy({ by, title });
    patch({ show: false, node: "" });
  };
  const queriedShown = queried !== undefined && queried === plainResult ? queriedBy.by : "";

  const coloring = coloringOf(view);
  const names = useMemo(() => new PackageNames(shown?.graph.nodes.values()), [shown?.graph]);
  const grouping = useMemo(
    () => shown && (result ? resultGrouping(result, shown.stats, names) : computeGrouping(coloring, shown.graph, shown.stats, shown.folder, names)),
    [shown, coloring, result, names],
  );
  const hasTypeOnly = useMemo(() => [...(graph?.edges.values() ?? [])].some((e) => e.typeOnly), [graph]);
  const [legendGroup, setLegendGroup] = useState("");
  const nodes = useMemo(() => [...(base?.nodes.values() ?? [])], [base]);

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
    selected && (selected.kind === "file" || selected.kind === "package") && graph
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

  /**
   * Selects a node and centres it. If it is not in the result on the canvas, that
   * makes way for the view, which changes or gets the node if needed.
   */
  async function navigate(id: string) {
    if (result?.nodes.has(id)) {
      patch({ node: id });
      setFlight({ node: id });
      return;
    }
    if (!base || id.startsWith("type:")) {
      if (base) setNotice("Types are only shown in results");
      return;
    }
    const kind = id.startsWith("package:") ? "packages" : id.startsWith("function:") ? "calls" : "files";
    if (kind !== base.kind) {
      if (kind === "calls") {
        open({ ...openView(view, kind), ...callFocus(id) });
        return;
      }
      linked.current = id;
      open({ ...openView(view, kind), node: id });
      return;
    }
    if (!base.nodes.has(id)) {
      try {
        const around = await api.neighbors(base.repo, id, { limit: NEIGHBOR_LIMIT, confidence });
        id = around.nodes[0].id; // of a function that moved it is a new one
        // Place it next to where the user came from, or to any neighbour.
        const known = around.nodes.filter((n) => base.nodes.has(n.id));
        const origin = known.find((n) => n.id === selected?.id) ?? known[0];
        if (!base.nodes.has(id)) setExpanded(expandGraph(base, origin?.id ?? selected?.id ?? "", around.nodes.slice(0, 1), around.edges));
      } catch (err) {
        patch({ node: "" });
        setNotice(toApiError(err).message);
        return;
      }
    }
    open({ node: id });
    setFlight({ node: id });
  }

  const focusOn = (id: string) => open({ ...(view.view === "calls" ? {} : openView(view, "calls")), ...callFocus(id) });
  const openCalls = (scope: CallScope) => open({ ...openView(view, "calls"), ...callScope(scope) });

  async function expand(id: string) {
    const node = graph?.nodes.get(id);
    if (!graph || !node || node.kind === "type") return;
    const setGraph = graph === result ? setExpandedResult : setExpanded;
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
      setGraph(expandGraph(graph, id, added, around.edges));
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
    if (!base || !view.node || view.repo !== base.repo || view.view !== base.kind || loading) return;
    if (showingResult) {
      linked.current = "";
      return;
    }
    if (linked.current) {
      linked.current = "";
      if (view.node !== base.root) void navigate(view.node); // all around the root is in view already
    } else if (!base.nodes.has(view.node)) patch({ node: "" });
  }, [base, loading, showingResult]);

  // The id of a function has its line. After a change of the code the server finds
  // it by its name, but not if that is gone or there are several.
  useEffect(() => {
    if (!calls || !focus || !base?.root || base.view !== viewKey || base.root === focus) return;
    correct({ focus: base.root, node: view.node === focus ? base.root : view.node });
  }, [base]);
  const missing = calls && focus !== "" && fetched.error?.status === 404;
  useEffect(() => {
    if (!missing) return;
    correct({ focus: "", node: "" });
    setNotice(`${nameInId(focus)} is no longer at that place in the code`);
  }, [missing]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || document.querySelector("dialog[open]") || (e.target as Element).closest?.(".drawer")) return;
      patch({ node: "" });
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, []);

  // Dialogs

  const [adding, setAdding] = useState(false);
  const [deleting, setDeleting] = useState<Repo>();
  const ingest = useIngest((id, again) => {
    // What was open stays open if it is only refreshed.
    if (!again) patch(openRepo(id));
    reload();
  });
  const openAdd = () => setAdding(true);
  const reanalyse = (r: Repo) => {
    void ingest.start(r.url, r);
    setAdding(true);
  };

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
    main = loadingGraph;
  } else {
    const filtered = languages.length > 0 || (packages ? !external : pathPrefix !== "" || (calls && view.file + view.package !== ""));
    const noun = packages ? "package" : calls ? "function" : "file";
    main = (
      <>
        <GraphCanvas
          graph={graph}
          grouping={grouping}
          names={names}
          sizeBy={result && view.sizeBy === "files" ? "degree" : view.sizeBy}
          typeOnly={view.typeOnly || result !== undefined}
          isolated={view.isolated || result !== undefined}
          selected={selected?.id ?? ""}
          legendGroup={legendGroup}
          flight={flight}
          theme={theme}
          stale={result || view.show ? answer.loading && !queried : loading}
          onSelect={(node) => patch({ node })}
          onExpand={(id) => (graph.kind === "calls" ? focusOn(id) : void expand(id))}
        />
        {!result && graph.nodes.size === 0 && !loading && (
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
          {result && (
            <div className="result-bar" role="status">
              <span>
                Showing {queried && !queriedBy.title ? "query result" : <strong>{queried ? queriedBy.title : question?.title}</strong>} · {plural(result.nodes.size, "node")}
                {result.nodes.size < result.total.nodes && ` of ${count(result.total.nodes)}`}
              </span>
              <button className="button" onClick={() => open({ node: "" })}>
                <Icon name="back" size={14} /> Back to {viewTitles[view.view]}
              </button>
            </div>
          )}
          {!result && calls && <ScopeBar view={view} onSelect={navigate} onChange={patch} />}
          {!result && graph.nodes.size < graph.total.nodes && (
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

  useEffect(() => {
    document.title = repo ? `${repo.name} · ${viewTitles[view.view]} · LangSpider` : "LangSpider";
  }, [repo?.name, view.view]);

  return (
    <Names value={names}>
    <div className="app">
      <TopBar
        repos={repos.data ?? []}
        repo={repo}
        job={ingest.job}
        view={view.view}
        nodes={nodes}
        truncated={base !== undefined && base.nodes.size < base.total.nodes}
        theme={theme}
        onRepo={(id) => patch(openRepo(id))}
        onView={(v) => (v !== view.view ? open(openView(view, v)) : result && open({ node: "" }))}
        onAdd={openAdd}
        onReanalyse={reanalyse}
        onDelete={setDeleting}
        onNode={(id) => (calls && !graph?.nodes.has(id) && !base?.nodes.has(id) ? focusOn(id) : void navigate(id))}
        onTheme={toggleTheme}
      />
      <FilterRail
        stats={shown?.stats}
        view={view}
        total={base?.kind === view.view ? base.total.nodes : undefined}
        result={result !== undefined}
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
        <Suspense fallback={loadingGraph}>{main}</Suspense>
        <div className="toast" role="status">
          {notice && <span>{notice}</span>}
        </div>
      </main>
      {selected?.kind === "function" ? (
        <FunctionDetails
          key={selected.id}
          node={selected}
          details={selectedDetails}
          focused={!result && graph?.root === selected.id}
          onNavigate={navigate}
          onFocus={focusOn}
          onExpand={expand}
          onAsk={ask}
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
          onAsk={ask}
          onClose={() => patch({ node: "" })}
        />
      ) : selected?.kind === "type" ? (
        <TypeDetails key={selected.id} node={selected} details={selectedDetails} onNavigate={navigate} onClose={() => patch({ node: "" })} />
      ) : selected ? (
        <FileDetails
          key={selected.id}
          node={selected}
          neighbors={neighbors}
          details={selectedDetails}
          onNavigate={navigate}
          onExpand={expand}
          onFolder={(pathPrefix) => open({ pathPrefix })}
          onCalls={openCalls}
          onAsk={ask}
          onClose={() => patch({ node: "" })}
        />
      ) : shown && !error ? (
        <RepoDetails
          kind={view.view}
          repo={shown.repo}
          stats={shown.stats}
          nodes={nodes}
          onNavigate={navigate}
          onReanalyse={isRunning(ingest.job) ? undefined : () => reanalyse(shown.repo)}
        />
      ) : (
        <aside className="details" />
      )}
      <Drawer
        panel={view.panel}
        onPanel={(panel) => patch({ panel })}
        panels={{
          questions: repo && (
            <Suspense fallback={<p className="panel-note">Loading</p>}>
              <QuestionsPanel
                questions={questions}
                question={question}
                params={view.params}
                answer={answer}
                repo={repo.id}
                selected={selected}
                shown={view.show && !queried}
                onPick={(q) => patch({ question: q.id, params: startParams(q, view, selected?.id || view.focus) })}
                onRun={(params) => {
                  patch({ params });
                  setAsked((n) => n + 1);
                }}
                onShow={showAnswer}
                onNode={(id) => void navigate(id)}
                onCypher={openInConsole}
              />
            </Suspense>
          ),
          cypher: repo && (
            <Suspense fallback={<p className="panel-note">Loading the editor</p>}>
              <CypherPanel
                repo={repo.id}
                opened={opened}
                selected={selected?.id ?? ""}
                shown={queriedShown === "console"}
                onShow={(found) => showQueried("console", "", found?.graph)}
                onNode={(id) => void navigate(id)}
              />
            </Suspense>
          ),
          ask: repo && (
            <Suspense fallback={<p className="panel-note">Loading</p>}>
              <AskPanel
                key={repo.id}
                repo={repo.id}
                view={view.view}
                selected={selected}
                question={view.ask}
                shown={queriedShown}
                onAsk={(ask) => patch({ ask })}
                onShow={showQueried}
                onNode={(id) => void navigate(id)}
                onCypher={openInConsole}
                onQuestion={(question, params) => {
                  setQueried(undefined);
                  patch({ panel: "questions", question, params, show: true });
                }}
              />
            </Suspense>
          ),
        }}
      />
      {adding && (
        <Suspense>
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
        </Suspense>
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
    </Names>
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
