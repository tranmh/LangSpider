// The questions, Cypher and ask panels will open from here.
const tabs = ["Questions", "Cypher", "Ask"];

export function Drawer() {
  return (
    <footer className="drawer" aria-label="Query panels">
      {tabs.map((t) => (
        <button key={t} disabled title="Not available yet">
          {t}
        </button>
      ))}
    </footer>
  );
}
