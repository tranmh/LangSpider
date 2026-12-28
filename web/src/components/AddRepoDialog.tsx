import { useState, type FormEvent } from "react";
import type { IngestEvent, IngestSummary, Repo } from "../api";
import { count, languageName, plural } from "../format";
import { languageSlots } from "../graph/grouping";
import { isRunning, type IngestJob } from "../hooks";
import { Dialog } from "./Dialog";
import { Icon } from "./Icon";
import { Swatch } from "./Swatch";

type Props = {
  job: IngestJob | undefined;
  onStart: (source: string, repo?: Repo) => void;
  onReset: () => void;
  onClose: () => void;
};

export function AddRepoDialog({ job, onStart, onReset, onClose }: Props) {
  const [source, setSource] = useState(job?.source ?? "");
  const running = isRunning(job);
  const error = job?.error ?? job?.event?.error;
  const summary = job?.event?.summary;

  function submit(e: FormEvent) {
    e.preventDefault();
    if (source.trim()) onStart(source.trim(), job?.repo);
  }

  return (
    <Dialog title={job?.repo ? `Re-analyse ${job.repo.name}` : "Add repository"} onClose={onClose}>
      <form onSubmit={submit}>
        <label className="field">
          <span>Git URL or local path</span>
          <input
            className="mono"
            value={source}
            onChange={(e) => setSource(e.target.value)}
            placeholder="https://github.com/owner/repo or /home/me/project"
            disabled={running || !!summary || job?.repo !== undefined}
            autoFocus
            spellCheck={false}
          />
        </label>
        {!job && <p className="hint">The code is read, never changed. Adding a repository again refreshes its graph.</p>}
        {job && !error && <Progress event={job.event} attached={job.attached} />}
        {error && (
          <p className="notice notice-error" role="alert">
            <Icon name="alert" /> <span>{error}</span>
          </p>
        )}
        {summary && <Summary summary={summary} />}
        <footer>
          {summary ? (
            <>
              {!job.repo && (
                <button type="button" className="button" onClick={() => (setSource(""), onReset())}>
                  Add another
                </button>
              )}
              <button type="button" className="button button-primary" onClick={onClose} autoFocus>
                View graph
              </button>
            </>
          ) : (
            <>
              <button type="button" className="button" onClick={onClose}>
                {running ? "Continue in background" : "Cancel"}
              </button>
              <button type="submit" className="button button-primary" disabled={running || !source.trim()}>
                {error ? "Try again" : running ? "Analysing…" : "Analyse"}
              </button>
            </>
          )}
        </footer>
      </form>
    </Dialog>
  );
}

const phases: { id: IngestEvent["phase"]; label: string }[] = [
  { id: "clone", label: "Open repository" },
  { id: "list", label: "List files" },
  { id: "parse", label: "Parse source" },
  { id: "resolve", label: "Resolve imports" },
  { id: "write", label: "Write graph" },
];

function Progress({ event, attached }: { event?: IngestEvent; attached?: boolean }) {
  const current = event?.phase === "done" ? phases.length : phases.findIndex((p) => p.id === event?.phase);
  return (
    <div className="progress" aria-live="polite">
      {attached && <p className="hint">This repository is already being analysed; showing its progress.</p>}
      <ol>
        {phases.map((p, i) => (
          <li key={p.id} className={i < current ? "is-done" : i === current ? "is-current" : ""}>
            <span className="phase-mark">{i < current && <Icon name="check" size={12} />}</span>
            {p.label}
            {i === current && event && event.total > 0 && (
              <>
                <progress max={event.total} value={event.done} aria-label={p.label} />
                <span className="num">
                  {count(event.done)} / {count(event.total)}
                </span>
              </>
            )}
          </li>
        ))}
      </ol>
    </div>
  );
}

function Summary({ summary }: { summary: IngestSummary }) {
  const languages = Object.entries(summary.files).sort((a, b) => b[1] - a[1]);
  const files = languages.reduce((sum, [, n]) => sum + n, 0);
  return (
    <div className="summary">
      <dl className="stats">
        <div>
          <dt>files</dt>
          <dd>{count(files)}</dd>
        </div>
        <div>
          <dt title="Pairs of files of which one imports the other">file links</dt>
          <dd>{count(summary.importEdges)}</dd>
        </div>
        <div>
          <dt>functions</dt>
          <dd>{count(summary.functions)}</dd>
        </div>
        <div>
          <dt title="Pairs of a caller and a callee">call links</dt>
          <dd>{count(summary.callEdges.exact + summary.callEdges.import + summary.callEdges.name)}</dd>
        </div>
        <div>
          <dt>seconds</dt>
          <dd>{(summary.durationMs / 1000).toFixed(1)}</dd>
        </div>
      </dl>
      <p className="summary-languages">
        {languages.map(([l, n]) => (
          <span key={l}>
            <Swatch slot={languageSlots[l] ?? null} /> {languageName(l)} <span className="num muted">{count(n)}</span>
          </span>
        ))}
      </p>
      {files === 0 && <p className="hint">No files in a supported language were found.</p>}
      {(summary.unresolved > 0 || summary.parseErrors > 0) && (
        <p className="hint">
          {[
            summary.unresolved > 0 && `${plural(summary.unresolved, "import")} of ${count(summary.imports)} could not be resolved`,
            summary.parseErrors > 0 && `${plural(summary.parseErrors, "file")} had syntax errors and may be incomplete`,
          ]
            .filter(Boolean)
            .join("; ")}
          .
        </p>
      )}
    </div>
  );
}
