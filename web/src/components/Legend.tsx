import { count } from "../format";
import type { Grouping } from "../graph/grouping";
import { Swatch } from "./Swatch";

type Props = {
  grouping: Grouping;
  typeOnly: boolean; // such imports are drawn
  onHover: (group: string) => void; // "" when the pointer leaves
};

/** Pointing at an entry singles out its files, for when two colours look alike. */
export function Legend({ grouping, typeOnly, onHover }: Props) {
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
            <Swatch slot={g.slot} />
            <span className="legend-label" title={g.label}>
              {g.label}
            </span>
            <span className="num muted">{count(g.count)}</span>
          </li>
        ))}
      </ul>
      <p>
        <span className="key-line" /> import
        {typeOnly && (
          <>
            <span className="key-line key-dashed" /> type only
          </>
        )}
      </p>
    </div>
  );
}
