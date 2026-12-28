/** Queries to learn from, the simple ones first. $repo is the id of the open repo. */
export const examples = [
  {
    title: "The files that are imported most",
    query: `MATCH (f:File {repo: $repo})<-[:IMPORTS]-(importer:File)
RETURN f, count(importer) AS importedBy
ORDER BY importedBy DESC
LIMIT 25`,
  },
  {
    title: "Files and what they import",
    query: `MATCH p = (:File {repo: $repo})-[:IMPORTS]->(:File)
RETURN p
LIMIT 300`,
  },
  {
    title: "Everything around one file: package, functions, types",
    query: `// The file with the most types
MATCH (f:File {repo: $repo})-[:DEFINES]->(t:Type)
WITH f, count(t) AS types
ORDER BY types DESC
LIMIT 1
MATCH p = (f)--(neighbour)
WHERE NOT neighbour:Repo
RETURN p`,
  },
  {
    title: "Functions that call the most others",
    query: `MATCH (f:Function {repo: $repo})-[c:CALLS]->(g:Function)
WHERE c.confidence <> 'name'
RETURN f, count(g) AS callees, sum(c.count) AS calls
ORDER BY callees DESC
LIMIT 25`,
  },
  {
    title: "What is reached from one function, by distance",
    query: `// SHORTEST 1 finds one shortest path to each function
MATCH (start:Function {repo: $repo})
WITH start, COUNT { (start)-[:CALLS]->() } AS callees
ORDER BY callees DESC
LIMIT 1
MATCH p = SHORTEST 1 (start)-[:CALLS]->{1,3}(f:Function)
RETURN length(p) AS distance, count(f) AS breadth, collect(f)[..5] AS some
ORDER BY distance`,
  },
  {
    title: "Pairs of packages that depend on each other",
    query: `MATCH (a:Package {repo: $repo})-[x:DEPENDS_ON]->(b:Package)-[y:DEPENDS_ON]->(a)
WHERE a.name < b.name
RETURN a, x.weight AS imports, b, y.weight AS importsBack
ORDER BY imports + importsBack DESC`,
  },
  {
    title: "Recursive functions",
    query: `MATCH (f:Function {repo: $repo})-[c:CALLS]->(f)
WHERE c.confidence <> 'name'
RETURN f, f.file AS file, c.line AS line
ORDER BY file, line`,
  },
  {
    title: "Class hierarchies",
    query: `MATCH p = (:Type {repo: $repo})-[:EXTENDS|IMPLEMENTS]->(:Type)
RETURN p
LIMIT 300`,
  },
  {
    title: "Lines of code by language",
    query: `MATCH (f:File {repo: $repo})
RETURN f.language AS language, count(f) AS files, sum(f.loc) AS lines
ORDER BY lines DESC`,
  },
  {
    title: "External packages that all repositories share",
    query: `MATCH (p:Package {kind: 'external'})
WHERE NOT p.builtin
RETURN p.name AS package, p.language AS language, count(DISTINCT p.repo) AS repositories
ORDER BY repositories DESC, package
LIMIT 50`,
  },
];
