import { useEffect, useRef, useState, type KeyboardEvent, type PointerEvent, type ReactNode } from "react";
import type { PanelName } from "../viewState";
import { Icon } from "./Icon";

const HEIGHT = "langspider.drawer";
const MIN_HEIGHT = 180;
const maxHeight = () => Math.max(MIN_HEIGHT, window.innerHeight - 260); // some of the graph stays in view
const clamp = (height: number) => Math.min(maxHeight(), Math.max(MIN_HEIGHT, height));

const tabs: [PanelName | "ask", string][] = [
  ["questions", "Questions"],
  ["cypher", "Cypher"],
  ["ask", "Ask"],
];

type Props = {
  panel: PanelName | "";
  onPanel: (panel: PanelName | "") => void;
  /** Panels stay as they are while another one is in front. */
  panels: Record<PanelName, ReactNode>;
};

export function Drawer({ panel, onPanel, panels }: Props) {
  const [height, setHeight] = useState(() => clamp(Number(localStorage.getItem(HEIGHT)) || 340));
  const [visited, setVisited] = useState<PanelName[]>([]);
  const drag = useRef<number>(null); // from the pointer to the top of the drawer
  if (panel && !visited.includes(panel)) setVisited([...visited, panel]);

  useEffect(() => localStorage.setItem(HEIGHT, String(height)), [height]);
  useEffect(() => {
    const onResize = () => setHeight(clamp);
    window.addEventListener("resize", onResize);
    return () => window.removeEventListener("resize", onResize);
  }, []);

  function onPointerMove(e: PointerEvent) {
    if (drag.current !== null) setHeight(clamp(window.innerHeight - e.clientY + drag.current));
  }

  function onResizeKey(e: KeyboardEvent) {
    const change = { ArrowUp: 24, ArrowDown: -24, PageUp: 120, PageDown: -120 }[e.key];
    if (!change) return;
    e.preventDefault();
    setHeight((h) => clamp(h + change));
  }

  function onTabKey(e: KeyboardEvent<HTMLElement>) {
    const step = { ArrowLeft: -1, ArrowRight: 1 }[e.key];
    if (!step) return;
    const buttons = [...e.currentTarget.querySelectorAll<HTMLButtonElement>("[role=tab]:not(:disabled)")];
    const next = buttons[(buttons.indexOf(document.activeElement as HTMLButtonElement) + step + buttons.length) % buttons.length];
    next.focus();
    if (panel) next.click();
  }

  return (
    <footer className="drawer" aria-label="Query panels" style={{ height: panel ? height : undefined }}>
      {panel && (
        <div
          className="drawer-edge"
          role="separator"
          aria-orientation="horizontal"
          aria-label="Height of the panel"
          aria-valuenow={height}
          aria-valuemin={MIN_HEIGHT}
          aria-valuemax={maxHeight()}
          tabIndex={0}
          onKeyDown={onResizeKey}
          onPointerDown={(e) => {
            e.currentTarget.setPointerCapture(e.pointerId);
            drag.current = e.clientY - window.innerHeight + height;
          }}
          onPointerMove={onPointerMove}
          onLostPointerCapture={() => (drag.current = null)}
        />
      )}
      <div className="drawer-tabs">
        <div role="tablist" onKeyDown={onTabKey}>
          {tabs.map(([name, label]) =>
            name === "ask" ? (
              <button key={name} role="tab" aria-selected={false} disabled title="Not available yet">
                {label}
              </button>
            ) : (
              <button
                key={name}
                role="tab"
                id={`tab-${name}`}
                aria-selected={panel === name}
                aria-controls={visited.includes(name) ? `panel-${name}` : undefined}
                tabIndex={panel === name || (!panel && name === "questions") ? 0 : -1}
                onClick={() => onPanel(name)}
              >
                {label}
              </button>
            ),
          )}
        </div>
        {panel && (
          <button className="icon-button" aria-label="Close the panel" title="Close the panel" onClick={() => onPanel("")}>
            <Icon name="chevron" />
          </button>
        )}
      </div>
      {visited.map((name) => (
        <div key={name} className="drawer-panel" role="tabpanel" id={`panel-${name}`} aria-labelledby={`tab-${name}`} hidden={panel !== name}>
          {panels[name]}
        </div>
      ))}
    </footer>
  );
}
