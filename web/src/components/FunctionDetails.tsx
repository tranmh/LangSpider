import type { CalledNode, Confidence, Details, GraphNode, Params } from "../api";
import { count, ecosystemOf } from "../format";
import { confidences } from "../graph/confidence";
import { nameInId, splitName } from "../graph/names";
import { AskActions } from "./AskActions";
import { CopyButton } from "./CopyButton";
import { Rows } from "./DetailsPanel";
import { Icon } from "./Icon";
import { NodeMark, languageLabel, Name } from "./Swatch";

type Props = {
  node: GraphNode;
  details: Details | undefined;
  focused: boolean; // it is in the centre of the graph
  onNavigate: (id: string) => void;
  onFocus: (id: string) => void;
  onExpand: (id: string) => void;
  onAsk: (question: string, params: Params) => void;
  onClose: () => void;
};

const kindNames = { function: "Function", method: "Method", constructor: "Constructor", module: "Top-level code" };

export function FunctionDetails({ node, details, focused, onNavigate, onFocus, onExpand, onAsk, onClose }: Props) {
  const location = `${node.path}:${node.startLine}`;
  const lines = node.endLine! > node.startLine! ? `${node.startLine}–${node.endLine}` : node.startLine;
  const callers = details?.totalCallers ?? node.inDegree;
  const callees = details?.totalCallees ?? node.outDegree;
  return (
    <aside className="details" aria-label="Function details">
      <header className="details-head">
        <h2 className="mono">{splitName(node).join("")}</h2>
        <button className="icon-button" onClick={onClose} aria-label="Clear selection" title="Clear selection (Esc)">
          <Icon name="close" />
        </button>
        <p className="details-lang">
          <NodeMark node={node} /> {kindNames[node.functionKind ?? "function"]} <span className="muted">{languageLabel(node)}</span>
        </p>
        <p className="mono details-path">
          <button className="link" title="Show the file in the files view" onClick={() => onNavigate(`file:${node.path}`)}>
            {node.path}
          </button>
          {node.functionKind !== "module" && <span className="muted">:{lines}</span>}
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
        {node.type && (
          <p>
            <span className="muted">member of {details?.type?.typeKind ?? "type"} </span>
            <span className="mono details-package">{nameInId(node.type)}</span>
          </p>
        )}
      </header>
      <dl className="stats">
        <div>
          <dt>callers</dt>
          <dd>{count(callers)}</dd>
        </div>
        <div>
          <dt>calls</dt>
          <dd>{count(callees)}</dd>
        </div>
        <div title="Calls of libraries outside of this repository">
          <dt>external</dt>
          <dd>{count(node.externalCalls ?? 0)}</dd>
        </div>
        <div>
          <dt>lines</dt>
          <dd>{count(node.loc)}</dd>
        </div>
      </dl>
      <div className="actions">
        {focused ? (
          <button className="button" onClick={() => onNavigate(node.id)}>
            <Icon name="target" size={14} /> Centre
          </button>
        ) : (
          <button className="button button-primary" title="Show its callers and callees (double click)" onClick={() => onFocus(node.id)}>
            <Icon name="target" size={14} /> Focus
          </button>
        )}
        <button className="button" onClick={() => onExpand(node.id)} disabled={node.inDegree + node.outDegree === 0}>
          <Icon name="expand" size={14} /> Expand
        </button>
        <CopyButton text={location} label="Copy line" />
      </div>
      <AskActions node={node} onAsk={onAsk} />
      <button className="link details-folder" onClick={() => onNavigate(`file:${node.path}`)}>
        Show in Files view
      </button>
      {details?.callers && (
        <Calls
          key={`in ${node.id}`}
          title="Called by"
          empty={node.functionKind === "module" ? "Runs when the file is loaded." : "No call of it was found. It may be an entry point, or passed as a value."}
          calls={details.callers}
          total={callers}
          onNavigate={onNavigate}
        />
      )}
      {details?.callees && (
        <Calls
          key={`out ${node.id}`}
          title="Calls"
          empty="Calls no function of this repository."
          calls={details.callees}
          total={callees}
          onNavigate={onNavigate}
        />
      )}
    </aside>
  );
}

type CallsProps = { title: string; empty: string; calls: CalledNode[]; total: number; onNavigate: (id: string) => void };

function Calls({ title, empty, calls, total, onNavigate }: CallsProps) {
  return (
    <Rows title={title} empty={empty} items={calls} total={total}>
      {(c) => (
        <li key={c.id}>
          <button onClick={() => onNavigate(c.id)}>
            <span className="row">
              <NodeMark node={c} />
              <Name node={c} />
              <span className="row-end">
                <ConfidenceBadge confidence={c.confidence} candidates={c.candidates} />
              </span>
            </span>
            <span className="specifier">
              <code title={c.path}>{c.path.split("/").at(-1)}</code>
              {c.count > 1 && <span className="num">{count(c.count)} times</span>}
              <span className="num">line {c.line}</span>
            </span>
          </button>
        </li>
      )}
    </Rows>
  );
}

function ConfidenceBadge({ confidence, candidates }: { confidence: Confidence; candidates: number }) {
  const { label, title } = confidences[confidence];
  return (
    <span className="confidence" title={candidates > 1 ? `${title} It is one of ${candidates} candidates.` : title}>
      <span className={`key-line key-${confidence}`} /> {label}
      {candidates > 1 && ` 1/${candidates}`}
    </span>
  );
}

/** A function in a list of those that a file defines. */
export function FunctionRow({ node, onNavigate }: { node: GraphNode; onNavigate: (id: string) => void }) {
  return (
    <li>
      <button onClick={() => onNavigate(node.id)} title={`Show the callers and callees of ${splitName(node).join("")}`}>
        <span className="row">
          <NodeMark node={node} />
          <Name node={node} />
          <span className="num row-end muted">{node.functionKind === "module" ? "" : `line ${node.startLine}`}</span>
        </span>
      </button>
    </li>
  );
}
