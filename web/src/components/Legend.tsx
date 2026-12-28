import type { Confidence } from "../api";
import { count } from "../format";
import { confidences } from "../graph/confidence";
import type { Grouping } from "../graph/grouping";
import type { LoadedGraph } from "../graph/model";
import { Swatch } from "./Swatch";

type Props = {
  kind: LoadedGraph["kind"];
  grouping: Grouping;
  typeOnly: boolean; // such imports are drawn
  confidence: Confidence; // the least that is drawn
  onHover: (group: string) => void; // "" when the pointer leaves
};

/** Pointing at an entry singles out its nodes, for when two colours look alike. */
export function Legend({ kind, grouping, typeOnly, confidence, onHover }: Props) {
  if (grouping.groups.length === 0) return null;
  const levels = Object.keys(confidences) as Confidence[];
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
      {kind === "result" ? null : kind === "packages" ? (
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
      ) : kind === "calls" ? (
        <>
          <p>
            <Swatch slot={null} /> function
            <Swatch slot={null} mark="soft" /> method
          </p>
          <p>
            <Swatch slot={null} mark="diamond" /> constructor
            <Swatch slot={null} mark="square" /> top-level code
          </p>
          <p>
            {levels.slice(0, levels.indexOf(confidence) + 1).map((c) => (
              <span key={c} className="key" title={confidences[c].title}>
                <span className={`key-line key-${c}`} /> {confidences[c].label}
              </span>
            ))}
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
