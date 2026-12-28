import { useState } from "react";
import type { GraphNode, Repo } from "../api";
import { count, plural } from "../format";
import type { Theme } from "../theme";
import { isRunning, type IngestJob } from "../hooks";
import { Icon, Logo } from "./Icon";
import { Popover } from "./Popover";
import type { ViewName } from "../viewState";
import { SearchBox } from "./SearchBox";

type Props = {
  repos: Repo[];
  repo: Repo | undefined;
  job: IngestJob | undefined;
  view: ViewName;
  nodes: GraphNode[];
  truncated: boolean;
  theme: Theme;
  onView: (view: ViewName) => void;
  onRepo: (id: string) => void;
  onAdd: () => void;
  onReanalyse: (repo: Repo) => void;
  onDelete: (repo: Repo) => void;
  onNode: (id: string) => void;
  onTheme: () => void;
};

export function TopBar(props: Props) {
  const { job, theme } = props;
  const progress = job?.event && job.event.total > 0 ? ` ${Math.round((100 * job.event.done) / job.event.total)}%` : "";
  return (
    <header className="topbar">
      <h1>
        <Logo /> LangSpider
      </h1>
      <RepoPicker {...props} />
      <button className="button" onClick={props.onAdd}>
        {isRunning(job) ? (
          <>
            <span className="spinner" /> Analysing{progress}
          </>
        ) : (
          <>
            <Icon name="plus" size={14} /> Add repo
          </>
        )}
      </button>
      <nav className="segmented" aria-label="Graph">
        <button aria-pressed={props.view === "files"} onClick={() => props.onView("files")}>
          Files
        </button>
        <button aria-pressed={props.view === "packages"} onClick={() => props.onView("packages")}>
          Packages
        </button>
        <button aria-pressed={props.view === "calls"} onClick={() => props.onView("calls")}>
          Calls
        </button>
      </nav>
      <SearchBox
        noun={({ files: "file", packages: "package", calls: "function" } as const)[props.view]}
        nodes={props.nodes}
        // What is not on the canvas can only be found by the server.
        remote={props.view === "calls" || props.truncated ? props.repo?.id : undefined}
        onPick={props.onNode}
      />
      <button
        className="icon-button"
        onClick={props.onTheme}
        aria-label={theme === "dark" ? "Use the light theme" : "Use the dark theme"}
        title={theme === "dark" ? "Light theme" : "Dark theme"}
      >
        <Icon name={theme === "dark" ? "sun" : "moon"} />
      </button>
    </header>
  );
}

function RepoPicker({ repos, repo, job, onRepo, onReanalyse, onDelete }: Props) {
  const [open, setOpen] = useState(false);
  return (
    <div className="repo-picker">
      <button className="button" aria-expanded={open} onClick={() => setOpen(!open)} disabled={repos.length === 0}>
        <span className="repo-name">{repo?.name ?? "Repositories"}</span>
        <Icon name="chevron" size={14} />
      </button>
      {open && (
        <Popover className="menu" onClose={() => setOpen(false)}>
          <ul>
            {repos.map((r) => (
              <li key={r.id} className={r.id === repo?.id ? "is-active" : ""}>
                <button
                  className="menu-item"
                  onClick={() => {
                    setOpen(false);
                    onRepo(r.id);
                  }}
                >
                  <span className="menu-line">
                    <strong>{r.name}</strong>
                    <span className="num muted">{plural(r.files, "file")}</span>
                  </span>
                  <span className="mono muted menu-url" title={r.commit && `Commit ${r.commit}`}>
                    {r.url}
                  </span>
                </button>
                <button
                  className="icon-button"
                  aria-label={`Re-analyse ${r.name}`}
                  title={isRunning(job) ? "Another analysis is running" : "Re-analyse: read the code again"}
                  disabled={isRunning(job)}
                  onClick={() => {
                    setOpen(false);
                    onReanalyse(r);
                  }}
                >
                  <Icon name="refresh" />
                </button>
                <button
                  className="icon-button"
                  aria-label={`Delete ${r.name}`}
                  title="Delete graph"
                  onClick={() => {
                    setOpen(false);
                    onDelete(r);
                  }}
                >
                  <Icon name="trash" />
                </button>
              </li>
            ))}
          </ul>
          <p className="menu-foot">{count(repos.length)} in the database</p>
        </Popover>
      )}
    </div>
  );
}
