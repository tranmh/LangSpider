import { useState } from "react";
import type { DeclaredDependency, Details, FileCount, Graph, GraphEdge, GraphNode, Params, Stats } from "../api";
import { count, plural } from "../format";
import { fullName, splitName } from "../graph/names";
import type { Async } from "../hooks";
import type { CallScope } from "../viewState";
import { AskActions } from "./AskActions";
import { CopyButton } from "./CopyButton";
import { Rows } from "./DetailsPanel";
import { Icon } from "./Icon";
import { languageLabel, Name, NodeMark, Path } from "./Swatch";

type Props = {
  node: GraphNode;
  neighbors: Async<Graph>;
  details: Details | undefined;
  declared: DeclaredDependency[]; // in the whole repo
  onNavigate: (id: string) => void;
  onExpand: (id: string) => void;
  onCalls: (scope: CallScope) => void;
  onAsk: (question: string, params: Params) => void;
  onClose: () => void;
};

export function PackageDetails({ node, neighbors, details, declared, onNavigate, onExpand, onCalls, onAsk, onClose }: Props) {
  const data = neighbors.data?.nodes[0]?.id === node.id ? neighbors.data : undefined;
  const byId = new Map(data?.nodes.map((n) => [n.id, n]));
  const links = (end: "source" | "target", other: "source" | "target") =>
    (data?.edges ?? [])
      .filter((e) => e[end] === node.id && e.source !== e.target)
      .flatMap((e) => {
        const n = byId.get(e[other]);
        return n ? [{ e, n }] : [];
      })
      .sort((a, b) => b.e.weight! - a.e.weight! || fullName(a.n).localeCompare(fullName(b.n)));
  const outgoing = links("source", "target");
  const manifests = declared.filter((d) => d.id === node.id);
  const kind = node.builtin ? "Standard library" : node.external ? "External package" : "Internal package";
  return (
    <aside className="details" aria-label="Package details">
      <header className="details-head">
        <h2>{splitName(node)[1]}</h2>
        <button className="icon-button" onClick={onClose} aria-label="Clear selection" title="Clear selection (Esc)">
          <Icon name="close" />
        </button>
        <p className="mono details-path">{node.label === "." ? "(root directory)" : node.label}</p>
        <p className="details-lang">
          <NodeMark node={node} /> {kind} <span className="muted">{languageLabel(node)}</span>
        </p>
      </header>
      <dl className="stats">
        <div>
          <dt>used by</dt>
          <dd>{count(node.inDegree)}</dd>
        </div>
        {node.external ? (
          <div>
            <dt>importing files</dt>
            <dd>{details ? count(details.importedBy ?? 0) : "–"}</dd>
          </div>
        ) : (
          <>
            <div>
              <dt>uses</dt>
              <dd>{count(node.outDegree)}</dd>
            </div>
            <div>
              <dt>files</dt>
              <dd>{count(node.files ?? 0)}</dd>
            </div>
            <div>
              <dt>lines</dt>
              <dd>{count(node.loc)}</dd>
            </div>
          </>
        )}
      </dl>
      <div className="actions">
        <button className="button" onClick={() => onNavigate(node.id)}>
          <Icon name="target" size={14} /> Centre
        </button>
        <button className="button" onClick={() => onExpand(node.id)} disabled={node.inDegree + node.outDegree === 0}>
          <Icon name="expand" size={14} /> Expand
        </button>
        <CopyButton text={node.label} label="Copy name" />
      </div>
      <AskActions node={node} onAsk={onAsk} />
      {!node.external && (
        <button className="link details-folder" onClick={() => onCalls({ package: node.id.slice("package:".length) })}>
          Open call graph of this package
        </button>
      )}
      {manifests.length > 0 && (
        <Rows title="Declared in" items={manifests}>
          {(d) => (
            <li key={`${d.manifest} ${d.scope} ${d.version}`} className="declared">
              <Path path={d.manifest} />
              <Declaration d={d} />
            </li>
          )}
        </Rows>
      )}
      {node.external && !node.builtin && manifests.length === 0 && (
        <p className="hint details-note">No manifest in this repository declares this package.</p>
      )}
      {neighbors.error && <p className="notice notice-error">{neighbors.error.message}</p>}
      {data && (
        <>
          <Rows title="Used by" empty="No package of this repository uses this one." items={links("target", "source")}>
            {({ e, n }) => <Dependency key={e.id} edge={e} node={n} onNavigate={onNavigate} />}
          </Rows>
          {!node.external && (
            <>
              <Rows title="Depends on" empty="Depends on no other package." items={outgoing.filter(({ n }) => !n.builtin)}>
                {({ e, n }) => (
                  <Dependency key={e.id} edge={e} node={n} files={details?.dependencies?.[n.id]} onNavigate={onNavigate} />
                )}
              </Rows>
              {outgoing.some(({ n }) => n.builtin) && (
                <Rows title="Standard library" items={outgoing.filter(({ n }) => n.builtin)} page={8}>
                  {({ e, n }) => (
                    <Dependency key={e.id} edge={e} node={n} files={details?.dependencies?.[n.id]} onNavigate={onNavigate} />
                  )}
                </Rows>
              )}
            </>
          )}
        </>
      )}
      {node.external && details?.importers && (
        <Rows title="Imported most by" items={details.importers} total={details.importedBy}>
          {(f) => <FileRow key={f.path} file={f} unit="import" onNavigate={onNavigate} />}
        </Rows>
      )}
      {details?.files && (
        <Rows title="Files" items={details.files}>
          {(f) => <FileRow key={f.path} file={f} unit="line" onNavigate={onNavigate} />}
        </Rows>
      )}
    </aside>
  );
}

