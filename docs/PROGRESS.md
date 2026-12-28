# Progress

Plan: [PLAN.md](PLAN.md). Each step is coded by Opus, reviewed by Fable, fixed by Opus, then committed.

Status values: pending, coding, in review, fixing, done.

| # | Step | Status | Commit | Notes |
|---|------|--------|--------|-------|
| 1 | Scaffolding: Go module, docker-compose (Neo4j), Makefile, schema, health endpoint, Vite shell | done | (see log) | neo4j-go-driver v6, Neo4j 5.26 community + APOC, React 19 / Vite 8 |
| 2 | Repo walk + tree-sitter extraction for Go and TS/JS; files graph end to end | pending | | |
| 3 | UI shell with Sigma canvas on the files view | pending | | |
| 4 | Remaining languages (Python, PHP, C, C++, C#), manifests, package graph | pending | | |
| 5 | Call graph extraction/resolution for all languages; calls view | pending | | |
| 6 | Built-in questions + Cypher console | pending | | |
| 7 | Ask: natural language to Cypher (claude CLI default, Anthropic API alternative) | pending | | |
| 8 | Polish: filters, layouts, README | pending | | |

## Log

- 2026-12-28: plan approved; step 1 handed to Opus.
- 2026-12-28: step 1 reviewed. Findings fixed: server now listens on 127.0.0.1:8080 by default (was all interfaces); Type nodes keyed by `(repo, id)` instead of `(repo, qualifiedName)` to avoid collisions across files/languages. Accepted as is: `/api/health` always returns 200 with state in the body; no automated schema test yet.
