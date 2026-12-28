package graph

import (
	"context"
	"fmt"
	"time"

	"github.com/neo4j/neo4j-go-driver/v6/neo4j"
)

// Repo is an ingested repository.
type Repo struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	URL    string `json:"url"` // clone URL or absolute local path; valid as ingest source
	Commit string `json:"commit"`
	// IngestedAt is nil while the graph is being written, and stays nil if
	// that was interrupted.
	IngestedAt *time.Time `json:"ingestedAt"`
	Files      int        `json:"files"`
}

type File struct {
	Path     string
	Language string
	LOC      int
	Package  PackageKey // the internal package that contains the file; may be empty
	Calls    CallCounts
}

// CallCounts counts call sites by how they were resolved.
type CallCounts struct {
	Exact      int `json:"exact"`
	Import     int `json:"import"`
	Name       int `json:"name"`
	External   int `json:"external"`   // calls of something outside of the repo
	Unresolved int `json:"unresolved"` // the repo has functions of the name, but which one is meant is unknown
}

// Symbol is what functions and types have in common.
type Symbol struct {
	ID                 string // see schema
	Name               string
	QualifiedName      string
	Kind               string // a lang.DefinitionKind, or resolve.ModuleKind
	File               string
	Package            string // name of the internal package
	Language           string
	StartLine, EndLine int
}

type Function struct {
	Symbol
	Type          string // id of the type it is a method of, or empty
	LOC           int
	ExternalCalls int
}

type Type struct{ Symbol }

// Inheritance is an EXTENDS or IMPLEMENTS relationship between types.
type Inheritance struct {
	From, To   string
	Implements bool
}

// Call is a CALLS relationship, unique per Caller and Callee.
type Call struct {
	Caller, Callee string
	Count          int // call sites
	Line           int // of the first one
	Confidence     string
	Candidates     int
}

// PackageKey identifies a package within a repo.
type PackageKey struct {
	Language string // see lang.Ecosystem
	Name     string
}

// Package is a package of the repo (internal) or one that it uses (external).
type Package struct {
	PackageKey
	External bool
	Builtin  bool
	Version  string
	Files    int
	LOC      int
}

// PackageUse is a USES relationship from a file to an external package.
type PackageUse struct {
	Path    string
	Package PackageKey
	Count   int // number of imports
}

// PackageDependency is a DEPENDS_ON relationship.
type PackageDependency struct {
	From, To PackageKey
	Weight   int // number of imports
	Files    int // distinct importing files
}

// PackageDeclaration is a DECLARES relationship, unique per package, manifest
// and scope.
type PackageDeclaration struct {
	Package                  PackageKey
	Version, Scope, Manifest string
}

// FileImport is an IMPORTS relationship, unique per Source and Target path.
type FileImport struct {
	Source, Target string
	Raw            string
	Line           int
	Kind           string
	Count          int
	TypeOnly       bool
	Ambiguous      bool // several files fit, and Target is the most likely one
}

// Snapshot is the complete graph of one repo.
type Snapshot struct {
	Repo         Repo
	Files        []File
	Imports      []FileImport
	Packages     []Package
	Uses         []PackageUse
	Dependencies []PackageDependency
	Declarations []PackageDeclaration
	Functions    []Function
	Types        []Type
	Inheritances []Inheritance
	Calls        []Call
}

// Rows returns the number of rows that ReplaceRepo reports as progress.
func (s *Snapshot) Rows() int {
	return len(s.Files) + len(s.Imports) + len(s.Packages) + len(s.Uses) + len(s.Dependencies) + len(s.Declarations) +
		len(s.Functions) + len(s.Types) + len(s.Inheritances) + len(s.Calls)
}

const (
	writeBatch  = 5000 // rows per transaction
	deleteBatch = 500  // nodes per transaction, each with all its relationships
)

