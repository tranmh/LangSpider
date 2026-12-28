import { useEffect, useMemo, useRef, useState, type KeyboardEvent } from "react";
import type { GraphNode } from "../api";
import { count } from "../format";
import { Icon } from "./Icon";
import { Popover } from "./Popover";
import { fullName, splitName } from "../graph/names";
import { Name, PackageMark } from "./Swatch";

const MAX_RESULTS = 12;

type Props = { noun: "file" | "package"; nodes: GraphNode[]; truncated: boolean; onPick: (id: string) => void };

export function SearchBox({ noun, nodes, truncated, onPick }: Props) {
  const [query, setQuery] = useState("");
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(0);
  const input = useRef<HTMLInputElement>(null);
  const results = useMemo(() => search(nodes, query), [nodes, query]);

  useEffect(() => {
    const onKey = (e: globalThis.KeyboardEvent) => {
      const target = e.target as HTMLElement;
      if (e.key !== "/" || e.ctrlKey || e.metaKey || target.matches("input, textarea, [contenteditable]")) return;
      if (document.querySelector("dialog[open]")) return;
      e.preventDefault();
      input.current?.focus();
      input.current?.select();
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, []);

  function pick(node: GraphNode | undefined) {
    if (!node) return;
    setOpen(false);
    input.current?.blur();
    onPick(node.id);
  }

  function onKeyDown(e: KeyboardEvent) {
    const last = Math.min(results.length, MAX_RESULTS) - 1;
    if (e.key === "ArrowDown") setActive(Math.min(active + 1, last));
    else if (e.key === "ArrowUp") setActive(Math.max(active - 1, 0));
    else if (e.key === "Enter") pick(results[active]);
    else return;
    e.preventDefault();
  }

  const showResults = open && query.trim() !== "";
  return (
    <div className="search">
      <Icon name="search" size={14} />
      <input
        ref={input}
        type="text"
        role="combobox"
        aria-label={`Search ${noun}s`}
        aria-expanded={showResults}
        aria-controls="search-results"
        aria-activedescendant={showResults && results.length ? `search-${active}` : undefined}
        placeholder={`Search ${noun}s`}
        value={query}
        spellCheck={false}
        autoComplete="off"
        onFocus={() => setOpen(true)}
        onChange={(e) => {
          setQuery(e.target.value);
          setActive(0);
          setOpen(true);
        }}
        onKeyDown={onKeyDown}
      />
      <kbd>/</kbd>
      {showResults && (
        <Popover
          className="menu search-menu"
          onClose={() => {
            setOpen(false);
            input.current?.blur();
          }}
        >
          <ul id="search-results" role="listbox">
            {results.slice(0, MAX_RESULTS).map((n, i) => (
              <li
                key={n.id}
                id={`search-${i}`}
                role="option"
                aria-selected={i === active}
                onPointerMove={() => setActive(i)}
                // Keeps the focus, so that the input does not lose the click.
                onPointerDown={(e) => e.preventDefault()}
                onClick={() => pick(n)}
              >
                {n.kind === "package" && <PackageMark node={n} />}
                <Name node={n} />
                <span className="num muted" title="Links in and out">
                  {count(n.inDegree + n.outDegree)}
                </span>
              </li>
            ))}
          </ul>
          <p className="menu-foot">
            {results.length === 0
              ? `No ${noun} matches`
              : results.length > MAX_RESULTS
                ? `${count(results.length)} matches, showing the best ${MAX_RESULTS}`
                : `${count(results.length)} ${results.length === 1 ? "match" : "matches"}`}
            {truncated && ` among the ${count(nodes.length)} ${noun}s shown`}
          </p>
        </Popover>
      )}
    </div>
  );
}

/** Best matches first: last part before the full name, substrings before scattered letters. */
function search(nodes: GraphNode[], query: string): GraphNode[] {
  const q = query.trim().toLowerCase();
  if (!q) return [];
  const scored: { n: GraphNode; score: number }[] = [];
  for (const n of nodes) {
    const path = fullName(n).toLowerCase();
    const name = splitName(n)[1].toLowerCase();
    let score: number;
    if (name.startsWith(q)) score = 0;
    else if (name.includes(q)) score = 1;
    else if (path.includes(q)) score = 2;
    else {
      const gaps = scatter(path, q);
      if (gaps === null) continue;
      score = 3 + gaps / 100;
    }
    scored.push({ n, score });
  }
  return scored
    .sort(
      (a, b) =>
        a.score - b.score ||
        b.n.inDegree + b.n.outDegree - (a.n.inDegree + a.n.outDegree) ||
        fullName(a.n).length - fullName(b.n).length,
    )
    .map((s) => s.n);
}

/** How far apart the letters of q are in text, or null if they are not all there in order. */
function scatter(text: string, q: string): number | null {
  let [from, gaps] = [text.indexOf(q[0]), 0];
  if (from < 0) return null;
  for (const letter of q.slice(1)) {
    const at = text.indexOf(letter, from + 1);
    if (at < 0) return null;
    gaps += at - from - 1;
    from = at;
  }
  return gaps <= q.length * 4 ? gaps : null;
}
