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

// Packages are shared by the languages of an ecosystem, which the server names
// after one of them (see lang.Ecosystem).
const ecosystems: Record<string, { name: string; languages: string[] }> = {
  javascript: { name: "JavaScript / TypeScript", languages: ["javascript", "typescript"] },
  c: { name: "C / C++", languages: ["c", "cpp"] },
};

export const ecosystemName = (id: string) => ecosystems[id]?.name ?? languageName(id);
export const languagesOf = (ecosystem: string) => ecosystems[ecosystem]?.languages ?? [ecosystem];
export const ecosystemOf = (language: string) =>
  Object.keys(ecosystems).find((id) => ecosystems[id].languages.includes(language)) ?? language;

export const languageName = (id: string) => languageNames[id] ?? id;
