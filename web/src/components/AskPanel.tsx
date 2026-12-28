import { useEffect, useRef, useState } from "react";
import { api, type AskPhase, type Cell, type Chart, type Graph, type GraphName, type GraphNode, type Highlight, type ModelAnswer, type Params, type Provider } from "../api";
import { compact, count, plural } from "../format";
import { toApiError, useAsync } from "../hooks";
import { BarChart } from "./BarChart";
import { CopyButton } from "./CopyButton";
import { Icon } from "./Icon";
import { ResultActions } from "./ResultActions";
import { plain, ResultTable } from "./ResultTable";
import { Name, NodeMark } from "./Swatch";

const PROVIDER = "langspider.ask.provider";
const SUMMARISE = "langspider.ask.summarise";
const CONVERSATION = "langspider.ask."; // and the id of the repo, for this tab of the browser
const MAX_ENTRIES = 20;
const MAX_HISTORY = 6; // turns that the server uses
const MAX_QUESTION = 2000;
const MAX_BARS = 10;

type Entry = { id: string; question: string; answer?: ModelAnswer; error?: { message: string; hint?: string; cypher?: string } };

type Props = {
  repo: string;
  view: GraphName;
  selected: GraphNode | undefined;
  /** From the URL. It is only filled in: opening a link must not start a model. */
  question: string;
  /** The id of the answer that is on the canvas. */
  shown: string;
  onAsk: (question: string) => void;
  onShow: (by: string, title: string, graph: Graph | undefined, builtin?: { id: string; highlight?: Highlight }) => void;
  onNode: (id: string) => void;
  onCypher: (query: string) => void;
  /** Opens a built-in question. */
  onQuestion: (id: string, params: Params) => void;
};

const examples: Record<GraphName, string[]> = {
  files: ["Which files are imported the most?", "How deep are the imports?", "How many lines does each language have?", "Which files does nobody import?"],
  packages: ["Which external packages are used by the most files?", "Which packages depend on each other in a circle?", "What is declared but never imported?", "Which package has the highest fan-out?"],
  calls: ["Which functions have the most callers?", "What are the 10 longest functions?", "What is the longest call chain?", "Which types have the most methods?"],
};

const examplesFor: Record<GraphNode["kind"], string[]> = {
  file: ["What breaks if I change this file?", "What does this file need, level by level?"],
  package: ["Which files use this package?", "What does this package depend on?"],
  function: ["Who calls this, directly or indirectly?", "What does this reach within 3 calls?"],
  type: ["What inherits from this?", "Who calls the methods of this type?"],
};

const phases: Record<AskPhase, string> = {
  thinking: "Finding a way to answer",
  querying: "Searching the graph",
  correcting: "Trying another way",
  summarising: "Summarising the result",
};

function readConversation(repo: string): Entry[] {
  try {
    const saved: unknown = JSON.parse(sessionStorage.getItem(CONVERSATION + repo) ?? "[]");
    return Array.isArray(saved) ? saved : [];
  } catch {
    return [];
  }
}

/** Results can be large, and the space is small: the oldest go first. */
function saveConversation(repo: string, entries: Entry[]) {
  for (let from = 0; from <= entries.length; from++) {
    try {
      sessionStorage.setItem(CONVERSATION + repo, JSON.stringify(entries.slice(from)));
      return;
    } catch {
      // Full. Try with less.
    }
  }
}

/** What the model gets to know about an earlier answer. */
function turnOf({ question, answer }: Entry) {
  if (!answer) return [];
  const rows = answer.stats ? `${plural(answer.stats.rows, "row")} with ${answer.columns?.join(", ")}. ` : "";
  return [{ question, cypher: answer.cypher ?? "", builtin: answer.builtin, result: rows + (answer.summary ?? answer.clarify ?? answer.cannot ?? "") }];
}

