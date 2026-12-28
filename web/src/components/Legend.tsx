import { count } from "../format";
import type { Grouping } from "../graph/grouping";
import type { ViewName } from "../viewState";
import { Swatch } from "./Swatch";

type Props = {
  kind: ViewName;
  grouping: Grouping;
  typeOnly: boolean; // such imports are drawn
  onHover: (group: string) => void; // "" when the pointer leaves
};

/** Pointing at an entry singles out its nodes, for when two colours look alike. */
export function Legend({ kind, grouping, typeOnly, onHover }: Props) {
  if (grouping.groups.length === 0) return null;
  return (
    <div className="legend">
      <ul onPointerLeave={() => onHover("")}>
        {grouping.groups.map((g) => (
          <li
            key={g.key}
            tabIndex={0}
            onPointerEnter={() => onHover(g.key)}
            onFocus={() => onHover(g.key)}
            onBlur={() => onHover("")}
          >
            <Swatch slot={g.slot} mark={g.mark} />
            <span className="legend-label" title={g.label}>
              {g.label}
            </span>
            <span className="num muted">{count(g.count)}</span>
          </li>
        ))}
      </ul>
      {kind === "packages" ? (
        <>
          <p>
            <Swatch slot={null} /> internal
            <Swatch slot={null} mark="ring" /> external
            <Swatch slot={null} mark="diamond" /> standard
          </p>
          <p>
            <span className="key-line" /> dependency
            <span className="key-line key-thick" /> many imports
          </p>
        </>
      ) : (
        <p>
          <span className="key-line" /> import
          {typeOnly && (
            <>
              <span className="key-line key-dashed" /> type only
            </>
          )}
        </p>
      )}
    </div>
  );
}
