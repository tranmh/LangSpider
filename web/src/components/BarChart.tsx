import { useState } from "react";
import type { Chart } from "../api";
import { compact, count } from "../format";

/** One series: columns for steps in order, like levels, and bars for names. */
export function BarChart({ chart }: { chart: Chart }) {
  const [active, setActive] = useState<number>();
  const max = Math.max(1, ...chart.bars.map((b) => b.value));
  const bar = active === undefined ? undefined : chart.bars[active];
  const handlers = (i: number) => ({
    onPointerEnter: () => setActive(i),
    onPointerLeave: () => setActive(undefined),
    onFocus: () => setActive(i),
    onBlur: () => setActive(undefined),
    tabIndex: 0,
  });
  // The tallest column is labelled; all values are in the tooltip.
  const highest = chart.bars.findIndex((b) => b.value === max);
  const every = Math.ceil(chart.bars.length / 12);
  return (
    <figure className="chart">
      <figcaption>
        {chart.title}
        <span className="chart-readout" role="status">
          {bar && (
            <>
              <strong className="num">{count(bar.value)}</strong> {chart.unit}
              {chart.ordered ? `, ${chart.axis} ${bar.label}` : ` in ${bar.label}`}
            </>
          )}
        </span>
      </figcaption>
      {chart.ordered ? (
        <>
          <ol className="columns">
            {chart.bars.map((b, i) => (
              <li key={b.label} aria-label={`${chart.axis} ${b.label}: ${count(b.value)} ${chart.unit}`} {...handlers(i)}>
                <span className="column-value num">{i === highest && compact(b.value)}</span>
                <span className="column" style={{ height: `calc((100% - 33px) * ${b.value / max})` }} />
                <span className="column-label num">{i % every === 0 && b.label}</span>
              </li>
            ))}
          </ol>
          <p className="chart-axis">{chart.axis}</p>
        </>
      ) : (
        <ol className="hbars">
          {chart.bars.map((b, i) => (
            <li key={b.label} aria-label={`${b.label}: ${count(b.value)} ${chart.unit}`} {...handlers(i)}>
              <span className="hbar-label mono">
                <bdi>{b.label}</bdi>
              </span>
              <span className="hbar-track">
                <span className="hbar" style={{ width: `calc((100% - 40px) * ${b.value / max})` }} />
                <span className="num">{compact(b.value)}</span>
              </span>
            </li>
          ))}
        </ol>
      )}
    </figure>
  );
}
