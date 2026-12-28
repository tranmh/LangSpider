export const count = (n: number) => n.toLocaleString("en-US");

export const plural = (n: number, one: string, many = `${one}s`) => `${count(n)} ${n === 1 ? one : many}`;

export function compact(n: number): string {
  return n < 10_000 ? count(n) : `${(n / 1000).toFixed(n < 100_000 ? 1 : 0)}k`;
}

const languageNames: Record<string, string> = {
  go: "Go",
  typescript: "TypeScript",
  javascript: "JavaScript",
  python: "Python",
  php: "PHP",
  c: "C",
  cpp: "C++",
  csharp: "C#",
};

export const languageName = (id: string) => languageNames[id] ?? id;

export function splitPath(path: string): [dir: string, name: string] {
  const i = path.lastIndexOf("/") + 1;
  return [path.slice(0, i), path.slice(i)];
}
