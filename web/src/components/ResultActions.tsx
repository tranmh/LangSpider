import type { Cell } from "../api";
import { CopyButton } from "./CopyButton";
import { Icon } from "./Icon";
import { toCsv, toJson } from "./ResultTable";

type Props = {
  columns: string[];
  rows: Cell[][];
  /** Nodes that the canvas can show. */
  nodes: number;
  shown: boolean; // they are on the canvas
  onShow: (show: boolean) => void;
};

export function ResultActions({ columns, rows, nodes, shown, onShow }: Props) {
  return (
    <div className="result-actions">
      <button
        className="button"
        aria-pressed={shown && nodes > 0}
        disabled={nodes === 0}
        title={nodes === 0 ? "There are no nodes in this result" : undefined}
        onClick={() => onShow(!shown)}
      >
        <Icon name="graph" size={14} /> Show in graph
      </button>
      {rows.length > 0 && (
        <>
          <CopyButton text={() => toCsv(columns, rows)} label="CSV" />
          <CopyButton text={() => toJson(columns, rows)} label="JSON" />
        </>
      )}
    </div>
  );
}
