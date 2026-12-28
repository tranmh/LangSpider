# LangSpider — code dependency graphs in Neo4j

## Context

Greenfield experiment (repo is empty, no commits) to learn Neo4j by building something
useful: point the tool at a git repo, get its dependency graphs stored in Neo4j, and
explore them in a good-looking web UI. Languages: Go, C#, C, C++, PHP, JavaScript,
TypeScript, Python. Graphs: file dependencies, call graph, package dependencies.
Questions about breadth, depth, cycles, impact etc. must be answerable.

Decisions taken with the user:
- **Parsing:** tree-sitter in a Go backend (syntactic; call graph is name/import-resolved, so approximate).
- **Questions:** built-in query panel + Cypher console + natural language → Cypher, with `claude -p` as the default provider and the Anthropic API (key) as the alternative.
- **Graph view:** 2D WebGL (Sigma.js).

Local toolchain verified: Go 1.27, gcc 15 (cgo OK), Node 22, Docker 29 + Compose. Ports 7474/7687 are free.

## Architecture

```
docker-compose.yml        neo4j:5-community (7474/7687, APOC plugin, named volume)
cmd/langspider/main.go    single binary: `serve` (API + embedded UI), `ingest <url|path>`
internal/
  repo/        clone (shallow, go-git or `git` CLI) or open local path; walk files, honour .gitignore, skip vendor/node_modules/build dirs
  lang/        Language interface + one file per language (go, csharp, c, cpp, php, javascript, typescript, python)
  extract/     tree-sitter parse → per-file facts (imports, definitions, call sites); worker pool
  resolve/     second pass: imports → files/packages, call sites → definitions
  manifest/    go.mod, package.json, composer.json, requirements.txt/pyproject.toml, *.csproj, CMakeLists/vcpkg/conan
  graph/       Neo4j schema (constraints/indexes), batched UNWIND writes, query library
  ask/         NL → Cypher: Provider interface, `claudecli` (default) and `anthropicapi`
  api/         HTTP handlers, SSE ingest progress
web/           React + TypeScript + Vite, built into internal/api/dist and served via go:embed
```

Libraries (check current versions at implementation time): `github.com/tree-sitter/go-tree-sitter`
plus the official grammar modules, `github.com/neo4j/neo4j-go-driver`, stdlib `net/http`;
frontend `sigma`, `graphology` (+ forceatlas2 worker layout, louvain communities), CodeMirror for the Cypher editor.

## Graph model

Nodes
- `Repo {id, name, url, commit, ingestedAt}`
- `File {repo, path, language, loc}`
- `Package {repo, name, language, kind: internal|external, version}`
- `Function {repo, id, name, qualifiedName, kind: function|method|constructor, file, startLine, endLine}`
- `Type {repo, id, name, qualifiedName, kind: class|struct|interface}` (owner of methods; helps call resolution)

Identity (see `internal/graph/schema.go`): File `(repo, path)`, Package `(repo, name, language)`, Function `(repo, id)` with id `<path>#<qualifiedName>@<line>:<col>`, Type `(repo, id)` with id `<path>#<qualifiedName>`.

Relationships
- `(Repo)-[:CONTAINS]->(File)`, `(Package)-[:CONTAINS]->(File)`, `(File)-[:DEFINES]->(Function|Type)`
- `(File)-[:IMPORTS {raw, line}]->(File)` — file dependency graph
- `(File)-[:USES]->(Package)` and derived `(Package)-[:DEPENDS_ON {weight}]->(Package)` — package graph
- `(Repo)-[:DECLARES {version, scope}]->(Package)` from manifests
- `(Function)-[:CALLS {count, confidence: exact|import|name}]->(Function)` — call graph

Every node carries `repo` so several repos coexist; re-ingest deletes that repo's subgraph first.

## Per-language meaning of each graph

| Language | File dependency | Package | Call resolution |
|---|---|---|---|
| Go | import → all files of the imported package | package dir / module; externals from go.mod | `pkg.Func` via import alias; methods by name within package |
| C# | `using` + referenced types → defining files | namespace; NuGet from .csproj | member name within imported namespaces |
| C / C++ | `#include` resolved against file dir + include roots | directory; system/third-party headers as external | name match, preferring included headers' units |
| PHP | `use` (PSR-4 from composer.json), `require/include` | namespace; composer packages | `Class::method`, `$this->`, functions by `use` |
| JS / TS | `import`/`require`/dynamic import, path + tsconfig alias + index resolution | directory; npm packages | imported bindings, then same-file, then name |
| Python | `import`/`from`, relative and absolute module resolution | package (dir with modules); pip deps | imported names, `self.` methods, then name |

