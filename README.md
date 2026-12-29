# LangSpider

LangSpider reads a git repository, stores what depends on what in [Neo4j](https://neo4j.com/), and draws it in the browser. It shows three graphs: which files import each other, which packages depend on each other, and which functions call each other. You can explore them, ask ready-made questions about depth, breadth, cycles and impact, write Cypher, or ask in plain language.

It understands Go, C#, C, C++, PHP, JavaScript, TypeScript and Python, and runs on your own machine.

![The file graph of redis, coloured by directory](docs/screenshots/files-redis.png)

*The 909 source files of redis: the server in blue, and the libraries that it bundles around it.*

**Contents:** [What you get](#what-you-get) · [Quick start](#quick-start) · [Using it](#using-it) · [The graph in Neo4j](#the-graph-in-neo4j) · [Ask](#ask) · [Configuration](#configuration) · [Security](#security) · [How it works](#how-it-works) · [Accuracy and limits](#accuracy-and-limits) · [Development](#development)

## What you get

### Files

An arrow leads from a file to each file that it imports or includes. Files that belong together end up close to each other, so the picture often shows the real structure better than the directory tree does. Select a file to see both directions, with the line of each import.

![The header server.h of redis with everything that it is linked to](docs/screenshots/details-redis.png)

### Packages

The same dependencies, one level up. Filled circles are packages of the repo, rings are external packages, and diamonds are the standard library. A thicker line stands for more imports. Versions come from the manifests, such as `go.mod` or `package.json`.

![The packages of leveldb with external packages and the standard library](docs/screenshots/packages-leveldb.png)

### Calls

Functions and methods, and who calls whom. Focus on one function to get its callers on the left and its callees on the right, up to five steps away. Each call has a confidence, because it is resolved without a type checker: *certain*, *likely* or *guess*. Guesses are hidden unless you ask for them.

![Callers and callees of Command.ExecuteC in cobra](docs/screenshots/calls-focus-cobra.png)

![Animation: pointing at a function, selecting it, and focusing on it](docs/screenshots/focus-a-function.gif)

### Questions

Thirteen built-in questions cover depth, breadth, cycles, paths, impact and hygiene. Every answer is a sentence, a table and, where it helps, a chart, and it can be shown on the canvas.

![What Command.ExecuteC depends on, level by level](docs/screenshots/question-dependencies-cobra.png)

![The longest chain of includes in redis, 18 steps](docs/screenshots/longest-chain-redis.png)

### Cypher console

Write your own queries, with completion, examples and the schema at hand. Results with nodes or paths can be drawn, also if they mix files, packages, functions and types. The console only reads.

![A query for the classes that implement the interfaces of leveldb](docs/screenshots/cypher-console.png)

### Ask

Ask in your own words. Claude either picks a built-in question or writes a Cypher query; LangSpider checks it, runs it read-only, and shows the result together with the query.

![A question in plain language, its answer, and the generated Cypher](docs/screenshots/ask-cypher-leveldb.png)

### Languages

| Language | File dependencies | Packages | Calls |
|---|---|---|---|
| Go | imports, through `go.mod`; an import links to every non-test file of the package | import path | package functions; methods through declared and inferred types |
| JavaScript, TypeScript | `import`, `export … from`, `require`, `import()` with a literal; `tsconfig` paths and workspaces | workspace name and directory, else directory | imported names, classes, `this`, types where they are written down |
| Python | `import` and `from`, tried from plausible source roots | dotted package name | imported names, `self`, constructors assigned to variables |
| PHP | class names through Composer autoloading or their declaration; `include` and `require` | namespace | functions, static calls, `$this`, declared types |
| C, C++ | `#include`, with paths from CMake and `compile_commands.json`, else the nearest matching header | directory | functions in reachable files; in C++ also classes and methods |
| C# | types that a file uses, as C# files do not import each other | namespace | methods through declared types, `using` and project references |

## Quick start

You need:

- Go 1.27 or later, and a C compiler such as gcc or clang (the tree-sitter parsers are C code)
- Node.js 22 with npm
- Docker with Compose, for Neo4j
- git

In the directory of this repo:

```sh
make up       # start Neo4j, build LangSpider and run it in the background
```

`make start` does the same. The first build compiles eight parsers, so it takes longer than later ones. Then open <http://localhost:8080>, choose **Add repository**, and enter a git URL or the path of a local directory, for example `https://github.com/spf13/cobra`.

![The dialog after redis has been analysed](docs/screenshots/add-repo-redis.png)

The command line does the same:

```sh
bin/langspider ingest https://github.com/spf13/cobra
bin/langspider ingest ~/src/my-project
```

To get the graphs as a file instead, without Neo4j or Docker, use `export`. It analyses the repo in the same way and writes what `ingest` would store, together with the summary, to a JSON file:

```sh
bin/langspider export ~/src/my-project my-project.json
```

The file has a `format` field (`langspider-export/1`), the `source`, the `summary`, and a `snapshot` with the files, imports, packages, functions, types, inheritances and calls, each call with its `Confidence`. It suits scripts and pipelines that want the call graph of a repo, such as comparing an original program with a translation of it.

Remote repos are cloned without history into the cache directory. Local directories are only read. `bin/langspider help` lists all commands and settings, and `make down` (or `make stop`) stops LangSpider and Neo4j and keeps the data. The server writes its log to `bin/langspider.log`.

If port 8080 is taken, choose another address: `LANGSPIDER_ADDR=127.0.0.1:8090 make up`. To run the server in the foreground instead, use `make db build` and then `bin/langspider serve`.

## Using it

- **Views.** *Files*, *Packages* and *Calls* in the header switch between the three graphs.
- **Point, click, double-click.** Pointing at a node highlights its neighbours, a click opens its details, and a double-click expands it, or in the calls view focuses on it.
- **Colour and size.** Colour by directory, language or cluster (found from the links alone); calls also by file, package or type. Size by links in, out or both, or by lines.
- **Filters.** Language, folder, type-only imports, external packages, unconnected nodes, the least certain calls, and how many nodes to show, the most connected first.
- **Search.** Press `/` to find a file, package or function.
- **Links.** The address holds the view, filters, selection and question, so you can bookmark or share it with somebody who uses the same server. If a function has moved in the meantime, it is found by its name.
- **Re-analyse.** Next to each repo in the picker; it reads the code again and replaces the graph.

A light theme is behind the button at the top right:

![The file graph of hono in the light theme](docs/screenshots/files-hono-light.png)

### The questions

| Id | Question | Answers |
|---|---|---|
| `dependencies` | What does it depend on? | everything that a node needs, by distance, and the breadth of each level |
| `dependents` | What depends on it? | what a change may affect |
| `longest-chain` | Longest dependency chain | how deep the graph is |
| `profile` | Depth and breadth profile | how many nodes each layer has |
| `fan` | Most connected | ranking by fan-in or fan-out, and the instability of packages |
| `cycles` | Cycles | groups that depend on each other; among functions, recursion |
| `shortest-path` | Shortest path from A to B | how A comes to depend on B |
| `common` | What do A and B share? | common dependencies or dependents |
| `orphans` | Possibly unused code | files nothing imports, functions nothing calls |
| `entry-points` | Entry points | functions that call others but are not called |
| `external-packages` | External dependencies | use compared with the manifests: unused or undeclared |
| `cross-language` | Links between languages | imports and calls from one language to another |
| `hotspots` | Hotspots | large and much depended upon: lines × fan-in |

They are also available as `POST /api/queries/<id>`.

## The graph in Neo4j

```mermaid
graph LR
  Repo -->|CONTAINS| File
  Repo -->|DECLARES| Package
  Package -->|CONTAINS| File
  Package -->|DEPENDS_ON| Package
  File -->|IMPORTS| File
  File -->|USES| Package
  File -->|DEFINES| Function
  File -->|DEFINES| Type
  Type -->|HAS_METHOD| Function
  Type -->|EXTENDS, IMPLEMENTS| Type
  Function -->|CALLS| Function
```

| Node | Identified by | Other properties |
|---|---|---|
| `Repo` | `id`, the name and a hash of the source | `name`, `url`, `commit` |
| `File` | `repo`, `path` | `language`, `loc`, `package`, and numbers of calls by outcome (`callsExact`, `callsImport`, `callsName`, `callsExternal`, `callsUnresolved`) |
| `Package` | `repo`, `name`, `language` | `kind` (`internal` or `external`), `builtin`, `version`, `files`, `loc` |
| `Function` | `repo`, `id` = `path#qualifiedName@line:column` | `name`, `qualifiedName`, `kind`, `file`, `type`, `package`, `language`, `startLine`, `endLine`, `loc`, `externalCalls` |
| `Type` | `repo`, `id` = `path#qualifiedName` | `name`, `qualifiedName`, `kind`, `file`, `package`, `language`, `startLine`, `endLine` |

`repo` is always the `id` of the `Repo`. `Package.language` is the ecosystem: `javascript` includes TypeScript, and `c` includes C++.

| Relationship | Properties |
|---|---|
| `IMPORTS` | `raw` (as written), `line`, `kind`, `count`, `typeOnly`, `ambiguous` |
| `USES` | `count` |
| `DEPENDS_ON` | `weight` (imports), `files` |
| `DECLARES` | `manifest`, `scope`, `version` |
| `CALLS` | `count`, `line`, `confidence` (`exact`, `import`, `name`), `candidates` |

### Queries to start from

Paste these into the Cypher console, where `$repo` is the repo that is open. The names in some of them fit the repo given in the comment. In the Neo4j Browser at <http://localhost:7474> (user `neo4j`, password `langspider-dev`) set it first, for example with `:param repo => 'cobra-c1f8de6eb8'`; `MATCH (r:Repo) RETURN r.id` lists the ids.

The files that are imported most:

```cypher
MATCH (f:File {repo: $repo})<-[:IMPORTS]-(importer:File)
RETURN f, count(importer) AS importedBy
ORDER BY importedBy DESC
LIMIT 10
```

Packages that depend on each other in a circle of up to four:

```cypher
MATCH p = (a:Package {repo: $repo})-[:DEPENDS_ON]->{1,3}(b:Package)-[:DEPENDS_ON]->(a)
WHERE a.name < b.name
RETURN p
LIMIT 25
```

Who reaches a function in up to three calls, by distance, without guesses:

```cypher
// cobra
MATCH (f:Function {repo: $repo, qualifiedName: 'Command.ExecuteC'})
MATCH p = SHORTEST 1 (caller:Function)-[c:CALLS WHERE c.confidence <> 'name']->{1,3}(f)
WHERE caller <> f
RETURN length(p) AS distance, count(caller) AS callers, collect(caller.qualifiedName)[..3] AS some
ORDER BY distance
```

The shortest way from one file to another:

```cypher
// redis
MATCH p = SHORTEST 1
  (:File {repo: $repo, path: 'src/server.c'})-[:IMPORTS]->+(:File {repo: $repo, path: 'src/sds.h'})
RETURN p
```

Imports between languages:

```cypher
MATCH (a:File {repo: $repo})-[:IMPORTS]->(b:File)
WHERE a.language <> b.language
RETURN a.language AS from, b.language AS to, count(*) AS imports
ORDER BY imports DESC
```

Several kinds of nodes in one picture, here class hierarchies with their files and packages:

```cypher
// leveldb
MATCH p = (:Package)-[:CONTAINS]->(:File)-[:DEFINES]->
  (t:Type {repo: $repo})-[:EXTENDS]->(base:Type)
WHERE base.name IN ['Iterator', 'FilterPolicy', 'Comparator']
RETURN p
```

## Ask

Two providers can answer. Choose one in the Ask tab, or set the default with `LANGSPIDER_ASK_PROVIDER`:

- `claude-cli` (default) runs the installed [Claude Code](https://claude.com/claude-code) command, `claude -p`, with your login and with all its tools turned off.
- `anthropic-api` calls the Anthropic API with the key in `ANTHROPIC_API_KEY`. It has only been tested against a mock server so far, not against the real API.

**What is sent.** Both send Anthropic the conversation, the graph schema, facts about the repo, and result rows, such as names of files and functions. Source code is not sent. The Claude CLI itself adds details of your account and system, such as your e-mail address and working directory. If you turn off *Summarise results in words*, result rows are not sent for a summary. Nothing is sent unless you ask a question; the rest of LangSpider needs no model.

**What is run.** A generated query passes the same check as one in the console and runs in the same read-only way. Answers can still be wrong: the query is always there to be read, and a click opens it in the console.

## Configuration

All settings are environment variables.

| Variable | Default | Meaning |
|---|---|---|
| `NEO4J_URI` | `bolt://localhost:7687` | address of the database |
| `NEO4J_USER` | `neo4j` | its user |
| `NEO4J_PASSWORD` | `langspider-dev` | its password, as in `docker-compose.yml` |
| `LANGSPIDER_ADDR` | `127.0.0.1:8080` | address to listen on |
| `LANGSPIDER_ALLOWED_HOSTS` | none | more host names under which browsers may reach the server, separated by commas |
| `LANGSPIDER_DATA` | `langspider` in the user's cache directory, on Linux `~/.cache/langspider` | clones of remote repos |
| `LANGSPIDER_QUERY_TIMEOUT` | `10s` | longest time for a query of the console |
| `LANGSPIDER_ASK_PROVIDER` | `claude-cli` | `claude-cli` or `anthropic-api` |
| `LANGSPIDER_ASK_MODEL` | what the CLI is set to, or `claude-sonnet-5-6` with the API | model for Ask |
| `LANGSPIDER_ASK_TIMEOUT` | `120s` | longest time for an answer of the model |
| `ANTHROPIC_API_KEY` | none | key for `anthropic-api` |

## Security

LangSpider is a tool for your own machine. **It has no login, so do not expose it to a network.** Whoever reaches it can read the graphs, analyse any directory that the server can read, delete repos from the database, and use your Claude login.

- The server listens on 127.0.0.1, refuses requests for other host names (DNS rebinding), and refuses changes that come from other websites.
- Queries from the console and from the model pass a check that allows only reading clauses and a list of procedures. They then run in a read transaction with a time limit, and at most 1,000 rows are returned.
- The Neo4j container is a second barrier: it is reachable from this machine only, file import is off, and it loads only the procedures on that list. `LOAD CSV` from web addresses is blocked by `internal.dbms.cypher_ip_blocklist`. That is an internal setting of Neo4j, so check that it still works when you upgrade.
- The password in `docker-compose.yml` is a public default.

## How it works

1. **Open.** Clone the URL, or read the local directory.
2. **List.** Take the files that git does not ignore, without `vendor`, `node_modules`, `dist` and files over 1 MiB.
3. **Parse.** tree-sitter turns each file into imports, definitions and calls, in parallel.
4. **Resolve imports** to files of the repo or to external packages, by the rules of each language.
5. **Build packages** from the files, their imports and the manifests.
6. **Resolve calls** to functions, each with a confidence.
7. **Write** everything to Neo4j, replacing what was there for this repo.
8. **Show.** A Go server reads the graph and serves a React app, in which Sigma.js draws with WebGL.

Longest chains, cycles and layers are computed in Go, as Cypher is not made for them.

| Path | What is there |
|---|---|
| `cmd/langspider` | the program: `serve` and `ingest` |
| `internal/repo`, `internal/ingest` | cloning, listing files, and the pipeline |
| `internal/lang`, `internal/extract` | grammars, and facts from syntax trees |
| `internal/resolve` | imports and calls |
| `internal/manifest`, `internal/packages` | manifests and the package model |
| `internal/graph` | schema, writing and reading in Neo4j |
| `internal/questions`, `internal/algo` | built-in questions and their algorithms |
| `internal/cypher`, `internal/ask` | the check of queries, and questions in plain language |
| `internal/api` | HTTP API, and the embedded UI |
| `web` | the UI: React, TypeScript, Vite, Sigma.js, graphology, CodeMirror |

## Accuracy and limits

LangSpider reads syntax. It does not compile anything and has no type checker, which is why it works on code that does not build, and why some links are missing or uncertain.

What has been measured, by scripts and by reading samples during development, not by an independent party:

- File dependencies agreed with the TypeScript compiler on three repos and with a separate Go resolver on three others. On one C# project, over 99% agreed with Roslyn.
- Of the calls that Go's own type checker finds within a repo, 99.3 to 99.8% were found. For the other languages this has not been measured.
- In samples of 25 calls per class and language, all *certain* and *likely* ones were right. Of the *guesses*, 18 (C#) to 25 (TypeScript, Python) were.

Known gaps:

- **Calls.** Overloads in C++ and C# are not told apart by argument types. A call through an interface with more than three implementations gives no link. Reflection and callbacks that a framework calls are not seen, and neither is code that macros generate.
- **Go.** Build tags are ignored, so files for all platforms count. `replace` directives are not followed.
- **JavaScript and TypeScript.** Dynamic imports with computed paths, `imports` in `package.json` and aliases that only a bundler knows are not resolved. Results for minified code are unreliable.
- **Python.** `importlib` is ignored.
- **PHP.** If several directories have a class of the same name, the nearest one is taken.
- **C and C++.** `-I` flags in Makefiles and includes through macros are not read. If several headers fit, the nearest one is taken and marked `ambiguous`.
- **C#.** A type that is only reached through a member or `var` gives no file link.
- **Syntax errors.** tree-sitter continues after code that it cannot parse, but can lose definitions there. Heavy use of macros causes this: it reports errors in 196 of the 909 files of redis. The dialog shows the number after each analysis.
- **Submodules** are skipped.

Time to analyse public repos, including the clone, on a 16-core laptop with Neo4j on the same machine (one run each):

| Repo | Files | File links | Functions | Seconds |
|---|---:|---:|---:|---:|
| [cobra](https://github.com/spf13/cobra) (Go) | 36 | 159 | 596 | 2.9 |
| [zustand](https://github.com/pmndrs/zustand) (TypeScript) | 52 | 67 | 395 | 1.5 |
| [hono](https://github.com/honojs/hono) (TypeScript) | 429 | 1,098 | 2,171 | 7.5 |
| [zlib](https://github.com/madler/zlib) (C) | 88 | 113 | 780 | 1.9 |
| [leveldb](https://github.com/google/leveldb) (C++) | 133 | 499 | 1,668 | 1.3 |
| [fmt](https://github.com/fmtlib/fmt) (C++) | 81 | 172 | 4,701 | 1.7 |
| [redis](https://github.com/redis/redis) (C) | 909 | 1,991 | 13,240 | 4.6 |

The canvas is meant for a GPU. With software rendering, graphs of thousands of nodes are slow to move.

## Development

```
make help     list the targets
make up       start Neo4j and LangSpider in the background; the UI is then at http://localhost:8080
make start    the same as make up
make down     stop LangSpider and Neo4j; the data stays in a Docker volume
make stop     the same as make down
make db       start only Neo4j in Docker and wait until it is ready
make dev      run the API on 127.0.0.1:8080 and the UI with live reload on http://localhost:5173
make build    build the UI and bin/langspider, which contains it
make test     run the Go tests
```

Tests that need Neo4j use the database at `NEO4J_URI` with repos of their own, which they delete afterwards. Without a database they are skipped. The UI has no automated tests.

To add a language:

1. Implement `Language` in `internal/lang` (extensions, grammar, and how syntax nodes become imports, definitions and calls) and add it to `all` in `lang.go`.
2. Add a resolver for its imports in `internal/resolve` and enter it in `byLanguage` in `resolve.go`; the rules for calls are in the `calls_*.go` files.
3. Say what a package is in `internal/packages`, and add a parser to `internal/manifest` if the language has manifests.
4. Add a small project to `testdata`, and one with calls to `testdata/calls`, with the expected results in the tests.
5. Give it a name in `web/src/format.ts` and a colour in `web/src/graph/grouping.ts`.
