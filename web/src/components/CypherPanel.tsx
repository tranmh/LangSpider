import { useEffect, useRef, useState, type ReactNode } from "react";
import { api, type ApiError, type CypherResult, type Schema } from "../api";
import { count, plural } from "../format";
import { toApiError } from "../hooks";
import { CypherEditor } from "./CypherEditor";
import { examples } from "./cypherExamples";
import { Icon } from "./Icon";
import { Popover } from "./Popover";
import { ResultActions } from "./ResultActions";
import { ResultTable } from "./ResultTable";

const TEXT = "langspider.cypher";
const HISTORY = "langspider.cypher.history";
const MAX_HISTORY = 50;

type Props = {
  repo: string;
  /** A query to put into the editor; a new object repeats it. */
  opened: { query: string } | undefined;
  selected: string;
  shown: boolean;
  onShow: (result: CypherResult | undefined) => void;
  onNode: (id: string) => void;
};

function readHistory(): string[] {
  try {
    const saved: unknown = JSON.parse(localStorage.getItem(HISTORY) ?? "[]");
    return Array.isArray(saved) ? saved.filter((q) => typeof q === "string") : [];
  } catch {
    return [];
  }
}

export function CypherPanel({ repo, opened, selected, shown, onShow, onNode }: Props) {
  const [text, setText] = useState(() => opened?.query ?? localStorage.getItem(TEXT) ?? examples[0].query);
  const [past, setPast] = useState(readHistory);
  const [state, setState] = useState<{ result?: CypherResult; error?: ApiError; loading?: boolean }>({});
  const running = useRef<AbortController>(null);

  useEffect(() => {
    if (opened) setText(opened.query);
  }, [opened]);
  useEffect(() => localStorage.setItem(TEXT, text), [text]);
  // Results belong to a repo.
  useEffect(() => {
    setState({});
    return () => running.current?.abort();
  }, [repo]);

  async function run() {
    const query = text.trim();
    if (!query) return;
    running.current?.abort();
    const abort = new AbortController();
    running.current = abort;
    setState((s) => ({ ...s, error: undefined, loading: true }));
    const history = [query, ...past.filter((q) => q !== query)].slice(0, MAX_HISTORY);
    setPast(history);
    localStorage.setItem(HISTORY, JSON.stringify(history));
    try {
      // As typed, so that positions in errors are right.
      const result = await api.cypher(repo, text, abort.signal);
      if (abort.signal.aborted) return;
      setState({ result });
      if (shown) onShow(result.graph.nodes.length > 0 ? result : undefined);
    } catch (err) {
      if (!abort.signal.aborted) setState({ error: toApiError(err) });
    }
  }

  function cancel() {
    running.current?.abort();
    setState((s) => ({ ...s, loading: false }));
  }

  const { result, error, loading } = state;
  const { line, column } = error?.body ?? {};
  // Kept as an object of its own, or every render would move the cursor.
  const [position, setPosition] = useState<{ line: number; column: number }>();
  useEffect(() => setPosition(typeof line === "number" && typeof column === "number" ? { line, column } : undefined), [error]);

  return (
    <div className="console">
      <div className="console-input">
        <div className="console-bar">
          {loading ? (
            <button className="button" onClick={cancel}>
              <span className="spinner" /> Stop
            </button>
          ) : (
            <button className="button button-primary" onClick={run} title="Ctrl+Enter or ⌘+Enter">
              <Icon name="play" size={14} /> Run
            </button>
          )}
          <Menu label="Examples">
            {(close) => (
              <ul>
                {examples.map((e) => (
                  <li key={e.title}>
                    <button className="menu-item" title={e.query} onClick={() => (setText(e.query), close())}>
                      {e.title}
                    </button>
                  </li>
                ))}
              </ul>
            )}
          </Menu>
          <Menu label="History" disabled={past.length === 0}>
            {(close) => (
              <>
                <ul>
                  {past.map((q) => (
                    <li key={q}>
                      <button className="menu-item mono history-item" title={q} onClick={() => (setText(q), close())}>
                        {q.replace(/^(\/\/.*\n)+/, "").replace(/\s+/g, " ")}
                      </button>
                    </li>
                  ))}
                </ul>
                <p className="menu-foot">
                  <button className="link" onClick={() => (setPast([]), localStorage.removeItem(HISTORY), close())}>
                    Clear history
                  </button>
                </p>
              </>
            )}
          </Menu>
          <Menu label="Schema" className="schema-menu">
            {() => <SchemaHelp />}
          </Menu>
          <span className="muted console-hint">
            read only · <code>$repo</code> is this repository
          </span>
        </div>
        <CypherEditor value={text} error={position} onChange={setText} onRun={run} />
      </div>
      <div className={loading ? "answer is-stale" : "answer"} aria-busy={loading}>
        {error ? (
          <p className="notice notice-error query-error" role="alert">
            <Icon name="alert" />
            <span>
              {typeof line === "number" && (
                <strong>
                  Line {line}, column {String(column)}:{" "}
                </strong>
              )}
              {error.message}
            </span>
          </p>
        ) : result ? (
          <>
            <header>
              <p className="summary-line" role="status">
                {plural(result.stats.rows, "row")} in {count(result.stats.ms)} ms
                {result.stats.truncated && <span className="badge"> cut off, there are more</span>}
              </p>
              <ResultActions
                columns={result.columns}
                rows={result.rows}
                nodes={result.graph.nodes.length}
                shown={shown}
                onShow={(show) => onShow(show ? result : undefined)}
              />
            </header>
            {result.rows.length > 0 && (
              <div className="answer-body">
                <div className="answer-table">
                  <ResultTable columns={result.columns} rows={result.rows} repo={repo} selected={selected} onNode={onNode} />
                </div>
              </div>
            )}
          </>
        ) : (
          <p className="panel-note">{loading ? "Running" : "Run a query to see its rows here and its nodes in the graph."}</p>
        )}
      </div>
    </div>
  );
}

