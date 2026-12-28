import { useEffect, useRef, useState } from "react";
import { api, ApiError, type IngestEvent, type Repo } from "./api";

export type Async<T> = { data?: T; error?: ApiError; loading: boolean };

/**
 * Runs load when deps change. While loading, data still holds the previous
 * result, so that the page does not flash.
 */
export function useAsync<T>(load: ((signal: AbortSignal) => Promise<T>) | null, deps: unknown[]): Async<T> {
  const [state, setState] = useState<Async<T>>({ loading: load !== null });
  useEffect(() => {
    if (!load) {
      setState({ loading: false });
      return;
    }
    const abort = new AbortController();
    setState((s) => ({ ...s, loading: true }));
    load(abort.signal).then(
      (data) => !abort.signal.aborted && setState({ data, loading: false }),
      (error) => !abort.signal.aborted && setState({ error: toApiError(error), loading: false }),
    );
    return () => abort.abort();
    // The caller lists what load depends on.
  }, deps);
  return state;
}

export const toApiError = (err: unknown) => (err instanceof ApiError ? err : new ApiError(0, String(err)));

export type IngestJob = {
  source: string;
  repo?: Repo; // that is analysed again
  id?: string;
  attached?: boolean; // the ingest was already running
  event?: IngestEvent;
  error?: string;
};

export const isRunning = (job: IngestJob | undefined) =>
  job !== undefined && !job.error && job.event?.phase !== "done" && job.event?.phase !== "error";

/** Starts ingests and follows their progress, also while the dialog is closed. */
export function useIngest(onDone: (id: string, again: boolean) => void) {
  const [job, setJob] = useState<IngestJob>();
  const events = useRef<EventSource>(null);
  const done = useRef(onDone);
  done.current = onDone;

  useEffect(() => () => events.current?.close(), []);

  async function start(source: string, repo?: Repo) {
    events.current?.close();
    setJob({ source, repo });
    let id: string;
    let attached = false;
    try {
      ({ id } = await api.addRepo(source));
    } catch (err) {
      const e = toApiError(err);
      if (e.status !== 409 || typeof e.body.id !== "string") {
        setJob({ source, repo, error: e.message });
        return;
      }
      id = e.body.id;
      attached = true;
    }
    setJob({ source, repo, id, attached });
    const stream = new EventSource(api.eventsUrl(id));
    events.current = stream;
    stream.onmessage = (msg) => {
      const event = JSON.parse(msg.data) as IngestEvent;
      setJob({ source, repo, id, attached, event });
      if (event.phase === "done" || event.phase === "error") stream.close();
      if (event.phase === "done") done.current(id, repo !== undefined);
    };
    stream.onerror = () => {
      // The browser retries after a dropped connection, but not after an HTTP error.
      if (stream.readyState === EventSource.CLOSED) {
        setJob({ source, repo, id, error: "Lost the progress stream. The server may have been restarted." });
      }
    };
  }

  return { job, start, clear: () => setJob(undefined) };
}
