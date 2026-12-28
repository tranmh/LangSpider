import { useEffect, useMemo, useState, type ReactNode } from "react";
import type { Stats } from "../api";
import { count, languageName } from "../format";
import { languageSlots } from "../graph/grouping";
import { LIMITS, type ColorBy, type SizeBy, type ViewState } from "../viewState";
import { Icon } from "./Icon";
import { Swatch } from "./Swatch";

type Props = {
  stats: Stats | undefined;
  view: ViewState;
  legend: ReactNode;
  onChange: (changes: Partial<ViewState>) => void;
};

const colorOptions: [ColorBy, string][] = [
  ["directory", "Directory"],
  ["community", "Cluster"],
  ["language", "Language"],
];

const sizeOptions: [SizeBy, string][] = [
  ["degree", "All links"],
  ["in", "Imported by"],
  ["out", "Imports"],
  ["loc", "Lines"],
];

export function FilterRail({ stats, view, legend, onChange }: Props) {
  return (
    <aside className="rail" aria-label="Filters">
      <Section title="Colour by">
        <Segmented options={colorOptions} value={view.colorBy} onChange={(colorBy) => onChange({ colorBy })} />
        {legend}
      </Section>
      <Section title="Size by">
        <select value={view.sizeBy} aria-label="Size by" onChange={(e) => onChange({ sizeBy: e.target.value as SizeBy })}>
          {sizeOptions.map(([value, label]) => (
            <option key={value} value={value}>
              {label}
            </option>
          ))}
        </select>
      </Section>
      {stats && stats.files > 0 && (
        <>
          <Section title="Languages">
            <Languages stats={stats} view={view} onChange={onChange} />
          </Section>
          <Section title="Links">
            <Check checked={view.typeOnly} onChange={(typeOnly) => onChange({ typeOnly })}>
              Type-only imports
            </Check>
            <Check checked={view.isolated} onChange={(isolated) => onChange({ isolated })}>
              Unconnected files
            </Check>
          </Section>
          <Section title="Files shown">
            <LimitSlider limit={view.limit} total={stats.files} onChange={(limit) => onChange({ limit })} />
          </Section>
          <Section title="Folder" grow>
            <Folders stats={stats} prefix={view.pathPrefix} onChange={(pathPrefix) => onChange({ pathPrefix })} />
          </Section>
        </>
      )}
    </aside>
  );
}

function Section({ title, grow, children }: { title: string; grow?: boolean; children: ReactNode }) {
  return (
    <section className={grow ? "rail-section rail-grow" : "rail-section"}>
      <h2>{title}</h2>
      {children}
    </section>
  );
}

function Segmented<T extends string>(props: { options: [T, string][]; value: T; onChange: (value: T) => void }) {
  return (
    <div className="segmented segmented-fill">
      {props.options.map(([value, label]) => (
        <button key={value} aria-pressed={props.value === value} onClick={() => props.onChange(value)}>
          {label}
        </button>
      ))}
    </div>
  );
}

function Check(props: { checked: boolean; onChange: (checked: boolean) => void; disabled?: boolean; children: ReactNode }) {
  return (
    <label className="check">
      <input
        type="checkbox"
        checked={props.checked}
        disabled={props.disabled}
        onChange={(e) => props.onChange(e.target.checked)}
      />
      {props.children}
    </label>
  );
}

function Languages({ stats, view, onChange }: { stats: Stats } & Pick<Props, "view" | "onChange">) {
  const all = stats.languages.map((l) => l.name);
  const active = view.languages.length ? view.languages : all;
  function toggle(name: string, on: boolean) {
    const next = all.filter((l) => (l === name ? on : active.includes(l)));
    onChange({ languages: next.length === all.length ? [] : next });
  }
  return stats.languages.map((l) => (
    <Check
      key={l.name}
      checked={active.includes(l.name)}
      // At least one language stays on, as none would mean all.
      disabled={active.length === 1 && active[0] === l.name}
      onChange={(on) => toggle(l.name, on)}
    >
      {view.colorBy === "language" && <Swatch slot={languageSlots[l.name] ?? null} />}
      <span className="check-label">{languageName(l.name)}</span>
      <span className="num muted">{count(l.files)}</span>
    </Check>
  ));
}

