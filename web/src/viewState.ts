import { useEffect, useState } from "react";

// What a link to the app restores. It lives in the query string.
export type ViewState = {
  repo: string;
  view: "files";
  node: string;
  languages: string[]; // empty means all
  pathPrefix: string;
  limit: number;
  colorBy: ColorBy;
  sizeBy: SizeBy;
  typeOnly: boolean; // show type-only imports
  isolated: boolean; // show files without visible imports
};

export type ColorBy = "language" | "directory" | "community";
export type SizeBy = "degree" | "in" | "out" | "loc";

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
};

function oneOf<T extends string>(value: string | null, allowed: readonly T[], fallback: T): T {
  return allowed.includes(value as T) ? (value as T) : fallback;
}

function parse(search: string): ViewState {
  const q = new URLSearchParams(search);
  const limit = Number(q.get("limit"));
  return {
    repo: q.get("repo") ?? "",
    view: "files",
    node: q.get("node") ?? "",
    languages: q.get("lang")?.split(",").filter(Boolean) ?? [],
    pathPrefix: q.get("path") ?? "",
    limit: LIMITS.includes(limit) ? limit : defaults.limit,
    colorBy: oneOf(q.get("color"), ["language", "directory", "community"], defaults.colorBy),
    sizeBy: oneOf(q.get("size"), ["degree", "in", "out", "loc"], defaults.sizeBy),
    typeOnly: q.get("types") !== "0",
    isolated: q.get("isolated") !== "0",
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
