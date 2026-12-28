import { useEffect, useMemo, useRef, useState, type KeyboardEvent } from "react";
import { api, type GraphNode } from "../api";
import { count } from "../format";
import { Icon } from "./Icon";
import { Popover } from "./Popover";
import { useAsync } from "../hooks";
import { fullName, splitName } from "../graph/names";
import { Name, NodeMark } from "./Swatch";

const MAX_RESULTS = 12;
const TYPING_PAUSE = 120; // ms
const NONE: GraphNode[] = [];

type Props = {
  noun: "file" | "package" | "function";
  nodes: GraphNode[];
  /** The repo to search on the server, instead of the nodes. */
  remote: string | undefined;
  /** Of a field in a form: its id and the name that it holds. The search of the page has none. */
  field?: { id: string; text: string };
  onPick: (id: string, node: GraphNode) => void;
};

export function SearchBox({ noun, nodes, remote, field, onPick }: Props) {
  const [query, setQuery] = useState(field?.text ?? "");
  const id = field?.id ?? "search";
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(0);
  const input = useRef<HTMLInputElement>(null);
  const local = useMemo(() => (remote ? NONE : search(nodes, query)), [remote, nodes, query]);
  const text = query.trim();
  const found = useAsync(
    remote && text
      ? async (signal) => {
          await new Promise((resolve) => setTimeout(resolve, TYPING_PAUSE));
          return signal.aborted ? NONE : api.search(remote, noun, text, MAX_RESULTS, signal);
        }
      : null,
    [remote, noun, text],
  );
  const results = remote ? (found.data ?? NONE) : local;

  useEffect(() => {
    if (field) return;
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

  const showResults = open && text !== "" && text !== field?.text;

  function pick(node: GraphNode | undefined) {
    if (!node) return;
    setOpen(false);
    if (field) setQuery(fullName(node));
    else input.current?.blur();
    onPick(node.id, node);
  }

  function onKeyDown(e: KeyboardEvent) {
    const last = Math.min(results.length, MAX_RESULTS) - 1;
    if (e.key === "ArrowDown") setActive(Math.min(active + 1, last));
    else if (e.key === "ArrowUp") setActive(Math.max(active - 1, 0));
    else if (e.key === "Enter" && showResults) pick(results[active]);
    else return;
    e.preventDefault();
  }

  // In the drawer the menu has to open upwards and out of a scrolling box.
  const box = field && showResults ? input.current?.getBoundingClientRect() : undefined;
  return (
    <div className={field ? "search search-field" : "search"}>
      <Icon name="search" size={14} />
      <input
        id={field?.id}
        ref={input}
        type="text"
        role="combobox"
        aria-label={field ? undefined : `Search ${noun}s`}
        aria-expanded={showResults}
        aria-controls={`${id}-results`}
        aria-activedescendant={showResults && results.length ? `${id}-${active}` : undefined}
        placeholder={field ? `Find a ${noun}` : `Search ${noun}s`}
        value={query}
        spellCheck={false}
        autoComplete="off"
        onFocus={(e) => {
          setOpen(true);
          if (field) e.target.select();
        }}
        onBlur={() => field && setQuery(field.text)}
        onChange={(e) => {
          setQuery(e.target.value);
          setActive(0);
          setOpen(true);
        }}
        onKeyDown={onKeyDown}
      />
      {!field && <kbd>/</kbd>}
      {showResults && (
        <Popover
          className="menu search-menu"
          style={box && { position: "fixed", left: box.left, top: "auto", bottom: window.innerHeight - box.top + 6 }}
          onClose={() => {
            setOpen(false);
            if (!field) input.current?.blur();
          }}
        >
          <ul id={`${id}-results`} role="listbox">
            {results.slice(0, MAX_RESULTS).map((n, i) => (
              <li
                key={n.id}
                id={`${id}-${i}`}
                role="option"
                aria-selected={i === active}
                onPointerMove={() => setActive(i)}
                // Keeps the focus, so that the input does not lose the click.
                onPointerDown={(e) => e.preventDefault()}
                onClick={() => pick(n)}
              >
                {n.kind !== "file" && <NodeMark node={n} />}
                <Name node={n} />
                {n.kind === "function" && (
                  <span className="search-file mono muted" title={n.path}>
                    <bdi>{n.path}</bdi>
                  </span>
                )}
                <span className="num muted" title="Links in and out">
                  {count(n.inDegree + n.outDegree)}
                </span>
              </li>
            ))}
          </ul>
          <p className="menu-foot">
            {found.error
              ? found.error.message
              : found.loading && results.length === 0
                ? "Searching"
                : results.length === 0
                  ? `No ${noun} matches`
                  : remote && results.length === MAX_RESULTS
                    ? `The best ${MAX_RESULTS} matches`
                    : results.length > MAX_RESULTS
                      ? `${count(results.length)} matches, showing the best ${MAX_RESULTS}`
                : `${count(results.length)} ${results.length === 1 ? "match" : "matches"}`}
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
