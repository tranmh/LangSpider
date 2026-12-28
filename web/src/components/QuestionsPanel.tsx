import { useEffect, useState, type FormEvent } from "react";
import type { Answer, GraphNode, Param, Params, ParamValue, Question } from "../api";
import { count } from "../format";
import { fullName, nameInId } from "../graph/names";
import type { Async } from "../hooks";
import { graphOf, graphOfParams, isComplete, paramsOf } from "../questions";
import { BarChart } from "./BarChart";
import { Icon } from "./Icon";
import { ResultActions } from "./ResultActions";
import { ResultTable } from "./ResultTable";
import { SearchBox } from "./SearchBox";

const NOUNS = { files: "file", packages: "package", calls: "function" } as const;

type Props = {
  questions: Async<Question[]>;
  question: Question | undefined;
  params: Params; // the answer is for these
  answer: Async<Answer>;
  repo: string;
  selected: GraphNode | undefined;
  shown: boolean;
  onPick: (q: Question) => void;
  onRun: (params: Params) => void;
  onShow: (show: boolean) => void;
  onNode: (id: string) => void;
  onCypher: (query: string) => void;
};

export function QuestionsPanel(props: Props) {
  const { questions, question, params, answer } = props;
  if (questions.error) return <p className="panel-note">{questions.error.message}</p>;
  if (!questions.data) return <p className="panel-note">Loading the questions</p>;
  const groups = [...new Set(questions.data.map((q) => q.group))];
  return (
    <div className="questions">
      <nav className="catalogue" aria-label="Questions">
        {groups.map((g) => (
          <section key={g}>
            <h3>{g}</h3>
            <ul>
              {questions.data!
                .filter((q) => q.group === g)
                .map((q) => (
                  <li key={q.id}>
                    <button aria-current={q.id === question?.id} title={q.description} onClick={() => props.onPick(q)}>
                      {q.title}
                    </button>
                  </li>
                ))}
            </ul>
          </section>
        ))}
      </nav>
      {question ? (
        <>
          <QuestionForm key={`${question.id} ${JSON.stringify(params)}`} {...props} question={question} />
          <AnswerView {...props} question={question} complete={isComplete(question, params)} />
        </>
      ) : (
        <p className="panel-note">
          Choose a question about the depth, breadth, structure or hygiene of this repository.
          {answer.error && ` ${answer.error.message}`}
        </p>
      )}
    </div>
  );
}

function QuestionForm({ question, params, answer, repo, selected, onRun }: Props & { question: Question }) {
  const [draft, setDraft] = useState(params);
  const on = graphOfParams(question, draft);
  const complete = isComplete(question, draft);
  const same = JSON.stringify(sorted(draft)) === JSON.stringify(sorted(params));

  function set(p: Param, value: ParamValue) {
    const next = { ...draft, [p.name]: value };
    // The nodes of one graph are not in another.
    if (p.name === "on") for (const q of question.params) if (q.type === "node") delete next[q.name];
    setDraft(next);
    // With the last blank filled in there is nothing left to do but ask.
    if (p.type === "node" && !complete && isComplete(question, next)) onRun(next);
  }

  function submit(e: FormEvent) {
    e.preventDefault();
    if (complete) onRun(draft);
  }

  return (
    <form className="question-form" onSubmit={submit}>
      <h2>{question.title}</h2>
      <p className="hint">{question.description}</p>
      {paramsOf(question, draft).map((p) => (
        <ParamField
          key={`${p.name} ${on}`}
          param={p}
          noun={NOUNS[on]}
          value={draft[p.name] ?? p.default ?? ""}
          repo={repo}
          selected={selected && graphOf(selected.id) === on ? selected : undefined}
          onChange={(v) => set(p, v)}
        />
      ))}
      <button className={same ? "button" : "button button-primary"} disabled={!complete || answer.loading}>
        <Icon name="play" size={14} /> {answer.loading ? "Running" : "Run"}
      </button>
    </form>
  );
}

const sorted = (params: Params) => Object.entries(params).sort(([a], [b]) => (a < b ? -1 : 1));

type FieldProps = {
  param: Param;
  noun: "file" | "package" | "function";
  value: ParamValue;
  repo: string;
  selected: GraphNode | undefined;
  onChange: (value: ParamValue) => void;
};

const NO_NODES: GraphNode[] = [];

