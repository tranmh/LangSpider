import type { GraphName, Param, Params, Question } from "./api";
import type { ViewState } from "./viewState";

/** The graph that a node belongs to; none for a type. */
export function graphOf(id: string): GraphName | undefined {
  return ({ file: "files", package: "packages", function: "calls" } as const)[id.split(":")[0] as "file" | "package" | "function"];
}

/** The graph that a question is asked about. */
export const graphOfParams = (q: Question, params: Params) => (params.on ?? q.views[0]) as GraphName;

/** The parameters that apply, as some are only for one of the graphs. */
export const paramsOf = (q: Question, params: Params): Param[] =>
  q.params.filter((p) => !p.views || p.views.includes(graphOfParams(q, params)));

export const isComplete = (q: Question, params: Params) => paramsOf(q, params).every((p) => p.type !== "node" || params[p.name]);

/** Fills in what the page already tells: its graph, the selected node and the confidence of calls. */
export function startParams(q: Question, view: ViewState, selected: string): Params {
  const picked = graphOf(selected) ?? view.view;
  const on = q.views.includes(picked) ? picked : q.views.includes(view.view) ? view.view : q.views[0];
  const params: Params = {};
  for (const p of q.params) {
    if (p.name === "on") params.on = on;
    else if (p.name === "confidence" && on === "calls" && view.confidence !== "import") params.confidence = view.confidence;
    else if (p.type === "node" && !Object.values(params).includes(selected) && graphOf(selected) === on) params[p.name] = selected;
  }
  return params;
}
