import { useEffect, useState } from "react";
import { ecosystemOf, languagesOf } from "./format";

// What a link to the app restores. It lives in the query string.
export type ViewState = {
  repo: string;
  view: ViewName;
  node: string;
  languages: string[]; // empty means all; ecosystems in the packages view
  pathPrefix: string;
  limit: number;
  colorBy: ColorBy;
  sizeBy: SizeBy;
  typeOnly: boolean; // show type-only imports
  isolated: boolean; // show files without visible imports
  external: boolean; // show external packages
  builtin: boolean; // show the standard libraries
};

export type ViewName = "files" | "packages";

export type ColorBy = "language" | "directory" | "community";
export type SizeBy = "degree" | "in" | "out" | "files" | "loc";

export const LIMITS = [100, 250, 500, 1000, 2000, 3000, 5000, 10000];

const defaults: ViewState = {
  repo: "",
  view: "files",
  node: "",
  languages: [],
  pathPrefix: "",
  limit: 2000,
  colorBy: "directory",
  sizeBy: "degree",
  typeOnly: true,
  isolated: true,
  external: true,
  builtin: false,
};

function oneOf<T extends string>(value: string | null, allowed: readonly T[], fallback: T): T {
  return allowed.includes(value as T) ? (value as T) : fallback;
}

function parse(search: string): ViewState {
  const q = new URLSearchParams(search);
  const limit = Number(q.get("limit"));
  return {
    repo: q.get("repo") ?? "",
    view: oneOf(q.get("view"), ["files", "packages"], defaults.view),
    node: q.get("node") ?? "",
    languages: q.get("lang")?.split(",").filter(Boolean) ?? [],
    pathPrefix: q.get("path") ?? "",
    limit: LIMITS.includes(limit) ? limit : defaults.limit,
    colorBy: oneOf(q.get("color"), ["language", "directory", "community"], defaults.colorBy),
    sizeBy: oneOf(q.get("size"), ["degree", "in", "out", "files", "loc"], defaults.sizeBy),
    typeOnly: q.get("types") !== "0",
    isolated: q.get("isolated") !== "0",
    external: q.get("external") !== "0",
    builtin: q.get("std") === "1",
  };
}

function format(v: ViewState): string {
  const q = new URLSearchParams();
  if (v.repo) q.set("repo", v.repo);
  q.set("view", v.view);
  if (v.node) q.set("node", v.node);
  if (v.languages.length) q.set("lang", v.languages.join(","));
  if (v.pathPrefix) q.set("path", v.pathPrefix);
  if (v.limit !== defaults.limit) q.set("limit", String(v.limit));
  if (v.colorBy !== defaults.colorBy) q.set("color", v.colorBy);
  if (v.sizeBy !== defaults.sizeBy) q.set("size", v.sizeBy);
  if (!v.typeOnly) q.set("types", "0");
  if (!v.isolated) q.set("isolated", "0");
  if (!v.external) q.set("external", "0");
  if (v.builtin) q.set("std", "1");
  return `?${q}`;
}

export function useViewState() {
  const [state, setState] = useState(() => parse(location.search));
  useEffect(() => history.replaceState(null, "", format(state)), [state]);
  const patch = (changes: Partial<ViewState>) => setState((s) => ({ ...s, ...changes }));
  return [state, patch] as const;
}

/** Changes that apply when another repo is opened: filters rarely carry over. */
export const openRepo = (repo: string): Partial<ViewState> => ({
  repo,
  node: "",
  languages: [],
  pathPrefix: "",
});

/** Changes that apply when switching the view: selections and languages differ. */
export const openView = (v: ViewState, view: ViewName): Partial<ViewState> => ({
  view,
  node: "",
  languages: [...new Set(v.languages.flatMap((l) => (view === "packages" ? ecosystemOf(l) : languagesOf(l))))],
  sizeBy: v.sizeBy === "files" ? "degree" : v.sizeBy,
});
