import type { Direction } from "../api";
import { ecosystemName } from "../format";
import { nameInId } from "../graph/names";
import { MAX_DEPTH, type ViewState } from "../viewState";
import { Icon } from "./Icon";
import { Segmented } from "./Segmented";

type Props = {
  view: ViewState;
  onSelect: (id: string) => void;
  onChange: (changes: Partial<ViewState>) => void;
};

const directions: [Direction, string][] = [
  ["in", "Callers"],
  ["both", "Both"],
  ["out", "Callees"],
];

/** Says which part of the call graph is on the canvas, and changes it. */
export function ScopeBar({ view, onSelect, onChange }: Props) {
  const { focus, depth, direction, file, pathPrefix } = view;
  if (focus) {
    const name = nameInId(focus);
    return (
      <div className="scope-bar" role="group" aria-label="Focus">
        <button className="scope-name mono" title={`${name}\nSelect it`} onClick={() => onSelect(focus)}>
          {name}
        </button>
        <Segmented options={directions} value={direction} onChange={(direction) => onChange({ direction })} />
        <div className="stepper" role="group" aria-label="Depth" title="How many calls away from the function">
          <button aria-label="Fewer steps" disabled={depth <= 1} onClick={() => onChange({ depth: depth - 1 })}>
            <Icon name="minus" size={12} />
          </button>
          <span className="num" aria-live="polite">
            depth {depth}
          </span>
          <button aria-label="More steps" disabled={depth >= MAX_DEPTH} onClick={() => onChange({ depth: depth + 1 })}>
            <Icon name="plus" size={12} />
          </button>
        </div>
        <button className="icon-button" aria-label="Leave the focus" title="Leave the focus" onClick={() => onChange({ focus: "" })}>
          <Icon name="close" size={14} />
        </button>
      </div>
    );
  }
  const [language, ...rest] = view.package.split(":");
  const pkg = rest.join(":");
  const [kind, name] = file ? ["File", file] : pkg ? ["Package", pkg === "." ? "(root)" : pkg] : pathPrefix ? ["Folder", pathPrefix] : [];
  if (!name) return null;
  return (
    <div className="scope-bar" role="group" aria-label="Scope">
      <span className="muted" title={pkg && ecosystemName(language)}>
        {kind}
      </span>
      <span className="scope-name mono" title={name}>
        <bdi>{name}</bdi>
      </span>
      <button
        className="icon-button"
        aria-label="Show the whole repository"
        title="Show the whole repository"
        onClick={() => onChange({ file: "", package: "", pathPrefix: "" })}
      >
        <Icon name="close" size={14} />
      </button>
    </div>
  );
}
