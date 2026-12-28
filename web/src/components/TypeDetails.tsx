import type { Details, GraphNode } from "../api";
import { count } from "../format";
import { splitName } from "../graph/names";
import { Rows } from "./DetailsPanel";
import { FunctionRow } from "./FunctionDetails";
import { Icon } from "./Icon";
import { languageLabel, Name, NodeMark } from "./Swatch";

type Props = { node: GraphNode; details: Details | undefined; onNavigate: (id: string) => void; onClose: () => void };

/** Types are only on the canvas in the results of queries. */
export function TypeDetails({ node, details, onNavigate, onClose }: Props) {
  const types = (title: string, list: GraphNode[] | undefined) =>
    list && list.length > 0 && (
      <Rows title={title} items={list}>
        {(t) => (
          <li key={t.id} className="row type-row">
            <NodeMark node={t} />
            <Name node={t} />
            <span className="row-end muted">{t.typeKind}</span>
          </li>
        )}
      </Rows>
    );
  return (
    <aside className="details" aria-label="Type details">
      <header className="details-head">
        <h2 className="mono">{splitName(node).join("")}</h2>
        <button className="icon-button" onClick={onClose} aria-label="Clear selection" title="Clear selection (Esc)">
          <Icon name="close" />
        </button>
        <p className="details-lang">
          <NodeMark node={node} /> {node.typeKind} <span className="muted">{languageLabel(node)}</span>
        </p>
        <p className="mono details-path">
          <button className="link" title="Show the file in the files view" onClick={() => onNavigate(`file:${node.path}`)}>
            {node.path}
          </button>
          <span className="muted">:{node.startLine}</span>
        </p>
      </header>
      <dl className="stats">
        <div>
          <dt>methods</dt>
          <dd>{details ? count(details.functions?.length ?? 0) : "–"}</dd>
        </div>
        <div>
          <dt>lines</dt>
          <dd>{count(node.loc)}</dd>
        </div>
      </dl>
      {types("Extends or implements", details?.bases)}
      {types("Extended or implemented by", details?.subtypes)}
      {details?.functions && (
        <Rows title="Methods" empty="Has no methods." items={details.functions}>
          {(f) => <FunctionRow key={f.id} node={f} onNavigate={onNavigate} />}
        </Rows>
      )}
    </aside>
  );
}
