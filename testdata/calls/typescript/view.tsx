import { memo } from "react";

const Row = memo(function Row() { return <li />; });

export function List() {
  return <ul><Row /></ul>;
}
