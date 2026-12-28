import { useEffect, useState } from "react";
import type { Cell, GraphNode, NodeCell, PathCell, RelationshipCell } from "../api";
import { count } from "../format";
import { fullName } from "../graph/names";
import { Icon } from "./Icon";
import { Name, NodeMark } from "./Swatch";

const PAGE = 100;

type Props = {
  columns: string[];
  rows: Cell[][];
  repo: string;
  selected: string;
  onNode: (id: string) => void;
};

/** The rows of an answer, a page at a time. Nodes are buttons that select them. */
export function ResultTable({ columns, rows, repo, selected, onNode }: Props) {
  const [page, setPage] = useState(0);
  useEffect(() => setPage(0), [rows]);
  const pages = Math.ceil(rows.length / PAGE);
  const start = Math.min(page, Math.max(0, pages - 1)) * PAGE;
  const numeric = columns.map((_, i) => rows.some((r) => typeof r[i] === "number") && rows.every((r) => r[i] === null || typeof r[i] === "number"));
  // A row with a single node is that node.
  const only = (row: Cell[]) => {
    const nodes = row.filter(isNode).filter((n) => canSelect(n, repo));
    return nodes.length === 1 ? nodes[0]._node : undefined;
  };
  return (
    <>
      <div className="table-box" tabIndex={0} role="region" aria-label="Result rows">
        <table>
          <thead>
            <tr>
              {columns.map((c, i) => (
                <th key={i} scope="col" className={numeric[i] ? "is-number" : undefined}>
                  {c}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {rows.slice(start, start + PAGE).map((row, r) => {
              const node = only(row);
              return (
                <tr
                  key={start + r}
                  className={node ? (node === selected ? "is-link is-active" : "is-link") : undefined}
                  onClick={node ? () => onNode(node) : undefined}
                >
                  {row.map((cell, i) => (
                    <td key={i} className={numeric[i] ? "is-number num" : undefined}>
                      <CellView value={cell} repo={repo} onNode={onNode} />
                    </td>
                  ))}
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
      {pages > 1 && (
        <div className="pager">
          <button className="icon-button" aria-label="Previous rows" disabled={start === 0} onClick={() => setPage(start / PAGE - 1)}>
            <Icon name="back" size={14} />
          </button>
          <span className="num">
            {count(start + 1)}–{count(Math.min(rows.length, start + PAGE))} of {count(rows.length)}
          </span>
          <button
            className="icon-button pager-next"
            aria-label="Next rows"
            disabled={start + PAGE >= rows.length}
            onClick={() => setPage(start / PAGE + 1)}
          >
            <Icon name="back" size={14} />
          </button>
        </div>
      )}
    </>
  );
}

const isObject = (v: Cell): v is Exclude<Cell, string | number | boolean | null | Cell[]> => typeof v === "object" && v !== null && !Array.isArray(v);
const isNode = (v: Cell): v is NodeCell => isObject(v) && "_node" in v;
const isPath = (v: Cell): v is PathCell => isObject(v) && "_path" in v;
const isRelationship = (v: Cell): v is RelationshipCell => isObject(v) && "_rel" in v;

/** Nodes of other repos can turn up in a query, but there is only one repo on the canvas. */
const canSelect = (n: NodeCell, repo: string) => n._node !== "" && (n.props.repo === undefined || n.props.repo === repo);

const text = (v: Cell | undefined) => (typeof v === "string" ? v : "");

/** As much of a node as its properties tell. */
function nodeOf({ _node: id, props }: NodeCell): GraphNode {
  const kind = (id.split(":")[0] || "file") as GraphNode["kind"];
  const function_ = kind === "function";
  return {
    id,
    kind,
    label: text(props.name) || text(props.path) || id,
    language: text(props.language),
    path: text(kind === "file" ? props.path : props.file),
    qualifiedName: text(props.qualifiedName) || undefined,
    functionKind: function_ ? (text(props.kind) as GraphNode["functionKind"]) : undefined,
    external: kind === "package" && props.kind === "external",
    builtin: props.builtin === true,
    startLine: typeof props.startLine === "number" ? props.startLine : undefined,
    loc: 0,
    inDegree: 0,
    outDegree: 0,
  };
}

function CellView({ value, repo, onNode }: { value: Cell; repo: string; onNode: (id: string) => void }) {
  if (value === null) return <span className="muted">–</span>;
  if (typeof value === "number") return numberText(value);
  if (typeof value !== "object") return String(value);
  const part = (v: Cell, i: number) => <CellView key={i} value={v} repo={repo} onNode={onNode} />;
  if (isNode(value)) {
    const node = nodeOf(value);
    if (!canSelect(value, repo)) return <span className="muted mono">{value._node ? fullName(node) : `${value.labels.join(", ")} ${node.label}`}</span>;
    const place = node.kind === "file" || node.kind === "package" ? "" : ` in ${node.path}:${node.startLine}`;
    return (
      <button
        className="chip"
        title={`${fullName(node)}${place}`}
        onClick={(e) => {
          e.stopPropagation();
          onNode(node.id);
        }}
      >
        <NodeMark node={node} />
        <Name node={node} />
      </button>
    );
  }
  if (isPath(value)) {
    return (
      <span className="cell-list">
        {value._path.flatMap((step, i) => [i > 0 && isNode(step) && isNode(value._path[i - 1]) && <span key={`to ${i}`} className="cell-rel">→</span>, part(step, i)])}
      </span>
    );
  }
  if (isRelationship(value)) {
    return (
      <span className="cell-rel" title={JSON.stringify(value.props)}>
        {value.reversed ? `←${value._rel}` : `${value._rel}→`}
      </span>
    );
  }
  if (Array.isArray(value)) {
    if (!value.some((v) => isObject(v))) return value.map((v) => plain(v)).join(", ");
    return <span className="cell-list">{value.map(part)}</span>;
  }
  return <code>{plain(value)}</code>;
}

/** Small shares need more digits than large averages. */
const numberText = (n: number) => (Number.isInteger(n) || Math.abs(n) >= 1 ? count(n) : n.toLocaleString("en-US", { maximumSignificantDigits: 3 }));

/** A value as text, with nodes by their names. */
export function plain(value: Cell): string {
  if (value === null) return "";
  if (Array.isArray(value)) return value.map(plain).join(", ");
  if (!isObject(value)) return String(value);
  if (isNode(value)) return fullName(nodeOf(value));
  if (isRelationship(value)) return value.reversed ? `<-${value._rel}-` : `-${value._rel}->`;
  if (isPath(value)) return value._path.map(plain).join(value._path.some(isRelationship) ? " " : " -> ");
  return JSON.stringify(value);
}

export function toCsv(columns: string[], rows: Cell[][]): string {
  const quote = (s: string) => (/[",\n\r]/.test(s) ? `"${s.replaceAll('"', '""')}"` : s);
  return [columns, ...rows.map((r) => r.map(plain))].map((r) => r.map(quote).join(",")).join("\r\n");
}

/** A list of records; without the metadata of nodes, which nobody needs outside of here. */
export function toJson(columns: string[], rows: Cell[][]): string {
  return JSON.stringify(rows.map((r) => Object.fromEntries(columns.map((c, i) => [c, r[i]]))), null, 2);
}