export function AskPanel({ repo, view, selected, question, shown, onAsk, onShow, onNode, onCypher, onQuestion }: Props) {
  const [entries, setEntries] = useState(() => readConversation(repo));
  const [draft, setDraft] = useState(() => (entries.at(-1)?.question === question ? "" : question));
  const [running, setRunning] = useState<{ question: string; phase: AskPhase; since: number }>();
  const abort = useRef<AbortController>(null);
  const input = useRef<HTMLTextAreaElement>(null);
  const list = useRef<HTMLOListElement>(null);

  const [checked, setChecked] = useState(0);
  const providers = useAsync(api.providers, [checked]);
  const [chosen, setChosen] = useState(() => localStorage.getItem(PROVIDER) ?? "");
  const [summarise, setSummarise] = useState(() => localStorage.getItem(SUMMARISE) !== "0");
  const provider = providers.data?.find((p) => p.id === chosen && p.available) ?? providers.data?.find((p) => p.default);

  useEffect(() => saveConversation(repo, entries), [repo, entries]);
  useEffect(() => () => abort.current?.abort(), []);
  // A new answer is read from its top.
  useEffect(() => {
    list.current?.lastElementChild?.scrollIntoView({ block: "start" });
  }, [entries.length, running?.question]);

  async function ask(text: string, instead?: Entry) {
    const question = text.trim();
    if (!question || running || !provider?.available) return;
    const before = entries.filter((e) => e !== instead);
    const add = (entry: Omit<Entry, "id" | "question">) => {
      const id = `answer ${Date.now()}`;
      setEntries([...before, { id, question, ...entry }].slice(-MAX_ENTRIES));
      return id;
    };
    const stop = new AbortController();
    abort.current = stop;
    setEntries(before);
    setRunning({ question, phase: "thinking", since: Date.now() });
    if (!instead) setDraft("");
    onAsk(question);
    try {
      const answer = await api.askModel(
        {
          repo,
          question,
          provider: provider.id,
          history: before.flatMap(turnOf).slice(-MAX_HISTORY),
          context: { view, selected: selected?.id ?? "" },
          summarise,
        },
        (phase) => setRunning((r) => r && { ...r, phase }),
        stop.signal,
      );
      const id = add({ answer });
      if (answer.kind === "graph" && answer.graph?.nodes.length) onShow(id, answer.title ?? question, answer.graph, answer.builtin && { ...answer.builtin, highlight: answer.highlight });
    } catch (err) {
      if (stop.signal.aborted) {
        setEntries(entries);
        if (!instead) setDraft((d) => d || question);
        return;
      }
      const { message, body } = toApiError(err);
      const text = (v: unknown) => (typeof v === "string" ? v : undefined);
      add({ error: { message, hint: text(body.hint), cypher: text(body.cypher) } });
      if (body.code === "unavailable") setChecked((n) => n + 1);
    }
    setRunning(undefined);
  }

  function stop() {
    abort.current?.abort();
    setRunning(undefined);
  }

  function edit(question: string) {
    setDraft(question);
    input.current?.focus();
  }

  const suggestions = [...(selected ? examplesFor[selected.kind] : []), ...examples[view]].slice(0, 4);
  const chips = (
    <ul className="ask-examples" aria-label="Examples">
      {suggestions.map((s) => (
        <li key={s}>
          <button type="button" onClick={() => edit(s)}>
            {s}
          </button>
        </li>
      ))}
    </ul>
  );
  const empty = entries.length === 0 && !running;
  return (
    <div className="ask">
      <form
        className="ask-form"
        onSubmit={(e) => {
          e.preventDefault();
          void ask(draft);
        }}
      >
        <textarea
          ref={input}
          aria-label="Question about this repository"
          placeholder={entries.length ? "Ask a follow-up or something new" : "Ask about this repository in your own words"}
          rows={2}
          maxLength={MAX_QUESTION}
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          onKeyDown={(e) => {
            if (e.key !== "Enter" || e.shiftKey || e.nativeEvent.isComposing) return;
            e.preventDefault();
            void ask(draft);
          }}
        />
        {selected && (
          <p className="ask-context">
            <span>“This” is</span> <NodeMark node={selected} /> <Name node={selected} />
          </p>
        )}
        <div className="ask-buttons">
          {running ? (
            // With keys, as a click on Stop would otherwise submit the button that takes its place.
            <button key="stop" type="button" className="button" onClick={stop}>
              Stop
            </button>
          ) : (
            <button key="ask" className="button button-primary" disabled={!draft.trim() || !provider?.available} title="Enter">
              Ask
            </button>
          )}
          <button type="button" className="button" disabled={!entries.length || !!running} onClick={() => setEntries([])}>
            New conversation
          </button>
        </div>
        <div className="ask-provider">
          <label htmlFor="ask-provider">Answered by</label>
          <select
            id="ask-provider"
            value={provider?.id ?? ""}
            onChange={(e) => {
              setChosen(e.target.value);
              localStorage.setItem(PROVIDER, e.target.value);
            }}
          >
            {providers.data?.map((p) => (
              <option key={p.id} value={p.id} disabled={!p.available}>
                {p.label}
                {p.available ? p.model && ` (${p.model})` : " (not available)"}
              </option>
            ))}
          </select>
          {providers.error && <p className="hint">{providers.error.message}</p>}
          {provider && !provider.available && <Unavailable provider={provider} />}
          {provider && <PrivacyNote provider={provider} summarise={summarise} />}
          <label className="ask-check">
            <input
              type="checkbox"
              checked={summarise}
              onChange={(e) => {
                setSummarise(e.target.checked);
                localStorage.setItem(SUMMARISE, e.target.checked ? "1" : "0");
              }}
            />
            Summarise results in words
          </label>
          {providers.data?.map((p) => !p.available && p !== provider && <Unavailable key={p.id} provider={p} />)}
        </div>
        {!empty && chips}
      </form>
      {empty ? (
        <div className="ask-start">
          <p>The model picks a built-in question or writes a Cypher query, which runs read-only on the graph of this repository. You see the result and how it was found.</p>
          {chips}
        </div>
      ) : (
        <ol className="conversation" ref={list} aria-label="Conversation">
          {entries.map((e) => (
            <li key={e.id}>
              <h3>{e.question}</h3>
              {e.answer?.rows ? (
                <Result entry={e} answer={e.answer} repo={repo} selected={selected?.id ?? ""} shown={shown === e.id} onShow={onShow} onNode={onNode} onCypher={onCypher} onQuestion={onQuestion} />
              ) : e.answer ? (
                <>
                  <p className="ask-text">{e.answer.clarify ?? e.answer.cannot}</p>
                  {e.answer.candidates && (
                    <ul className="ask-examples" aria-label="Candidates">
                      {e.answer.candidates.map((c) => (
                        <li key={c.id}>
                          <button type="button" className="mono" disabled={!!running || !provider?.available} title={`Ask: ${c.question}`} onClick={() => void ask(c.question)}>
                            {c.label}
                          </button>
                        </li>
                      ))}
                    </ul>
                  )}
                </>
              ) : (
                <>
                  <p className="notice notice-error" role="alert">
                    <Icon name="alert" />
                    <span>
                      {e.error?.message}
                      {e.error?.hint && <br />}
                      {e.error?.hint}
                    </span>
                  </p>
                  {e.error?.cypher && <Query cypher={e.error.cypher} onCypher={onCypher} />}
                </>
              )}
              <footer>
                {e.answer && <Origin answer={e.answer} providers={providers.data} />}
                <button className="link" disabled={!!running} onClick={() => edit(e.question)}>
                  Edit question
                </button>
                <button className="link" disabled={!!running} onClick={() => void ask(e.question, e)}>
                  Retry
                </button>
              </footer>
            </li>
          ))}
          {running && (
            <li>
              <h3>{running.question}</h3>
              <Progress phase={running.phase} since={running.since} />
            </li>
          )}
        </ol>
      )}
    </div>
  );
}