function LimitSlider({ limit, total, onChange }: { limit: number; total: number; onChange: (limit: number) => void }) {
  // Steps beyond the first that covers the whole repo change nothing.
  const enough = LIMITS.findIndex((l) => l >= total);
  const steps = enough < 0 ? LIMITS : LIMITS.slice(0, enough + 1);
  const current = Math.max(0, steps.findIndex((l) => l >= Math.min(limit, steps.at(-1)!)));
  const [dragged, setIndex] = useState(current);
  const index = Math.min(dragged, steps.length - 1); // another repo may have fewer steps
  useEffect(() => setIndex(current), [current, total]);
  useEffect(() => {
    if (index === current) return;
    const timer = setTimeout(() => onChange(steps[index]), 350);
    return () => clearTimeout(timer);
  }, [index]);
  const shown = steps[index] >= total ? "all" : count(steps[index]);
  return (
    <label className="slider">
      <input
        type="range"
        min={0}
        max={steps.length - 1}
        value={index}
        disabled={steps.length === 1}
        aria-label="Maximum number of files"
        aria-valuetext={shown}
        onChange={(e) => setIndex(Number(e.target.value))}
      />
      <span className="num">{shown === "all" ? `all ${count(total)}` : `up to ${shown}`}</span>
    </label>
  );
}

type Folder = { path: string; name: string; files: number; children: Folder[] };

function folderTree(stats: Stats): Folder[] {
  const root: Folder = { path: "", name: "", files: 0, children: [] };
  const byPath = new Map([["", root]]);
  // Parents precede their children, as directories are ordered by path.
  for (const d of [...stats.directories].sort((a, b) => a.path.length - b.path.length)) {
    const i = d.path.lastIndexOf("/");
    const folder = { path: d.path, name: d.path.slice(i + 1), files: d.files, children: [] };
    byPath.set(d.path, folder);
    byPath.get(d.path.slice(0, Math.max(0, i)))!.children.push(folder);
  }
  for (const f of byPath.values()) f.children.sort((a, b) => b.files - a.files || a.name.localeCompare(b.name));
  return root.children;
}

function Folders({ stats, prefix, onChange }: { stats: Stats; prefix: string; onChange: (prefix: string) => void }) {
  const tree = useMemo(() => folderTree(stats), [stats]);
  const [text, setText] = useState(prefix);
  useEffect(() => setText(prefix), [prefix]);
  return (
    <>
      <form
        className="path-field"
        onSubmit={(e) => {
          e.preventDefault();
          onChange(text.trim());
        }}
      >
        <input
          className="mono"
          value={text}
          onChange={(e) => setText(e.target.value)}
          onBlur={() => text.trim() !== prefix && onChange(text.trim())}
          placeholder="Path starts with"
          aria-label="Path starts with"
          spellCheck={false}
        />
        {prefix && (
          <button type="button" className="icon-button" aria-label="Show all folders" onClick={() => onChange("")}>
            <Icon name="close" size={14} />
          </button>
        )}
      </form>
      <ul className="tree">
        {tree.map((f) => (
          <FolderItem key={f.path} folder={f} prefix={prefix} onChange={onChange} />
        ))}
      </ul>
    </>
  );
}

function FolderItem({ folder, prefix, onChange }: { folder: Folder; prefix: string; onChange: (prefix: string) => void }) {
  const own = folder.path + "/";
  const [open, setOpen] = useState(prefix.startsWith(own) && prefix !== own);
  const active = prefix === own;
  return (
    <li>
      <div className={active ? "tree-row is-active" : "tree-row"}>
        {folder.children.length > 0 ? (
          <button
            className={open ? "tree-toggle is-open" : "tree-toggle"}
            aria-label={`${open ? "Collapse" : "Expand"} ${folder.name}`}
            aria-expanded={open}
            onClick={() => setOpen(!open)}
          >
            <Icon name="right" size={12} />
          </button>
        ) : (
          <span className="tree-toggle" />
        )}
        <button className="tree-name" aria-pressed={active} onClick={() => onChange(active ? "" : own)}>
          <span className="mono">{folder.name}</span>
          <span className="num muted">{count(folder.files)}</span>
        </button>
      </div>
      {open && (
        <ul>
          {folder.children.map((f) => (
            <FolderItem key={f.path} folder={f} prefix={prefix} onChange={onChange} />
          ))}
        </ul>
      )}
    </li>
  );
}
