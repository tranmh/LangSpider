import { useEffect, useState } from "react";

export type Theme = "dark" | "light";

const KEY = "langspider.theme";

/** The theme is an attribute on <html>; every colour is a CSS variable in styles.css. */
export function useTheme() {
  const [theme, setTheme] = useState<Theme>(() => (localStorage.getItem(KEY) === "light" ? "light" : "dark"));
  // During render, so that children read the right variables in their effects.
  document.documentElement.dataset.theme = theme;
  useEffect(() => localStorage.setItem(KEY, theme), [theme]);
  return [theme, () => setTheme(theme === "dark" ? "light" : "dark")] as const;
}

/** Whether the reader prefers less motion: then graphs appear when their layout is done, and the camera jumps. */
export const lessMotion = () => matchMedia("(prefers-reduced-motion: reduce)").matches;

export type GraphColors = {
  surface: string;
  ink: string;
  label: string;
  edge: string;
  other: string;
  series: string[]; // eight categories, then the steps of a scale
};

/** Resolves the CSS variables that WebGL needs as values. */
export function readGraphColors(): GraphColors {
  const style = getComputedStyle(document.documentElement);
  // The CSS minifier shortens #ffffff to #fff, but the scene calculates with six digits.
  const get = (name: string) =>
    style.getPropertyValue(name).trim().replace(/^#(.)(.)(.)$/, "#$1$1$2$2$3$3");
  return {
    surface: get("--canvas"),
    ink: get("--ink"),
    label: get("--graph-label"),
    edge: get("--graph-edge"),
    other: get("--series-other"),
    series: Array.from({ length: 14 }, (_, i) => i + 1).map((i) => get(`--series-${i}`)),
  };
}
