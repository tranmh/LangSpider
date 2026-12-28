# Progress

Plan: [PLAN.md](PLAN.md). Each step is coded by Opus, reviewed by Fable, fixed by Opus, then committed.

Status values: pending, coding, in review, fixing, done.

| # | Step | Status | Commit | Notes |
|---|------|--------|--------|-------|
| 1 | Scaffolding: Go module, docker-compose (Neo4j), Makefile, schema, health endpoint, Vite shell | done | 78e54ba | neo4j-go-driver v6, Neo4j 5.26 community + APOC, React 19 / Vite 8 |
| 2 | Repo walk + tree-sitter extraction for Go and TS/JS; files graph end to end | done | 55fc828 | go-tree-sitter 0.25; edges match the TypeScript compiler on 3 repos and an independent Go resolver on 3 repos | |
| 3 | UI shell with Sigma canvas on the files view | done | 6947bb8 | sigma 4.1, graphology 0.26; ~60 fps on 2,000 nodes with a GPU (agent-measured) | |
| 4 | Remaining languages (Python, PHP, C, C++, C#), manifests, package graph | done | 52c3f56 | all 8 languages ingest; package graph + Packages view; checked against ast, Roslyn, gcc -MM, go list (agent-run) | |
| 5 | Call graph extraction/resolution for all languages; calls view | done | 81ddecf | 229k call edges across 17 repos; Go recall 99.3–99.8% vs a go/types oracle (agent-run) | |
| 6 | Built-in questions + Cypher console | done | 414323f | 13 questions, each under 0.7s on the largest repos (agent-measured); read-only console with query guard | |
| 7 | Ask: natural language to Cypher (claude CLI default, Anthropic API alternative) | done | 5ca8ed7 | `claude -p` default with tools off; API provider tested against a mock server only (no key available) | |
| 8 | Polish: filters, layouts, README with embedded screenshots | coding | | screenshots from public repos only (redis, hono, leveldb, fmt, cobra), stored in docs/screenshots/ |

## Log

- 2026-12-28: plan approved; step 1 handed to Opus.
- 2026-12-28: step 1 reviewed. Findings fixed: server now listens on 127.0.0.1:8080 by default (was all interfaces); Type nodes keyed by `(repo, id)` instead of `(repo, qualifiedName)` to avoid collisions across files/languages. Accepted as is: `/api/health` always returns 200 with state in the body; no automated schema test yet.
- 2026-12-28: step 1 committed (78e54ba); step 2 handed to Opus.
- 2026-12-28: step 2 reviewed, no findings to fix. Ingested 9 repos (local ~/work repos read-only, plus cobra, zustand, hono by URL); largest is openpairing2 with 4660 files / 16414 edges in 1.5s. Re-ingest gives identical counts.
  - Decisions: `build/` dirs are skipped only outside git work trees (tracked `build/` often holds scripts); cross-origin POST/DELETE are rejected (no login); a Go import links to every non-test file of the imported package, so Go file graphs are dense by design (the package view in step 4 is the readable one).
  - Known gaps: TS grammar reports syntax errors on some newer syntax (imports survive; may cost definitions/calls in step 5); `declare module "../x"`, package.json `imports` (`#x`), bundler-only aliases, Go build tags and `replace` directives are not resolved; git submodules are skipped; the one-ingest-per-repo lock is per process.
  - Carry forward: add a Host-header check (DNS rebinding) before the Cypher console and `claude -p` land (steps 6/7).
- 2026-12-28: step 2 committed (55fc828); step 3 handed to Opus.
- 2026-12-28: for step 4, C and C++ are tested on public repos cloned by URL (planned: zlib and redis for C, leveldb and fmt for C++), since the local repos have only a few C/C++ files.
- 2026-12-28: step 3 reviewed from screenshots and a rebuild. Three findings sent back and fixed: directory colouring left hubs in a grey "Other" group (aqaa 38% of files, now 9%; ranking now uses file share plus import share, `/stats` directories gained `importedBy`); labels overlapped (the scene now places labels itself with collision checks); double-click expand verified with real double-clicks (2,000 → 2,122 files on openpairing2).
  - Added API: `GET /api/repos/{id}/neighbors`, `GET /api/repos/{id}/stats`; `/graph?lang=` takes a comma-separated list.
  - Known weak spots: "(rest)" directory groups are broad; software rendering (no GPU) is choppy on the big graphs; no frontend unit tests; JS bundle is 762 kB.
- 2026-12-28: step 3 committed (6947bb8); step 4 handed to Opus.
- 2026-12-28: step 4 reviewed (rebuild, tests, Cypher audit, database spot-checks, screenshots); no blocking findings.
  - Test runs: laststation, rook-n-roll (Python), plm_ai (C#, 1758 files / 12032 edges), portal64 (PHP, 2388 files), zlib, redis (C), leveldb, fmt (C++). Go/TS edge counts unchanged (aqaa 21492, openpairing2 16414).
  - Package model (see `internal/packages/packages.go`): Go import path; Python dotted package; PHP first namespace in file; C# namespace of first type; JS/TS workspace name + directory, else directory; C/C++ directory. Stored `language` is the ecosystem (`javascript` covers JS+TS, `c` covers C+C++).
  - C# file edges come from referenced type names (no file-level imports in C#): agent's Roslyn comparison on plm_ai shared 11904 of 11924 edges.
  - Known gaps: PHP — same class name in several site dirs resolves to the nearest (marked ambiguous), 14% of portal64 imports unresolved (include paths not in the repo); C/C++ — Makefile `-I` flags and macro includes not read, some externals named after a header; C# — types reached only through members or `var` give no edge; Python — `importlib` ignored.
  - Checked: plm_ai shows its submodule as modified; its reflog shows that commit was checked out on 2026-12-22, so it predates this work.
  - For step 8: lists in the stats panel show full Go import paths while canvas labels strip the common prefix; repos ingested before step 4 (hono, GlowGrid, cobra, …) have no packages until re-ingested — add a re-analyse action.
- 2026-12-28: step 4 committed (52c3f56); step 5 handed to Opus.
- 2026-12-28: user asked for a README.md at the end with embedded screenshots showing what LangSpider can do. Planned for step 8; screenshots will be taken from public repos only so no private project names or paths end up in the repo.
- 2026-12-28: step 5 reviewed (rebuild, tests, database spot-checks on cobra, screenshots); no blocking findings.
  - Confidence levels: `exact` / `import` / `name`, shown in the UI as certain / likely / guess; the default hides guesses. A guess needs ≤ 3 candidates; names defined more than 8 times in an ecosystem are dropped; calls into external code are counted, not drawn.
  - Agent-measured precision (seeded samples of 25 edges per class, judged by the agent reading source): exact and import 25/25 in every language sampled; guesses 18/25 (C#) to 25/25 (TypeScript, Python). Recall is only measured for Go.
  - Largest ingests: plm_ai 24k functions in 5.3s, openpairing2 18.7k functions in 4.7s, redis 13k functions in 4.7s.
  - Known gaps: C# and C++ overloads are not distinguished by argument type; interfaces with more than 3 implementers give no edge; minified JS is unreliable; tree-sitter parse errors can lose definitions (worst: redis 196 files, openpairing2 161).
  - Added API: `view=calls` on `/graph`, function ids on `/neighbors` (depth ≤ 5) and `/details`, `GET /api/repos/{id}/search`.
  - For step 8: in dense focus columns some labels run into the next column; saved focus links break when code moves (ids contain line:col).
- 2026-12-28: step 5 committed (81ddecf); step 6 handed to Opus.
- 2026-12-28: step 6 reviewed (rebuild, tests, line-by-line read of the Cypher guard and Host check, screenshots); no blocking findings.
  - Security: queries run through `graph.Client.RunReadOnly` — a tokenising guard (`internal/cypher`) plus a READ transaction with a 10s server-side timeout, 1000-row and 8 MiB caps. Neo4j itself refused 19 of 19 write/schema/APOC-write queries with the guard bypassed (agent test). `LOAD CSV` is NOT refused by READ mode, so only the guard stops it; procedures and namespaced functions are allow-listed. Requests with a foreign Host header get 403 (`LANGSPIDER_ALLOWED_HOSTS` to add names).
  - Questions: dependencies, dependents, longest-chain, profile, fan, cycles, shortest-path, common, orphans, entry-points, external-packages, cross-language, hotspots. Graph algorithms (SCC, layering, longest chain) run in Go (`internal/algo`); each answer links to equivalent Cypher where one exists.
  - Verified on cobra against an independent script (agent-run): per-level breadth of `Command.ExecuteC` (17/52/31 down, 4/10/196 up), longest chain of 15 steps, cycles, 60 shortest paths.
  - Remaining risks: one huge record is decoded before the size cap applies; a pathological regex may outlive the timeout. Carry forward to step 7: harden docker-compose (disable CSV file import, restrict procedures) as defence in depth.
  - No automated frontend tests; initial JS is 813 kB (225 kB gzip), the Cypher editor loads on demand.
- 2026-12-28: step 6 committed (414323f); step 7 handed to Opus.
- 2026-12-29: step 7 reviewed (rebuild, tests, one real question through the built server via `claude -p`, Host check). Four findings sent back and fixed:
  - the model can now answer with a built-in question (`{builtin: {id, params}}`) for things Cypher cannot do (longest chain, long cycles, layering);
  - summary counts come from server-side facts, and a summary stating a number not found in the data is dropped;
  - a bare name matching several nodes (e.g. `dict.h` in redis) returns a clarify with clickable candidates;
  - Anthropic API default model is `claude-sonnet-5-6` as planned (the agent had set Opus), plain Messages API, no beta options.
  - Evaluation with the real CLI (agent-run): 40 questions on 5 repos; valid Cypher after at most one retry 37/37; ground truth matched 38/40 before the fixes, and the two failures pass after them (the other 38 were not re-run with the final prompt). Median latency 8.5s.
  - CLI provider: `claude --print --tools "" --strict-mcp-config --setting-sources "" …`, prompt on stdin, empty temp working directory, allow-listed environment, 120s timeout. The CLI picks the model unless `LANGSPIDER_ASK_MODEL` is set (seen: Haiku in the agent's runs, Opus in mine). The CLI itself adds account e-mail, working directory and OS details to requests; the UI privacy note says so.
  - Not verified: the Anthropic API provider against the real API (no `ANTHROPIC_API_KEY` here).
  - Database hardening in docker-compose: CSV/file import off, `LOAD CSV` addresses blocked via `internal.dbms.cypher_ip_blocklist` (internal setting — re-check on Neo4j upgrades), procedure allow-list equal to the guard's. Container recreated, data intact (17 repos).
- 2026-12-29: step 7 committed (5ca8ed7); step 8 handed to Opus.
- 2026-12-29: step 8 reviewed (rebuild, tests, gofmt, full read of README.md, scan for private names, 4 of the 11 images viewed at full size; all images were taken from a temporary database holding only public repos, per the agent). No findings to fix.
  - Polish: shortened package names in lists; Re-analyse action; call focus columns sized to labels; moved functions are found by `path#qualifiedName` so old links keep working; clear message within 3s when Neo4j is down; error boundary; favicon and tab title; reduced motion; `langspider help` with all 11 environment variables; `make help`.
  - Bundle: main JS chunk 814 kB → 387 kB (111 kB gzip), canvas in a parallel 429 kB chunk; total for the first graph is about the same.
  - Fresh-copy check (agent-run): `make up`, `make build`, `serve`, CLI ingest of cobra and UI ingest of zustand worked from a clean copy against its own empty Neo4j.
  - Not done: an Ask screenshot answered through a built-in question (the retake would have exceeded the limit on real model calls).
  - Open after step 8: no automated frontend tests; Anthropic API provider never run against the real API; call recall measured for Go only; some label overlaps remain in "Most connected" on redis and in chain pictures.
- 2026-12-29: step 8 committed (23e4402). All eight steps done.
