import type { ReactNode } from "react";
import type { Confidence } from "../api";
import { count } from "../format";
import { confidences } from "../graph/confidence";
import type { Grouping, Mark } from "../graph/grouping";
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
        <p>
          <Key mark="disc">internal</Key>
          <Key mark="ring">external</Key>
          <Key mark="diamond">standard</Key>
          <Key line="">dependency</Key>
          <Key line="key-thick">many imports</Key>
        </p>
      ) : kind === "calls" ? (
        <p>
          <Key mark="disc">function</Key>
          <Key mark="soft">method</Key>
          <Key mark="diamond">constructor</Key>
          <Key mark="square">top-level code</Key>
          {levels.slice(0, levels.indexOf(confidence) + 1).map((c) => (
            <Key key={c} line={`key-${c}`} title={confidences[c].title}>
              {confidences[c].label}
            </Key>
          ))}
        </p>
      ) : (
        <p>
          <Key line="">import</Key>
          {typeOnly && <Key line="key-dashed">type only</Key>}
        </p>
      )}
    </div>
  );
}

/** Explains a mark or a line. */
function Key({ mark, line, title, children }: { mark?: Mark; line?: string; title?: string; children: ReactNode }) {
  return (
    <span className="key" title={title}>
      {mark ? <Swatch slot={null} mark={mark} /> : <span className={`key-line ${line}`} />} {children}
    </span>
  );
}