type DependencyProps = {
  edge: GraphEdge;
  node: GraphNode; // the other end
  files?: FileCount[]; // where the imports are
  onNavigate: (id: string) => void;
};

function Dependency({ edge, node, files, onNavigate }: DependencyProps) {
  const [open, setOpen] = useState(false);
  const summary = `${plural(edge.weight!, "import")} in ${plural(edge.files!, "file")}`;
  return (
    <li>
      <button onClick={() => onNavigate(node.id)} title={`${node.label}: ${summary}`}>
        <span className="row">
          <NodeMark node={node} />
          <Name node={node} />
          <span className="num row-end muted">{plural(edge.weight!, "import")}</span>
        </span>
      </button>
      {files && (
        <button className="disclosure" aria-expanded={open} onClick={() => setOpen(!open)}>
          <Icon name="right" size={10} /> in {plural(edge.files!, "file")}
        </button>
      )}
      {open && (
        <ul className="nested">
          {files?.map((f) => <FileRow key={f.path} file={f} unit="import" onNavigate={onNavigate} />)}
          {files && files.length < edge.files! && <li className="hint">and {count(edge.files! - files.length)} more</li>}
        </ul>
      )}
    </li>
  );
}

function FileRow({ file, unit, onNavigate }: { file: FileCount; unit: string; onNavigate: (id: string) => void }) {
  return (
    <li>
      <button onClick={() => onNavigate(`file:${file.path}`)} title={`Show ${file.path} in the files view`}>
        <span className="row">
          <Path path={file.path} />
          <span className="num row-end muted">{plural(file.count, unit)}</span>
        </span>
      </button>
    </li>
  );
}

function Declaration({ d }: { d: DeclaredDependency }) {
  return (
    <span className="specifier">
      {d.version && <code title={d.version}>{d.version}</code>}
      {d.scope !== "runtime" && <em>{d.scope}</em>}
    </span>
  );
}

// Indirect dependencies are not meant to be imported.
const isUnused = (d: DeclaredDependency) => !d.used && d.scope !== "indirect";

/** The dependencies that manifests declare, with those that no file imports flagged. */
export function DeclaredDependencies({ stats, onNavigate }: { stats: Stats; onNavigate: (id: string) => void }) {
  const [unusedOnly, setUnusedOnly] = useState(false);
  const all = stats.dependencies;
  const unused = all.filter(isUnused);
  if (all.length === 0) return null;
  return (
    <Rows
      title="Declared dependencies"
      items={unusedOnly ? unused : all}
      page={40}
      header={
        unused.length > 0 && (
          <div className="segmented segmented-fill">
            <button aria-pressed={!unusedOnly} onClick={() => setUnusedOnly(false)}>
              All {count(all.length)}
            </button>
            <button aria-pressed={unusedOnly} onClick={() => setUnusedOnly(true)}>
              Not imported {count(unused.length)}
            </button>
          </div>
        )
      }
    >
      {(d) => (
        <li key={`${d.id} ${d.manifest} ${d.scope} ${d.version}`}>
          <button onClick={() => onNavigate(d.id)} title={`${d.name} ${d.version}\n${d.scope} dependency in ${d.manifest}`}>
            <span className="row">
              <Name node={{ kind: "package", label: d.name, path: "", language: d.language, external: true }} />
              {isUnused(d) && <span className="badge">not imported</span>}
              <code className="row-end muted">{d.version}</code>
            </span>
            <span className="specifier">
              <code>{d.manifest}</code>
              {d.scope !== "runtime" && <em>{d.scope}</em>}
            </span>
          </button>
        </li>
      )}
    </Rows>
  );
}
