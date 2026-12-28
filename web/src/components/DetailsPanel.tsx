import { useState, type ReactNode } from "react";
import type { Confidence, Details, Graph, GraphEdge, GraphNode, Params, Repo, Stats } from "../api";
import { compact, count, ecosystemName, ecosystemOf, languageName, plural } from "../format";
import { languageSlots } from "../graph/grouping";
import { fullName, splitName } from "../graph/names";
import type { Async } from "../hooks";
import type { CallScope, ViewName } from "../viewState";
import { confidences } from "../graph/confidence";
import { AskActions } from "./AskActions";
import { CopyButton } from "./CopyButton";
import { FunctionRow } from "./FunctionDetails";
import { Icon } from "./Icon";
import { DeclaredDependencies } from "./PackageDetails";
import { Name, NodeMark, Path, Swatch } from "./Swatch";

const PAGE = 60;

type NodeProps = {
  node: GraphNode;
  neighbors: Async<Graph>;
  details: Details | undefined;
  onNavigate: (id: string) => void;
  onExpand: (id: string) => void;
  onFolder: (prefix: string) => void;
  onCalls: (scope: CallScope) => void;
  onAsk: (question: string, params: Params) => void;
  onClose: () => void;
};

export function FileDetails({ node, neighbors, details, onNavigate, onExpand, onFolder, onCalls, onAsk, onClose }: NodeProps) {
  const [dir, name] = splitName(node);
  // While another node loads, neighbors still belongs to the previous one.
  const data = neighbors.data?.nodes[0]?.id === node.id ? neighbors.data : undefined;
  const edges = data?.edges ?? [];
  const byId = new Map(data?.nodes.map((n) => [n.id, n]));
  return (
    <aside className="details" aria-label="File details">
      <header className="details-head">
        <h2>{name}</h2>
        <button className="icon-button" onClick={onClose} aria-label="Clear selection" title="Clear selection (Esc)">
          <Icon name="close" />
        </button>
        <p className="mono details-path">{node.path}</p>
        <p className="details-lang">
          <Swatch slot={languageSlots[node.language] ?? null} /> {languageName(node.language)}
        </p>
        {node.package && (
          <p>
            <span className="muted">in package </span>
            <button
              className="link mono details-package"
              title="Show it in the packages view"
              onClick={() => onNavigate(`package:${ecosystemOf(node.language)}:${node.package}`)}
            >
              {node.package === "." ? "(root)" : node.package}
            </button>
          </p>
        )}
      </header>
      <dl className="stats">
        <div>
          <dt>imported by</dt>
          <dd>{count(node.inDegree)}</dd>
        </div>
        <div>
          <dt>imports</dt>
          <dd>{count(node.outDegree)}</dd>
        </div>
        <div>
          <dt>lines</dt>
          <dd>{count(node.loc)}</dd>
        </div>
      </dl>
      <div className="actions">
        <button className="button" onClick={() => onNavigate(node.id)}>
          <Icon name="target" size={14} /> Centre
        </button>
        <button className="button" onClick={() => onExpand(node.id)} disabled={node.inDegree + node.outDegree === 0}>
          <Icon name="expand" size={14} /> Expand
        </button>
        <CopyButton text={node.path} label="Copy path" />
      </div>
      <AskActions node={node} onAsk={onAsk} />
      {details?.functions && details.functions.length > 0 && (
        <button className="link details-folder" onClick={() => onCalls({ file: node.path })}>
          Open call graph of this file
        </button>
      )}
      {details?.functions && (
        <Rows title="Functions" empty="Defines no function." items={details.functions} page={8}>
          {(f) => <FunctionRow key={f.id} node={f} onNavigate={onNavigate} />}
        </Rows>
      )}
      {neighbors.error && <p className="notice notice-error">{neighbors.error.message}</p>}
      {data && (
        <>
          <EdgeList
            key={`in ${node.id}`}
            title="Imported by"
            empty="No file imports this one."
            edges={edges.filter((e) => e.target === node.id)}
            total={node.inDegree}
            other={(e) => byId.get(e.source)}
            onNavigate={onNavigate}
          />
          <EdgeList
            key={`out ${node.id}`}
            title="Imports"
            empty="Imports no file of this repository."
            edges={edges.filter((e) => e.source === node.id)}
            total={node.outDegree}
            other={(e) => byId.get(e.target)}
            onNavigate={onNavigate}
          />
        </>
      )}
      {details?.types && details.types.length > 0 && (
        <Rows title="Types" items={details.types} page={10}>
          {(t) => (
            <li key={t.id} className="row type-row">
              <Name node={t} />
              <span className="num row-end muted">
                {t.typeKind}, line {t.startLine}
              </span>
            </li>
          )}
        </Rows>
      )}
      {details?.packages && (
        <Rows title="External packages used" items={details.packages}>
          {(p) => (
            <li key={p.id}>
              <button onClick={() => onNavigate(p.id)} title={`Show ${p.label} in the packages view`}>
                <span className="row">
                  <NodeMark node={p} />
                  <Name node={p} />
                  <span className="row-end muted">{p.builtin ? "standard" : p.version}</span>
                </span>
              </button>
            </li>
          )}
        </Rows>
      )}
      {dir && (
        <button className="link details-folder" onClick={() => onFolder(dir)}>
          Show only <span className="mono">{dir}</span>
        </button>
      )}
    </aside>
  );
}