function ParamField({ param: p, noun, value, repo, selected, onChange }: FieldProps) {
  const id = `param-${p.name}`;
  if (p.type === "bool") {
    return (
      <label className="check">
        <input type="checkbox" checked={value === true} onChange={(e) => onChange(e.target.checked)} />
        {p.label}
      </label>
    );
  }
  return (
    <div className="param">
      <label htmlFor={id}>{p.label}</label>
      {p.type === "enum" ? (
        <select id={id} value={String(value)} onChange={(e) => onChange(e.target.value)}>
          {p.options!.map((o) => (
            <option key={o.value} value={o.value}>
              {o.label}
            </option>
          ))}
        </select>
      ) : p.type === "int" ? (
        <NumberField id={id} param={p} value={Number(value)} onChange={onChange} />
      ) : (
        <div className="param-node">
          <SearchBox
            key={String(value)}
            noun={noun}
            nodes={NO_NODES}
            remote={repo}
            field={{ id, text: value ? nodeName(String(value)) : "" }}
            onPick={(node) => onChange(node)}
          />
          <button
            type="button"
            className="icon-button"
            disabled={!selected || selected.id === value}
            aria-label={`Use the selected ${noun}`}
            title={selected ? `Use the selected ${noun}, ${fullName(selected)}` : `Select a ${noun} in the graph to use it here`}
            onClick={() => onChange(selected!.id)}
          >
            <Icon name="target" size={14} />
          </button>
        </div>
      )}
    </div>
  );
}

const nodeName = (id: string) =>
  id.startsWith("function:") ? nameInId(id) : id.startsWith("package:") ? id.split(":").slice(2).join(":") : id.slice("file:".length);

function NumberField({ id, param: p, value, onChange }: { id: string; param: Param; value: number; onChange: (value: number) => void }) {
  const [text, setText] = useState(String(value));
  useEffect(() => setText(String(value)), [value]);
  return (
    <span className="param-number">
      <input
        id={id}
        type="number"
        min={p.min}
        max={p.max}
        value={text}
        onChange={(e) => {
          setText(e.target.value);
          if (e.target.value !== "" && e.target.validity.valid) onChange(e.target.valueAsNumber);
        }}
        onBlur={() => setText(String(value))}
      />
      <span className="muted">{p.zero && (value === 0 ? p.zero : `0 = ${p.zero}`)}</span>
    </span>
  );
}

function AnswerView({ question, complete, answer, repo, selected, shown, onShow, onNode, onCypher }: Props & { question: Question; complete: boolean }) {
  if (!complete) {
    const blanks = question.params.filter((p) => p.type === "node").map((p) => p.label);
    return <p className="panel-note">Choose {blanks.length > 1 ? `“${blanks.join("” and “")}”` : `“${blanks[0]}”`} to get an answer. Or click a node in the graph, then the target next to the field.</p>;
  }
  if (answer.error) {
    return (
      <div className="answer">
        <p className="notice notice-error" role="alert">
          <Icon name="alert" /> {answer.error.message}
        </p>
      </div>
    );
  }
  const a = answer.data;
  if (!a) return <p className="panel-note">{answer.loading && <span className="spinner" />}</p>;
  return (
    <div className={answer.loading ? "answer is-stale" : "answer"} aria-busy={answer.loading}>
      <header>
        <p className="summary-line" role="status">
          {a.summary}
        </p>
        <div className="result-actions">
          <ResultActions columns={a.columns} rows={a.rows} nodes={a.graph?.nodes.length ?? 0} shown={shown} onShow={onShow} />
          <button className="button" title="See and change the query behind it" onClick={() => onCypher(a.cypher)}>
            Open in console
          </button>
        </div>
      </header>
      {a.charts.length + a.rows.length > 0 && (
        <div className="answer-body">
          {a.rows.length > 0 && (
            <div className="answer-table">
              <ResultTable columns={a.columns} rows={a.rows} repo={repo} selected={selected?.id ?? ""} onNode={onNode} />
              {a.rows.length < a.totalRows && (
                <p className="hint">
                  The first {count(a.rows.length)} of {count(a.totalRows)} rows.
                </p>
              )}
            </div>
          )}
          {a.charts.length > 0 && (
            <div className="answer-charts">
              {a.charts.map((c) => (
                <BarChart key={c.title} chart={c} />
              ))}
            </div>
          )}
        </div>
      )}
    </div>
  );
}
