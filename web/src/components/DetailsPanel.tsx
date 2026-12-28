import { useState } from "react";
import type { Graph, GraphEdge, GraphNode, Repo, Stats } from "../api";
import { compact, count, languageName, plural, splitPath } from "../format";
import { languageSlots } from "../graph/grouping";
import type { Async } from "../hooks";
import { Icon } from "./Icon";
import { Path, Swatch } from "./Swatch";

const PAGE = 60;

type NodeProps = {
  node: GraphNode;
  neighbors: Async<Graph>;
  onNavigate: (id: string) => void;
  onExpand: (id: string) => void;
  onFolder: (prefix: string) => void;
  onClose: () => void;
};

export function NodeDetails({ node, neighbors, onNavigate, onExpand, onFolder, onClose }: NodeProps) {
  const [dir, name] = splitPath(node.path);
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
        <CopyButton text={node.path} />
      </div>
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
      {dir && (
        <button className="link details-folder" onClick={() => onFolder(dir)}>
          Show only <span className="mono">{dir}</span>
        </button>
      )}
    </aside>
  );
}

function CopyButton({ text }: { text: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <button
      className="button"
      onClick={() =>
        navigator.clipboard.writeText(text).then(() => {
          setCopied(true);
          setTimeout(() => setCopied(false), 1200);
        })
      }
    >
      <Icon name={copied ? "check" : "copy"} size={14} /> {copied ? "Copied" : "Copy path"}
    </button>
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
  const [limit, setLimit] = useState(PAGE);
  const rows = edges.flatMap((e) => {
    const node = other(e);
    return node ? [{ e, node }] : [];
  });
  rows.sort((a, b) => degree(b.node) - degree(a.node));
  return (
    <section className="edges">
      <h3>
        {title} <span className="num muted">{count(total)}</span>
      </h3>
      {rows.length === 0 && <p className="hint">{empty}</p>}
      <ul>
        {rows.slice(0, limit).map(({ e, node }) => (
          <li key={e.id}>
            <button onClick={() => onNavigate(node.id)}>
              <Path path={node.path} />
              <span className="specifier">
                <code title={e.raw}>{e.raw}</code>
                {e.typeOnly && <em>type</em>}
                {e.importKind !== "static" && <em>{e.importKind}</em>}
                <span className="num">line {e.line}</span>
              </span>
            </button>
          </li>
        ))}
      </ul>
      {rows.length > limit && (
        <button className="link" onClick={() => setLimit(limit + 200)}>
          Show {count(Math.min(200, rows.length - limit))} more of {count(rows.length)}
        </button>
      )}
      {rows.length < total && rows.length > 0 && rows.length <= limit && (
        <p className="hint">The {count(rows.length)} most connected of {count(total)}.</p>
      )}
    </section>
  );
}

const degree = (n: GraphNode) => n.inDegree + n.outDegree;

type RepoProps = { repo: Repo; stats: Stats; nodes: GraphNode[]; onNavigate: (id: string) => void };

/** Shown while nothing is selected. */
export function RepoDetails({ repo, stats, nodes, onNavigate }: RepoProps) {
  const top = (value: (n: GraphNode) => number) =>
    nodes
      .filter((n) => value(n) > 0)
      .sort((a, b) => value(b) - value(a) || a.path.localeCompare(b.path))
      .slice(0, 8);
  return (
    <aside className="details" aria-label="Repository">
      <header className="details-head">
        <h2>{repo.name}</h2>
        <p className="mono details-path">{repo.url}</p>
        <p className="muted">
          {repo.commit && <span className="mono">{repo.commit.slice(0, 7)}</span>}
          {repo.ingestedAt && ` analysed ${new Date(repo.ingestedAt).toLocaleString("en-GB", { dateStyle: "medium", timeStyle: "short" })}`}
        </p>
      </header>
      <dl className="stats">
        <div>
          <dt>files</dt>
          <dd>{count(stats.files)}</dd>
        </div>
        <div>
          <dt>dependencies</dt>
          <dd>{count(stats.importEdges)}</dd>
        </div>
        <div>
          <dt>lines</dt>
          <dd title={count(stats.loc)}>{compact(stats.loc)}</dd>
        </div>
      </dl>
      {stats.languages.length > 0 && (
        <section className="edges">
          <h3>Lines by language</h3>
          <ul className="bars">
            {stats.languages.map((l) => (
              <li key={l.name}>
                <span>{languageName(l.name)}</span>
                <span className="num muted">{plural(l.loc, "line")}</span>
                <span className="bar">
                  <span
                    style={{
                      width: `${(100 * l.loc) / Math.max(1, ...stats.languages.map((o) => o.loc))}%`,
                      background: l.name in languageSlots ? `var(--series-${languageSlots[l.name] + 1})` : "var(--series-other)",
                    }}
                  />
                </span>
              </li>
            ))}
          </ul>
        </section>
      )}
      <Ranking title="Most imported" nodes={top((n) => n.inDegree)} value={(n) => n.inDegree} onNavigate={onNavigate} />
      <Ranking title="Most imports" nodes={top((n) => n.outDegree)} value={(n) => n.outDegree} onNavigate={onNavigate} />
    </aside>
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
              <Path path={n.path} />
              <span className="num">{count(props.value(n))}</span>
            </button>
          </li>
        ))}
      </ul>
    </section>
  );
}