// ReplaceRepo deletes the repo's subgraph and writes the snapshot. It uses many
// transactions, so readers can see a partial graph; see Repo.IngestedAt.
// progress, if not nil, is called with the number of rows written.
func (c *Client) ReplaceRepo(ctx context.Context, s Snapshot, progress func(done, total int)) error {
	if _, err := c.DeleteRepo(ctx, s.Repo.ID); err != nil {
		return err
	}
	if err := c.write(ctx, `MERGE (r:Repo {id: $id}) SET r.name = $name, r.url = $url, r.commit = $commit`,
		map[string]any{"id": s.Repo.ID, "name": s.Repo.Name, "url": s.Repo.URL, "commit": s.Repo.Commit}); err != nil {
		return fmt.Errorf("write repo: %w", err)
	}

	type row = map[string]any
	packages := rowsOf(s.Packages, func(p Package) row {
		kind := "internal"
		if p.External {
			kind = "external"
		}
		return row{"name": p.Name, "language": p.Language, "props": row{
			"kind": kind, "builtin": p.Builtin, "version": p.Version, "files": p.Files, "loc": p.LOC,
		}}
	})
	files := rowsOf(s.Files, func(f File) row {
		return row{"path": f.Path, "language": f.Language, "loc": f.LOC, "package": f.Package.Name, "packageLanguage": f.Package.Language, "calls": row{
			"callsExact": f.Calls.Exact, "callsImport": f.Calls.Import, "callsName": f.Calls.Name,
			"callsExternal": f.Calls.External, "callsUnresolved": f.Calls.Unresolved,
		}}
	})
	imports := rowsOf(s.Imports, func(e FileImport) row {
		return row{"source": e.Source, "target": e.Target, "props": row{
			"raw": e.Raw, "line": e.Line, "kind": e.Kind, "count": e.Count, "typeOnly": e.TypeOnly, "ambiguous": e.Ambiguous,
		}}
	})
	uses := rowsOf(s.Uses, func(u PackageUse) row {
		return row{"path": u.Path, "name": u.Package.Name, "language": u.Package.Language, "count": u.Count}
	})
	dependencies := rowsOf(s.Dependencies, func(d PackageDependency) row {
		return row{"from": d.From.Name, "fromLanguage": d.From.Language, "to": d.To.Name, "toLanguage": d.To.Language,
			"props": row{"weight": d.Weight, "files": d.Files}}
	})
	declarations := rowsOf(s.Declarations, func(d PackageDeclaration) row {
		return row{"name": d.Package.Name, "language": d.Package.Language, "version": d.Version, "scope": d.Scope, "manifest": d.Manifest}
	})
	symbol := func(s Symbol) row {
		return row{"name": s.Name, "qualifiedName": s.QualifiedName, "kind": s.Kind, "file": s.File, "package": s.Package,
			"language": s.Language, "startLine": s.StartLine, "endLine": s.EndLine}
	}
	types := rowsOf(s.Types, func(t Type) row {
		return row{"id": t.ID, "file": t.File, "props": symbol(t.Symbol)}
	})
	functions := rowsOf(s.Functions, func(f Function) row {
		props := symbol(f.Symbol)
		props["type"], props["loc"], props["externalCalls"] = f.Type, f.LOC, f.ExternalCalls
		return row{"id": f.ID, "file": f.File, "type": f.Type, "props": props}
	})
	var extends, implements []row
	for _, i := range s.Inheritances {
		if r := (row{"from": i.From, "to": i.To}); i.Implements {
			implements = append(implements, r)
		} else {
			extends = append(extends, r)
		}
	}
	calls := rowsOf(s.Calls, func(e Call) row {
		return row{"caller": e.Caller, "callee": e.Callee, "props": row{
			"count": e.Count, "line": e.Line, "confidence": e.Confidence, "candidates": e.Candidates,
		}}
	})

	done, total := 0, s.Rows()
	// MERGE rather than CREATE: the driver may retry a transaction that did commit.
	for _, step := range []struct {
		name, query string
		rows        []row
	}{
		{"packages", `
			UNWIND $rows AS row
			MERGE (p:Package {repo: $repo, name: row.name, language: row.language})
			SET p += row.props`, packages},
		{"files", `
			MATCH (r:Repo {id: $repo})
			UNWIND $rows AS row
			MERGE (f:File {repo: $repo, path: row.path})
			SET f.language = row.language, f.loc = row.loc, f.package = row.package, f += row.calls
			MERGE (r)-[:CONTAINS]->(f)
			WITH f, row
			MATCH (p:Package {repo: $repo, name: row.package, language: row.packageLanguage})
			MERGE (p)-[:CONTAINS]->(f)`, files},
		{"imports", `
			UNWIND $rows AS row
			MATCH (a:File {repo: $repo, path: row.source})
			MATCH (b:File {repo: $repo, path: row.target})
			MERGE (a)-[e:IMPORTS]->(b)
			SET e = row.props`, imports},
		{"package uses", `
			UNWIND $rows AS row
			MATCH (f:File {repo: $repo, path: row.path})
			MATCH (p:Package {repo: $repo, name: row.name, language: row.language})
			MERGE (f)-[u:USES]->(p)
			SET u.count = row.count`, uses},
		{"package dependencies", `
			UNWIND $rows AS row
			MATCH (a:Package {repo: $repo, name: row.from, language: row.fromLanguage})
			MATCH (b:Package {repo: $repo, name: row.to, language: row.toLanguage})
			MERGE (a)-[d:DEPENDS_ON]->(b)
			SET d = row.props`, dependencies},
		{"declared dependencies", `
			MATCH (r:Repo {id: $repo})
			UNWIND $rows AS row
			MATCH (p:Package {repo: $repo, name: row.name, language: row.language})
			MERGE (r)-[d:DECLARES {manifest: row.manifest, scope: row.scope}]->(p)
			SET d.version = row.version`, declarations},
		{"types", `
			UNWIND $rows AS row
			MATCH (f:File {repo: $repo, path: row.file})
			MERGE (t:Type {repo: $repo, id: row.id})
			SET t += row.props
			MERGE (f)-[:DEFINES]->(t)`, types},
		{"functions", `
			UNWIND $rows AS row
			MATCH (f:File {repo: $repo, path: row.file})
			MERGE (n:Function {repo: $repo, id: row.id})
			SET n += row.props
			MERGE (f)-[:DEFINES]->(n)
			WITH n, row
			MATCH (t:Type {repo: $repo, id: row.type})
			MERGE (t)-[:HAS_METHOD]->(n)`, functions},
		{"base types", `
			UNWIND $rows AS row
			MATCH (a:Type {repo: $repo, id: row.from})
			MATCH (b:Type {repo: $repo, id: row.to})
			MERGE (a)-[:EXTENDS]->(b)`, extends},
		{"implemented types", `
			UNWIND $rows AS row
			MATCH (a:Type {repo: $repo, id: row.from})
			MATCH (b:Type {repo: $repo, id: row.to})
			MERGE (a)-[:IMPLEMENTS]->(b)`, implements},
		{"calls", `
			UNWIND $rows AS row
			MATCH (a:Function {repo: $repo, id: row.caller})
			MATCH (b:Function {repo: $repo, id: row.callee})
			MERGE (a)-[e:CALLS]->(b)
			SET e = row.props`, calls},
	} {
		for start := 0; start < len(step.rows); start += writeBatch {
			batch := step.rows[start:min(start+writeBatch, len(step.rows))]
			if err := c.write(ctx, step.query, map[string]any{"repo": s.Repo.ID, "rows": batch}); err != nil {
				return fmt.Errorf("write %s: %w", step.name, err)
			}
			done += len(batch)
			if progress != nil {
				progress(done, total)
			}
		}
	}

	if err := c.write(ctx, `MATCH (r:Repo {id: $repo}) SET r.ingestedAt = $now`,
		map[string]any{"repo": s.Repo.ID, "now": time.Now().UTC()}); err != nil {
		return fmt.Errorf("finish repo: %w", err)
	}
	return nil
}

