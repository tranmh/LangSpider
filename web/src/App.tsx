import { useEffect, useState } from "react";

type Health = {
  status: "ok" | "degraded";
  neo4j: { connected: boolean; error?: string };
};

export function App() {
  const [health, setHealth] = useState<Health>();
  const [error, setError] = useState<string>();

  useEffect(() => {
    const abort = new AbortController();
    fetch("/api/health", { signal: abort.signal })
      .then((res) => {
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        return res.json();
      })
      .then(setHealth)
      .catch((err) => {
        if (!abort.signal.aborted) setError(String(err));
      });
    return () => abort.abort();
  }, []);

  return (
    <main>
      <h1>LangSpider</h1>
      {error && <p>Backend unreachable: {error}</p>}
      {!error && !health && <p>Checking…</p>}
      {health && (
        <p>
          Neo4j: {health.neo4j.connected ? "connected" : `not connected (${health.neo4j.error})`}
        </p>
      )}
    </main>
  );
}
