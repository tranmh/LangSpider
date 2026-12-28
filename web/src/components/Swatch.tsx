export function Swatch({ slot }: { slot: number | null }) {
  const color = slot === null ? "var(--series-other)" : `var(--series-${slot + 1})`;
  return <span className="swatch" style={{ background: color }} />;
}

/** A path with its file name emphasised; the directory is cut first. */
export function Path({ path }: { path: string }) {
  const i = path.lastIndexOf("/") + 1;
  return (
    <span className="path" title={path}>
      {i > 0 && (
        <span className="path-dir">
          <bdi>{path.slice(0, i)}</bdi>
        </span>
      )}
      <span className="path-name">{path.slice(i)}</span>
    </span>
  );
}
