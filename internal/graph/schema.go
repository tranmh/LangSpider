package graph

import (
	"context"
	"fmt"

	"github.com/neo4j/neo4j-go-driver/v6/neo4j"
)

// Node identity.
//
// Nodes are identified by natural keys, enforced with composite uniqueness
// constraints (available in Community; NODE KEY and existence constraints are
// Enterprise only):
//
//	Repo      id
//	File      repo, path            path is repo-relative with forward slashes
//	Package   repo, name, language
//	Function  repo, id              id is "<path>#<qualifiedName>@<line>:<col>" of the definition
//	Type      repo, id              id is "<path>#<qualifiedName>", path being the defining file
//
// In C++ the qualifiedName in an id has the namespace in front, and in C# an id
// of a generic type ends in "`<n>", its number of type parameters. The calls
// that a file makes outside of any function belong to a Function of kind
// "module" with the qualifiedName "<module>", which only exists if there are any.
//
// Package.language is the ecosystem (lang.Ecosystem): "javascript" also for
// TypeScript and "c" also for C++. Which name a package has is described in
// internal/packages.
//
// A type reopened across files (C# partial classes, C++ namespaces) is a single
// node: its id uses the first defining file in path order.
//
// Relationships between these, besides the ones between files and packages:
//
//	(File)-[:DEFINES]->(Function|Type)
//	(Type)-[:HAS_METHOD]->(Function)
//	(Type)-[:EXTENDS|IMPLEMENTS]->(Type)
//	(Function)-[:CALLS {count, line, confidence, candidates}]->(Function)
//
// There is one CALLS per caller and callee: count is the number of call sites and
// line the first of them. confidence is a resolve.Confidence. With candidates
// above one a call site reaches one of so many functions, and each has an edge.
// The call sites that lead nowhere are counted: those that call something from
// outside of the repo in Function.externalCalls, and all of a file, by outcome,
// in the File.calls* properties.
//
// Function.package and Type.package are names of internal packages; their
// ecosystem follows from language.
//
// repo is always Repo.id. A uniqueness constraint ignores nodes that lack one
// of its properties, so writers must set every key property.
//
// A composite index is only used when the query has a predicate on all of its
// properties, hence the separate indexes on repo.
var schema = []string{
	// Type was once keyed by (repo, qualifiedName); drop that from older databases.
	`DROP CONSTRAINT type_key IF EXISTS`,

	`CREATE CONSTRAINT repo_id IF NOT EXISTS FOR (n:Repo) REQUIRE n.id IS UNIQUE`,
	`CREATE CONSTRAINT file_key IF NOT EXISTS FOR (n:File) REQUIRE (n.repo, n.path) IS UNIQUE`,
	`CREATE CONSTRAINT package_key IF NOT EXISTS FOR (n:Package) REQUIRE (n.repo, n.name, n.language) IS UNIQUE`,
	`CREATE CONSTRAINT function_key IF NOT EXISTS FOR (n:Function) REQUIRE (n.repo, n.id) IS UNIQUE`,
	`CREATE CONSTRAINT type_id_key IF NOT EXISTS FOR (n:Type) REQUIRE (n.repo, n.id) IS UNIQUE`,

	`CREATE INDEX file_repo IF NOT EXISTS FOR (n:File) ON (n.repo)`,
	`CREATE INDEX package_repo IF NOT EXISTS FOR (n:Package) ON (n.repo)`,
	`CREATE INDEX function_repo IF NOT EXISTS FOR (n:Function) ON (n.repo)`,
	`CREATE INDEX type_repo IF NOT EXISTS FOR (n:Type) ON (n.repo)`,

	`CREATE INDEX function_file IF NOT EXISTS FOR (n:Function) ON (n.repo, n.file)`,
	`CREATE INDEX function_package IF NOT EXISTS FOR (n:Function) ON (n.repo, n.package)`,
	`CREATE INDEX type_file IF NOT EXISTS FOR (n:Type) ON (n.repo, n.file)`,

	`CREATE INDEX repo_name IF NOT EXISTS FOR (n:Repo) ON (n.name)`,
	`CREATE INDEX package_name IF NOT EXISTS FOR (n:Package) ON (n.name)`,
	`CREATE INDEX function_name IF NOT EXISTS FOR (n:Function) ON (n.name)`,
	`CREATE INDEX type_name IF NOT EXISTS FOR (n:Type) ON (n.name)`,
	`CREATE INDEX type_qualified_name IF NOT EXISTS FOR (n:Type) ON (n.qualifiedName)`,
}

// EnsureSchema creates all constraints and indexes and waits until they are
// online. It is idempotent.
func (c *Client) EnsureSchema(ctx context.Context) error {
	for _, stmt := range append(schema[:len(schema):len(schema)], `CALL db.awaitIndexes(60)`) {
		if _, err := neo4j.ExecuteQuery(ctx, c.driver, stmt, nil, neo4j.EagerResultTransformer); err != nil {
			return fmt.Errorf("ensure schema: %s: %w", stmt, err)
		}
	}
	return nil
}