func rowsOf[T any](items []T, row func(T) map[string]any) []map[string]any {
	rows := make([]map[string]any, len(items))
	for i, item := range items {
		rows[i] = row(item)
	}
	return rows
}

// DeleteRepo removes a repo and everything that belongs to it, in batches. It
// reports whether the repo existed.
func (c *Client) DeleteRepo(ctx context.Context, id string) (bool, error) {
	// CALL ... IN TRANSACTIONS needs an auto-commit transaction, which
	// ExecuteQuery does not offer.
	session := c.driver.NewSession(ctx, neo4j.SessionConfig{})
	defer session.Close(ctx)
	for _, label := range []string{"Function", "Type", "File", "Package"} {
		query := fmt.Sprintf(`MATCH (n:%s {repo: $repo})
			CALL (n) { DETACH DELETE n } IN TRANSACTIONS OF %d ROWS`, label, deleteBatch)
		result, err := session.Run(ctx, query, map[string]any{"repo": id})
		if err == nil {
			_, err = result.Consume(ctx)
		}
		if err != nil {
			return false, fmt.Errorf("delete %s nodes of repo: %w", label, err)
		}
	}
	// The Repo goes last, so an interrupted delete can be repeated.
	result, err := neo4j.ExecuteQuery(ctx, c.driver, `MATCH (r:Repo {id: $repo}) DETACH DELETE r`,
		map[string]any{"repo": id}, neo4j.EagerResultTransformer)
	if err != nil {
		return false, fmt.Errorf("delete repo: %w", err)
	}
	return result.Summary.Counters().NodesDeleted() > 0, nil
}

func (c *Client) write(ctx context.Context, query string, params map[string]any) error {
	_, err := neo4j.ExecuteQuery(ctx, c.driver, query, params, neo4j.EagerResultTransformer)
	return err
}
