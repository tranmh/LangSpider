import { useEffect, useRef, useState } from "react";
import type { Confidence, Direction, GraphName, Params } from "./api";
import { ecosystemOf, languagesOf } from "./format";

// What a link to the app restores. It lives in the query string.
export type ViewState = {
  repo: string;
  view: ViewName;
  node: string;
  languages: string[]; // empty means all; ecosystems in the packages view
  pathPrefix: string;
  limit: number;
  colorBy: ColorBy | "auto";
  sizeBy: SizeBy;
  typeOnly: boolean; // show type-only imports
  isolated: boolean; // show files without visible imports
  external: boolean; // show external packages
  builtin: boolean; // show the standard libraries
  // Calls view: everything around one function, or else a part of the repo.
  focus: string; // node id of the function
  depth: number;
  direction: Direction;
  file: string; // path
  package: string; // "<ecosystem>:<name>"
  confidence: Confidence; // the least that is shown
  // The drawer
  panel: PanelName | "";
  question: string; // id of the question that was asked last
  params: Params; // those given for it
  show: boolean; // its answer is on the canvas
  ask: string; // what the model was asked last; a link only fills it in
};

export type ViewName = GraphName;
export type PanelName = "questions" | "cypher" | "ask";

export type ColorBy = "language" | "directory" | "community" | "package" | "file" | "type";
export type SizeBy = "degree" | "in" | "out" | "files" | "loc";

export const LIMITS = [100, 250, 500, 1000, 2000, 3000, 5000, 10000];
export const MAX_DEPTH = 5;

const viewNames: ViewName[] = ["files", "packages", "calls"];
const confidences: Confidence[] = ["exact", "import", "name"];

/** The groupings of a view. */
export const colorings: Record<ViewName, ColorBy[]> = {
  files: ["directory", "community", "language"],
  packages: ["directory", "community", "language"],
  calls: ["directory", "package", "file", "type", "community", "language"],
};

// Calls are read a part at a time, and there are many more functions than files.
const defaultLimits: Record<ViewName, number> = { files: 2000, packages: 2000, calls: 1000 };

const defaults: ViewState = {
  repo: "",
  view: "files",
  node: "",
  languages: [],
  pathPrefix: "",
  limit: defaultLimits.files,
  colorBy: "auto",
  sizeBy: "degree",
  typeOnly: true,
  isolated: true,
  external: true,
  builtin: false,
  focus: "",
  depth: 2,
  direction: "both",
  file: "",
  package: "",
  confidence: "import",
  panel: "",
  question: "",
  params: {},
  show: false,
  ask: "",
};

const PARAM = "q."; // what the names of the parameters of a question start with

/** No node id is a number, so the text of a parameter tells its type. */
function parseParams(q: URLSearchParams): Params {
  const params: Params = {};
  for (const [name, text] of q) {
    if (!name.startsWith(PARAM)) continue;
    params[name.slice(PARAM.length)] = /^(true|false|\d+)$/.test(text) ? JSON.parse(text) : text;
  }
  return params;
}

/** The grouping, by default one that divides what is shown: a package is within one directory. */
export function coloringOf(v: ViewState): ColorBy {
  if (v.colorBy !== "auto") return v.colorBy;
  if (v.view === "calls" && (v.focus || v.package)) return "file";
  return v.view === "calls" && v.file ? "type" : "directory";
}

function oneOf<T extends string, F extends string>(value: string | null, allowed: readonly T[], fallback: F): T | F {
  return allowed.includes(value as T) ? (value as T) : fallback;
}

function parse(search: string): ViewState {
  const q = new URLSearchParams(search);
  const limit = Number(q.get("limit"));
  const depth = Number(q.get("depth"));
  const view = oneOf(q.get("view"), viewNames, defaults.view);
  return {
    repo: q.get("repo") ?? "",
    view,
    node: q.get("node") ?? "",
    languages: q.get("lang")?.split(",").filter(Boolean) ?? [],
    pathPrefix: q.get("path") ?? "",
    limit: LIMITS.includes(limit) ? limit : defaultLimits[view],
    colorBy: oneOf(q.get("color"), colorings[view], "auto"),
    sizeBy: oneOf(q.get("size"), ["degree", "in", "out", "files", "loc"], defaults.sizeBy),
    typeOnly: q.get("types") !== "0",
    isolated: q.get("isolated") !== "0",
    external: q.get("external") !== "0",
    builtin: q.get("std") === "1",
    focus: q.get("focus") ?? "",
    depth: depth >= 1 && depth <= MAX_DEPTH ? Math.floor(depth) : defaults.depth,
    direction: oneOf(q.get("dir"), ["in", "out", "both"], defaults.direction),
    file: q.get("file") ?? "",
    package: q.get("package") ?? "",
    confidence: oneOf(q.get("confidence"), confidences, defaults.confidence),
    panel: oneOf(q.get("panel"), ["questions", "cypher", "ask"], ""),
    question: q.get("q") ?? "",
    params: parseParams(q),
    show: q.get("show") === "1",
    ask: q.get("ask") ?? "",
  };
}

