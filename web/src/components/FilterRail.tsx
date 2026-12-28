import { useEffect, useMemo, useState, type ReactNode } from "react";
import type { Confidence, Stats } from "../api";
import { count, ecosystemName, languageName, plural } from "../format";
import { confidences } from "../graph/confidence";
import { languageSlots } from "../graph/grouping";
import { callScope, coloringOf, colorings, LIMITS, type ColorBy, type SizeBy, type ViewName, type ViewState } from "../viewState";
import { Icon } from "./Icon";
import { Segmented } from "./Segmented";
import { Swatch } from "./Swatch";

type Props = {
  stats: Stats | undefined;
  view: ViewState;
  total: number | undefined; // nodes that match the filters
  result: boolean; // the canvas shows an answer instead of the view
  legend: ReactNode;
  onChange: (changes: Partial<ViewState>) => void;
};

const colorNames: Record<ColorBy, string> = {
  directory: "Directory",
  package: "Package",
  file: "File",
  type: "Class or type",
  community: "Cluster",
  language: "Language",
};
const colorOptions = (view: ViewName): [ColorBy, string][] =>
  colorings[view].map((c) => [c, view === "packages" && c === "directory" ? "Namespace" : colorNames[c]]);

const levels = Object.keys(confidences) as Confidence[];

const sizeOptions: Record<ViewName, [SizeBy, string][]> = {
  files: [
    ["degree", "All links"],
    ["in", "Imported by"],
    ["out", "Imports"],
    ["loc", "Lines"],
  ],
  packages: [
    ["degree", "All links"],
    ["in", "Used by"],
    ["out", "Depends on"],
    ["files", "Files"],
    ["loc", "Lines"],
  ],
  calls: [
    ["degree", "Callers and callees"],
    ["in", "Callers"],
    ["out", "Callees"],
    ["loc", "Lines"],
  ],
};

export function FilterRail({ stats, view, total, result, legend, onChange }: Props) {
  const packages = view.view === "packages";
  const calls = view.view === "calls";
  const colors = colorOptions(view.view);
  if (result) {
    return (
      <aside className="rail" aria-label="Legend">
        <Section title="Result">{legend}</Section>
        <Section title="Size by">
          <Select
            label="Size by"
            options={sizeOptions[view.view].filter(([size]) => size !== "files")}
            value={view.sizeBy === "files" ? "degree" : view.sizeBy}
            onChange={(sizeBy) => onChange({ sizeBy })}
          />
        </Section>
        <div className="rail-section rail-grow">
          <p className="hint">The filters of the view do not apply to results.</p>
        </div>
      </aside>
    );
  }
  return (
    <aside className="rail" aria-label="Filters">
      <Section title="Colour by">
        {colors.length > 3 ? (
          <Select label="Colour by" options={colors} value={coloringOf(view)} onChange={(colorBy) => onChange({ colorBy })} />
        ) : (
          <Segmented options={colors} value={coloringOf(view)} onChange={(colorBy) => onChange({ colorBy })} />
        )}
        {legend}
      </Section>
      <Section title="Size by">
        <Select label="Size by" options={sizeOptions[view.view]} value={view.sizeBy} onChange={(sizeBy) => onChange({ sizeBy })} />
      </Section>
      {stats && stats.files > 0 && (
        <>
          {!view.focus && (
            <Section title="Languages">
              <Languages stats={stats} view={view} onChange={onChange} />
            </Section>
          )}
          <Section title={packages ? "Show" : calls ? "Least certain calls shown" : "Links"}>
            {calls ? (
              <Segmented
                options={levels.map((c) => [c, confidences[c].label[0].toUpperCase() + confidences[c].label.slice(1), `${confidences[c].title} ${count(stats.callEdges[c])} in this repository.`])}
                value={view.confidence}
                onChange={(confidence) => onChange({ confidence })}
              />
            ) : packages ? (
              <>
                <Check checked={view.external} onChange={(external) => onChange({ external })}>
                  <span className="check-label">External packages</span>
                  <span className="num muted">{count(stats.packages.external)}</span>
                </Check>
                <Check checked={view.builtin} onChange={(builtin) => onChange({ builtin })}>
                  <span className="check-label">Standard library</span>
                  <span className="num muted">{count(stats.packages.builtin)}</span>
                </Check>
              </>
            ) : (
              <Check checked={view.typeOnly} onChange={(typeOnly) => onChange({ typeOnly })}>
                Type-only imports
              </Check>
            )}
            {!view.focus && (
              <Check checked={view.isolated} onChange={(isolated) => onChange({ isolated })}>
                Unconnected {calls ? "functions" : view.view}
              </Check>
            )}
          </Section>
          <Section title={packages ? "Packages shown" : calls ? "Functions shown" : "Files shown"}>
            <LimitSlider
              limit={view.limit}
              total={packages ? packageTotal(stats, view) : calls ? (total ?? stats.functions) : stats.files}
              noun={calls ? "functions" : view.view}
              onChange={(limit) => onChange({ limit })}
            />
          </Section>
          {!packages && (
            <Section title="Folder" grow>
              <Folders stats={stats} prefix={view.pathPrefix} onChange={(pathPrefix) => onChange(calls ? callScope({ pathPrefix }) : { pathPrefix })} />
            </Section>
          )}
        </>
      )}
    </aside>
  );
}