Each language is one `lang.Language` implementation: file extensions, grammar, tree-sitter
queries (`.scm`) for imports/definitions/calls, and an import resolver. Unresolved calls
are dropped; ambiguous name matches are kept with `confidence: name` so the UI can filter them.

## API

- `POST /api/repos` {url | path} → starts ingest; `GET /api/repos/{id}/events` SSE progress
- `GET /api/repos`, `DELETE /api/repos/{id}`
- `GET /api/repos/{id}/graph?view=files|packages|calls&lang=&pathPrefix=&minConfidence=&limit=`
- `GET /api/repos/{id}/neighbors?node=&depth=&direction=` (expand on click)
- `GET /api/queries` + `POST /api/queries/{name}` — built-in questions
- `POST /api/cypher` — console, read-only
- `POST /api/ask` {question, provider} → {cypher, explanation, rows, graph}

Built-in questions: transitive dependencies/dependents to depth N (breadth per level),
longest dependency chain (depth), fan-in/fan-out ranking, cycles, shortest path A→B,
impact of changing X, entry points / unreachable functions, orphan files, external
package usage, cross-language edges. Uses APOC path expansion where it helps.

## Natural-language questions (`internal/ask`)

- Prompt = graph schema + a few example question→Cypher pairs + the question; response is JSON `{cypher, explanation}`.
- `claudecli` (default): runs `claude -p --output-format json` with the prompt on stdin, no tools.
- `anthropicapi`: used when selected in the UI/config and `ANTHROPIC_API_KEY` is set; model configurable, default a current Sonnet. Follow the claude-api skill when writing this.
- Generated Cypher is shown to the user and run through the same guard as the console: read-access session, write/`CALL` clauses rejected by a keyword check (allow-list of read procedures), timeout, row limit. On a Cypher error, one retry with the error fed back.

## Web UI

- **Top bar:** repo picker, "Add repo" dialog (URL or local path) with live progress.
- **Canvas (Sigma.js):** view switch Files / Packages / Calls; ForceAtlas2 in a web worker; colour by language, directory or Louvain community; node size by degree or PageRank; hover highlights neighbourhood and dims the rest; click selects, double-click expands neighbours; search with fly-to; filters for language, path prefix, call confidence, external packages.
- **Right panel:** node details (path, lines, in/out counts, top callers/callees) and stats.
- **Bottom/side tabs:** Questions (parameter forms → result table + highlighted subgraph), Cypher console, Ask (chat, shows generated Cypher, provider toggle).
- Large graphs: server caps nodes by degree with a "showing N of M" notice; call view starts scoped to a selected file/package.
- Dark theme by default, light toggle; follow the dataviz skill for the palette.

## Who does what (models)

- **Plan:** Fable (this session) — this document, plus a short brief per build step.
- **Code:** Opus subagents (`Agent` with `model: opus`), one per build step, run in sequence since steps build on each other; each gets the relevant plan sections, the files to touch, and the checks it must pass (`go build`, `go test`, frontend build).
- **Review:** Fable (this session) reviews each step's diff itself after the agent returns, and runs the build/tests.
- **Fix:** review findings go back to an Opus subagent (the same one via SendMessage where possible); Fable re-checks the fix before moving to the next step.

## Build order

1. Scaffolding: go.mod, docker-compose, Makefile (`make up`, `make dev`, `make build`), Neo4j schema, health endpoint.
2. Repo walk + tree-sitter extraction for Go and TypeScript/JavaScript; files graph end to end into Neo4j.
3. UI shell with Sigma canvas on the files view.
4. Remaining languages (Python, PHP, C, C++, C#), manifests, package graph.
5. Call graph extraction/resolution for all languages; calls view.
6. Built-in questions + Cypher console.
7. Ask (claude CLI, then API provider).
8. Polish: filters, layouts, README.

## Verification

- `go test ./...` — per-language fixtures in `testdata/<lang>/` (tiny repos with known imports/calls) asserting extracted edges; resolver unit tests; Cypher guard tests (writes rejected).
- `make up && make dev`, then ingest one real repo per language (e.g. a small Go CLI, an Express app, Flask, a Laravel package, a small C lib, a C++ lib, a .NET lib) and one mixed-language repo; check counts in Neo4j Browser (`MATCH (n) RETURN labels(n), count(*)`).
- Spot-check 5 known edges per graph type per language against the source.
- Drive the UI in the browser: switch views, expand a node, run each built-in question, run a console query, ask an NL question via `claude -p`, and via the API when a key is set.
- Ingest a large repo (~10k files) to confirm ingest time and canvas responsiveness.