type RowsProps<T> = {
  title: string;
  empty?: string;
  items: T[];
  total?: number; // if items are only the first ones
  page?: number;
  header?: ReactNode;
  children: (item: T) => ReactNode;
};

/** A titled list that shows long lists in parts. */
export function Rows<T>({ title, empty, items, total = items.length, page = PAGE, header, children }: RowsProps<T>) {
  const [limit, setLimit] = useState(page);
  return (
    <section className="edges">
      <h3>
        {title} <span className="num muted">{count(total)}</span>
      </h3>
      {header}
      {items.length === 0 && empty && <p className="hint">{empty}</p>}
      <ul>{items.slice(0, limit).map(children)}</ul>
      {items.length > limit && (
        <button className="link" onClick={() => setLimit(limit + 200)}>
          Show {count(Math.min(200, items.length - limit))} more of {count(items.length)}
        </button>
      )}
      {items.length < total && items.length > 0 && items.length <= limit && (
        <p className="hint">
          The first {count(items.length)} of {count(total)}.
        </p>
      )}
    </section>
  );
}

type EdgeListProps = {
  title: string;
  empty: string;
  edges: GraphEdge[];
  total: number;
  other: (e: GraphEdge) => GraphNode | undefined;
  onNavigate: (id: string) => void;
};

function EdgeList({ title, empty, edges, total, other, onNavigate }: EdgeListProps) {
  const rows = edges.flatMap((e) => {
    const node = other(e);
    return node ? [{ e, node }] : [];
  });
  rows.sort((a, b) => degree(b.node) - degree(a.node));
  return (
    <Rows title={title} empty={empty} items={rows} total={total}>
      {({ e, node }) => (
        <li key={e.id}>
          <button onClick={() => onNavigate(node.id)}>
            <Path path={node.path} />
            <span className="specifier">
              <code title={e.raw}>{e.raw}</code>
              {e.typeOnly && <em>type</em>}
              {e.importKind !== "static" && <em>{e.importKind}</em>}
              {e.ambiguous && <em title="Several files match; this is the nearest">ambiguous</em>}
              <span className="num">line {e.line}</span>
            </span>
          </button>
        </li>
      )}
    </Rows>
  );
}

const degree = (n: GraphNode) => n.inDegree + n.outDegree;

type RepoProps = { kind: ViewName; repo: Repo; stats: Stats; nodes: GraphNode[]; onNavigate: (id: string) => void; onReanalyse: (() => void) | undefined };

/** Shown while nothing is selected. */
export function RepoDetails({ kind, repo, stats, nodes, onNavigate, onReanalyse }: RepoProps) {
  const packages = kind === "packages";
  const top = (value: (n: GraphNode) => number) =>
    nodes
      .filter((n) => value(n) > 0)
      .sort((a, b) => value(b) - value(a) || fullName(a).localeCompare(fullName(b)))
      .slice(0, 8);
  return (
    <aside className="details" aria-label="Repository">
      <header className="details-head">
        <h2>{repo.name}</h2>
        <p className="mono details-path">
          {repo.url.startsWith("https://") ? (
            <a className="link" href={repo.url} target="_blank" rel="noreferrer">
              {repo.url.slice("https://".length)}
            </a>
          ) : (
            repo.url
          )}
        </p>
        <p className="muted">
          {repo.commit && <span className="mono">{repo.commit.slice(0, 7)}</span>}
          {repo.ingestedAt && ` analysed ${new Date(repo.ingestedAt).toLocaleString("en-GB", { dateStyle: "medium", timeStyle: "short" })}`}
        </p>
        <p>
          <button className="link" disabled={!onReanalyse} title="Read the code again and replace the graph" onClick={onReanalyse}>
            Re-analyse
          </button>
        </p>
      </header>
      {kind === "calls" ? (
        <CallStats stats={stats} top={top} onNavigate={onNavigate} />
      ) : packages ? (
        <>
          <dl className="stats">
            <div>
              <dt>internal</dt>
              <dd>{count(stats.packages.internal)}</dd>
            </div>
            <div>
              <dt>external</dt>
              <dd>{count(stats.packages.external)}</dd>
            </div>
            <div>
              <dt>standard</dt>
              <dd>{count(stats.packages.builtin)}</dd>
            </div>
            <div>
              <dt title="Pairs of packages of which one depends on the other">links</dt>
              <dd>{count(stats.packages.dependencies)}</dd>
            </div>
          </dl>
          <Bars
            title="Internal packages by language"
            rows={stats.packages.languages.map((l) => [l.name, ecosystemName(l.name), l.internal, count(l.internal)])}
          />
          <Ranking title="Most used" nodes={top((n) => (n.external ? 0 : n.inDegree))} value={(n) => n.inDegree} onNavigate={onNavigate} />
          <Ranking
            title="Most used external"
            nodes={top((n) => (n.external && !n.builtin ? n.inDegree : 0))}
            value={(n) => n.inDegree}
            onNavigate={onNavigate}
          />
          <Ranking title="Most dependencies" nodes={top((n) => n.outDegree)} value={(n) => n.outDegree} onNavigate={onNavigate} />
          <DeclaredDependencies key={repo.id} stats={stats} onNavigate={onNavigate} />
        </>
      ) : (
        <>
          <dl className="stats">
            <div>
              <dt>files</dt>
              <dd>{count(stats.files)}</dd>
            </div>
            <div>
              <dt title="Pairs of files of which one imports the other">links</dt>
              <dd>{count(stats.importEdges)}</dd>
            </div>
            <div>
              <dt>lines</dt>
              <dd title={count(stats.loc)}>{compact(stats.loc)}</dd>
            </div>
          </dl>
          {stats.languages.length > 0 && (
            <Bars
              title="Lines by language"
              rows={[...stats.languages].sort((a, b) => b.loc - a.loc).map((l) => [l.name, languageName(l.name), l.loc, plural(l.loc, "line")])}
            />
          )}
          <Ranking title="Most imported" nodes={top((n) => n.inDegree)} value={(n) => n.inDegree} onNavigate={onNavigate} />
          <Ranking title="Most imports" nodes={top((n) => n.outDegree)} value={(n) => n.outDegree} onNavigate={onNavigate} />
        </>
      )}
    </aside>
  );
}