function Unavailable({ provider }: { provider: Provider }) {
  return (
    <p className="hint">
      {provider.label}: {provider.reason} {provider.hint}
    </p>
  );
}

function PrivacyNote({ provider, summarise }: { provider: Provider; summarise: boolean }) {
  const cli = provider.id === "claude-cli";
  return (
    <p className="hint">
      Sends the conversation, the graph schema, facts about this repository{summarise && " and result rows, such as file and function names,"} to Anthropic{" "}
      {cli ? "through your Claude CLI session, which adds your e-mail address and system details" : "with the server’s API key"}. No source code.
    </p>
  );
}

function Progress({ phase, since }: { phase: AskPhase; since: number }) {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, []);
  return (
    <p className="ask-progress">
      <span className="spinner" />
      <span role="status">{phases[phase]}</span>
      <span className="muted num">{Math.max(0, Math.round((now - since) / 1000))} s</span>
    </p>
  );
}

type ResultProps = Pick<Props, "repo" | "onShow" | "onNode" | "onCypher" | "onQuestion"> & { entry: Entry; answer: ModelAnswer; selected: string; shown: boolean };

function Result({ entry, answer, repo, selected, shown, onShow, onNode, onCypher, onQuestion }: ResultProps) {
  const { columns = [], rows = [], graph, stats, title = "", summary, explanation, corrected, builtin } = answer;
  const own = !builtin && answer.kind === "table" ? chartOf(title, columns, rows) : undefined;
  const charts = answer.charts ?? (own ? [own] : []);
  const attempts = corrected && (
    <span className="badge" title={`What was wrong with the first try: ${corrected}`}>
      {plural(answer.attempts, "attempt")}
    </span>
  );
  const single = rows.length === 1 && columns.length === 1 && typeof rows[0][0] === "number" ? rows[0][0] : undefined;
  return (
    <>
      {summary && <p className="ask-text">{summary}</p>}
      {explanation && <p className={summary ? "hint" : "ask-text"}>{explanation}</p>}
      <div className="ask-result">
        <header>
          <p className="summary-line">
            <strong>{title}</strong> {single === undefined && plural(stats?.rows ?? rows.length, "row")}
            {stats?.truncated && <span className="badge"> cut off, there are more</span>}
          </p>
          <ResultActions
            columns={columns}
            rows={rows}
            nodes={graph?.nodes.length ?? 0}
            shown={shown}
            onShow={(show) => onShow(entry.id, title, show ? graph : undefined, builtin && { ...builtin, highlight: answer.highlight })}
          />
        </header>
        {single !== undefined ? (
          <p className="ask-number num">{count(single)}</p>
        ) : (
          rows.length > 0 && (
            <div className="answer-body">
              <div className="answer-table">
                <ResultTable columns={columns} rows={rows} repo={repo} selected={selected} onNode={onNode} />
              </div>
              {charts.length > 0 && (
                <div className="answer-charts">
                  {charts.map((c) => (
                    <BarChart key={c.title} chart={c} />
                  ))}
                </div>
              )}
            </div>
          )
        )}
      </div>
      {builtin && (
        <p className="ask-builtin">
          <span>
            Answered with the built-in question <strong>{builtin.title}</strong>
          </span>
          <button className="button" onClick={() => onQuestion(builtin.id, builtin.params)}>
            Open in Questions
          </button>
          {attempts}
        </p>
      )}
      {answer.cypher && (
        <Query cypher={answer.cypher} label={builtin ? "Equivalent Cypher" : "Cypher"} onCypher={onCypher}>
          {!builtin && attempts}
        </Query>
      )}
    </>
  );
}