type MenuProps = { label: string; className?: string; disabled?: boolean; children: (close: () => void) => ReactNode };

function Menu({ label, className = "", disabled, children }: MenuProps) {
  const [open, setOpen] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  const box = open ? button.current?.getBoundingClientRect() : undefined;
  const close = () => setOpen(false);
  return (
    <div>
      <button className="button" ref={button} aria-expanded={open} disabled={disabled} onClick={() => setOpen(!open)}>
        {label} <Icon name="chevron" size={12} />
      </button>
      {box && (
        <Popover
          className={`menu ${className}`}
          style={{ position: "fixed", left: box.left, top: "auto", bottom: window.innerHeight - box.top + 6 }}
          onClose={close}
        >
          {children(close)}
        </Popover>
      )}
    </div>
  );
}

let schema: Promise<Schema> | undefined; // read once per visit

function SchemaHelp() {
  const [state, setState] = useState<{ data?: Schema; error?: string }>({});
  useEffect(() => {
    schema ??= api.schema();
    schema.then(
      (data) => setState({ data }),
      (err) => {
        schema = undefined;
        setState({ error: toApiError(err).message });
      },
    );
  }, []);
  if (state.error) return <p className="panel-note">{state.error}</p>;
  if (!state.data) return <p className="panel-note">Reading the schema</p>;
  const properties = (list: Schema["nodes"][number]["properties"]) => (
    <span className="mono muted">
      {list.map((p, i) => (
        <span key={p.name} title={p.type}>
          {i > 0 && ", "}
          {p.name}
        </span>
      ))}
    </span>
  );
  return (
    <div className="schema">
      <h3>Nodes</h3>
      <dl>
        {state.data.nodes.map((n) => (
          <div key={n.name}>
            <dt className="mono code-label">:{n.name}</dt>
            <dd>{properties(n.properties)}</dd>
          </div>
        ))}
      </dl>
      <h3>Relationships</h3>
      <dl>
        {state.data.relationships.map((r) => (
          <div key={r.name}>
            <dt className="mono code-label">:{r.name}</dt>
            <dd>
              <span className="mono">{r.patterns.map(([from, to]) => `${from} → ${to}`).join(", ")}</span>
              <br />
              {properties(r.properties)}
            </dd>
          </div>
        ))}
      </dl>
    </div>
  );
}