function format(v: ViewState): string {
  const q = new URLSearchParams();
  if (v.repo) q.set("repo", v.repo);
  q.set("view", v.view);
  if (v.node) q.set("node", v.node);
  if (v.languages.length) q.set("lang", v.languages.join(","));
  if (v.pathPrefix) q.set("path", v.pathPrefix);
  if (v.limit !== defaultLimits[v.view]) q.set("limit", String(v.limit));
  if (v.colorBy !== "auto") q.set("color", v.colorBy);
  if (v.sizeBy !== defaults.sizeBy) q.set("size", v.sizeBy);
  if (!v.typeOnly) q.set("types", "0");
  if (!v.isolated) q.set("isolated", "0");
  if (!v.external) q.set("external", "0");
  if (v.builtin) q.set("std", "1");
  if (v.view === "calls") {
    if (v.focus) q.set("focus", v.focus);
    if (v.focus && v.depth !== defaults.depth) q.set("depth", String(v.depth));
    if (v.focus && v.direction !== defaults.direction) q.set("dir", v.direction);
    if (v.file) q.set("file", v.file);
    if (v.package) q.set("package", v.package);
    if (v.confidence !== defaults.confidence) q.set("confidence", v.confidence);
  }
  if (v.panel) q.set("panel", v.panel);
  if (v.question) {
    q.set("q", v.question);
    for (const [name, value] of Object.entries(v.params)) q.set(PARAM + name, String(value));
    if (v.show) q.set("show", "1");
  }
  if (v.ask) q.set("ask", v.ask);
  return `?${q}`;
}

export function useViewState() {
  const [state, setState] = useState(() => parse(location.search));
  const last = useRef(state);
  useEffect(() => {
    const url = format(state);
    if (url === location.search) return;
    // Going from function to function is navigation, so the back button works.
    const { repo, view, focus, file, package: pkg, question, show } = last.current;
    const asked = question !== state.question || show !== state.show;
    const moved = repo === state.repo && (asked || view !== state.view || focus !== state.focus || file !== state.file || pkg !== state.package);
    if (moved) history.pushState(null, "", url);
    else history.replaceState(null, "", url);
  }, [state]);
  useEffect(() => {
    last.current = state;
  }, [state]);
  useEffect(() => {
    const onPop = () => setState(parse(location.search));
    window.addEventListener("popstate", onPop);
    return () => window.removeEventListener("popstate", onPop);
  }, []);
  const patch = (changes: Partial<ViewState>) => setState((s) => ({ ...s, ...changes }));
  /** Like patch, but what was wrong is not kept for the back button. */
  const correct = (changes: Partial<ViewState>) => {
    last.current = { ...last.current, ...changes };
    patch(changes);
  };
  return [state, patch, correct] as const;
}

/** Changes that apply when another repo is opened: filters rarely carry over. */
export const openRepo = (repo: string): Partial<ViewState> => ({
  repo,
  node: "",
  languages: [],
  pathPrefix: "",
  focus: "",
  file: "",
  package: "",
  question: "",
  params: {},
  show: false,
  ask: "",
});

/** The part of the repo in the Calls view; without any it is all of it. */
export type CallScope = Partial<Pick<ViewState, "file" | "package" | "pathPrefix">>;

/** Changes that switch the Calls view to another part: one replaces the other. */
export const callScope = (scope: CallScope): Partial<ViewState> => ({
  focus: "",
  file: "",
  package: "",
  pathPrefix: "",
  ...scope,
  node: "",
});

/** Changes that put a function in the centre; the scope is kept for the way back. */
export const callFocus = (focus: string): Partial<ViewState> => ({ focus, node: focus });

/** Changes that apply when switching the view: selections and languages differ. */
export const openView = (v: ViewState, view: ViewName): Partial<ViewState> => ({
  view,
  node: "",
  focus: "",
  file: "",
  package: "",
  limit: v.limit === defaultLimits[v.view] ? defaultLimits[view] : v.limit,
  languages: [...new Set(v.languages.flatMap((l) => (view === "packages" ? ecosystemOf(l) : languagesOf(l))))],
  colorBy: colorings[view].some((c) => c === v.colorBy) ? v.colorBy : "auto",
  sizeBy: v.sizeBy === "files" ? "degree" : v.sizeBy,
});