function Query({ cypher, label = "Cypher", onCypher, children }: { cypher: string; label?: string; onCypher: (query: string) => void; children?: React.ReactNode }) {
  const [open, setOpen] = useState(false);
  return (
    <div className="ask-query">
      <div className="ask-query-bar">
        <button className="disclosure" aria-expanded={open} onClick={() => setOpen(!open)}>
          <Icon name="right" size={12} /> {label}
        </button>
        {children}
      </div>
      {open && (
        <>
          <pre className="mono">{cypher}</pre>
          <div className="result-actions">
            <CopyButton text={cypher} label="Copy" />
            <button className="button" onClick={() => onCypher(cypher)}>
              Open in console
            </button>
          </div>
        </>
      )}
    </div>
  );
}

function Origin({ answer, providers }: { answer: ModelAnswer; providers: Provider[] | undefined }) {
  const { inputTokens, outputTokens, costUSD } = answer.usage;
  return (
    <span className="muted num" title={`${count(inputTokens)} tokens in, ${count(outputTokens)} out`}>
      {providers?.find((p) => p.id === answer.provider)?.label ?? answer.provider} · {answer.model} · {(answer.ms / 1000).toFixed(1)} s · {compact(inputTokens + outputTokens)} tokens
      {costUSD ? ` · ${costUSD < 0.01 ? "under $0.01" : `$${costUSD.toFixed(2)}`}` : ""}
    </span>
  );
}

/** A chart for rows that are a name or a step with numbers. */
function chartOf(title: string, columns: string[], rows: Cell[][]): Chart | undefined {
  const all = (i: number, type: "number" | "name") => rows.every((r) => (type === "number") === (typeof r[i] === "number") && r[i] !== null);
  const step = columns.findIndex((c, i) => /^(depth|distance|level|steps?)$/i.test(c) && all(i, "number"));
  const label = step >= 0 ? step : columns.findIndex((_, i) => all(i, "name"));
  // Where something is, is not how much there is of it.
  const place = (c: string) => /(^|_)(start|end)?_?line(_?no|_?number)?$/i.test(c);
  const value = columns.findIndex((c, i) => i !== label && !place(c) && all(i, "number") && rows.every((r) => (r[i] as number) >= 0));
  if (label < 0 || value < 0 || rows.length < 2) return undefined;
  const bars = rows.slice(0, step >= 0 ? undefined : MAX_BARS).map((r) => ({ label: plain(r[label]), value: r[value] as number }));
  if (new Set(bars.map((b) => b.label)).size < bars.length) return undefined; // several rows per name
  if (bars.every((b) => b.value === bars[0].value)) return undefined; // nothing to compare
  return { title, ordered: step >= 0, axis: columns[label], unit: columns[value], bars };
}