const packageTotal = ({ packages }: Stats, view: ViewState) =>
  packages.internal + (view.external ? packages.external : 0) + (view.builtin ? packages.builtin : 0);

function Section({ title, grow, children }: { title: string; grow?: boolean; children: ReactNode }) {
  return (
    <section className={grow ? "rail-section rail-grow" : "rail-section"}>
      <h2>{title}</h2>
      {children}
    </section>
  );
}

function Select<T extends string>(props: { label: string; options: [T, string][]; value: T; onChange: (value: T) => void }) {
  return (
    <select value={props.value} aria-label={props.label} onChange={(e) => props.onChange(e.target.value as T)}>
      {props.options.map(([value, label]) => (
        <option key={value} value={value}>
          {label}
        </option>
      ))}
    </select>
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
  const packages = view.view === "packages";
  const languages = packages
    ? stats.packages.languages.map((l) => ({ name: l.name, count: l.internal, title: `${ecosystemName(l.name)}: ${count(l.internal)} internal packages` }))
    : stats.languages.map((l) => ({ name: l.name, count: l.files, title: `${languageName(l.name)}: ${plural(l.files, "file")}` }));
  const all = languages.map((l) => l.name);
  const active = view.languages.length ? view.languages : all;
  function toggle(name: string, on: boolean) {
    const next = all.filter((l) => (l === name ? on : active.includes(l)));
    onChange({ languages: next.length === all.length ? [] : next });
  }
  return languages.map((l) => (
    <Check
      key={l.name}
      checked={active.includes(l.name)}
      // At least one language stays on, as none would mean all.
      disabled={active.length === 1 && active[0] === l.name}
      onChange={(on) => toggle(l.name, on)}
    >
      {coloringOf(view) === "language" && <Swatch slot={languageSlots[l.name] ?? null} />}
      <span className="check-label" title={l.title}>
        {packages ? ecosystemName(l.name) : languageName(l.name)}
      </span>
      <span className="num muted">{count(l.count)}</span>
    </Check>
  ));
}

function LimitSlider({ limit, total, noun, onChange }: { limit: number; total: number; noun: string; onChange: (limit: number) => void }) {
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
  if (steps.length === 1) return <p className="hint">{total === 1 ? "The only one" : `All ${count(total)}`}</p>;
  const shown = steps[index] >= total ? "all" : count(steps[index]);
  return (
    <label className="slider">
      <input
        type="range"
        min={0}
        max={steps.length - 1}
        value={index}
        aria-label={`Maximum number of ${noun}`}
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