type CallStatsProps = Pick<RepoProps, "stats" | "onNavigate"> & { top: (value: (n: GraphNode) => number) => GraphNode[] };

function CallStats({ stats, top, onNavigate }: CallStatsProps) {
  const { callEdges, callSites } = stats;
  const edges = callEdges.exact + callEdges.import + callEdges.name;
  const levels = Object.keys(confidences) as Confidence[];
  return (
    <>
      <dl className="stats">
        <div>
          <dt>functions</dt>
          <dd title={count(stats.functions)}>{compact(stats.functions)}</dd>
        </div>
        <div>
          <dt>types</dt>
          <dd>{count(stats.types)}</dd>
        </div>
        <div>
          <dt title="Pairs of a caller and a callee">links</dt>
          <dd title={count(edges)}>{compact(edges)}</dd>
        </div>
      </dl>
      <Bars
        title="Calls in the code"
        rows={[
          ...levels.map((c): Bar => [c, `Target ${confidences[c].label}`, callSites[c], count(callSites[c]), confidences[c].title]),
          ["external", "External", callSites.external, count(callSites.external), "Calls of libraries, which are not in the graph."],
          ["unresolved", "Unresolved", callSites.unresolved, count(callSites.unresolved), "Their target is not known well enough to be shown."],
        ]}
      />
      <Ranking title="Most callers" nodes={top((n) => n.inDegree)} value={(n) => n.inDegree} onNavigate={onNavigate} />
      <Ranking title="Most callees" nodes={top((n) => n.outDegree)} value={(n) => n.outDegree} onNavigate={onNavigate} />
    </>
  );
}

function Ranking(props: { title: string; nodes: GraphNode[]; value: (n: GraphNode) => number; onNavigate: (id: string) => void }) {
  if (props.nodes.length === 0) return null;
  return (
    <section className="edges">
      <h3>{props.title}</h3>
      <ul className="ranking">
        {props.nodes.map((n) => (
          <li key={n.id}>
            <button onClick={() => props.onNavigate(n.id)}>
              <span className="row">
                {n.kind !== "file" && <NodeMark node={n} />}
                <Name node={n} />
                <span className="num row-end">{count(props.value(n))}</span>
              </span>
            </button>
          </li>
        ))}
      </ul>
    </section>
  );
}

type Bar = [key: string, name: string, value: number, text: string, explanation?: string];

function Bars({ title, rows }: { title: string; rows: Bar[] }) {
  const max = Math.max(1, ...rows.map(([, , value]) => value));
  return (
    <section className="edges">
      <h3>{title}</h3>
      <ul className="bars">
        {rows.map(([key, name, value, text, explanation]) => (
          <li key={key} title={explanation}>
            <span>{name}</span>
            <span className="num muted">{text}</span>
            <span className="bar">
              <span
                style={{
                  width: `${(100 * value) / max}%`,
                  background: key in languageSlots ? `var(--series-${languageSlots[key] + 1})` : "var(--series-other)",
                }}
              />
            </span>
          </li>
        ))}
      </ul>
    </section>
  );
}
