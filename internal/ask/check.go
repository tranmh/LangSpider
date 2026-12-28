package ask

import (
	"fmt"
	"slices"
	"strings"

	"langspider/internal/cypher"
	"langspider/internal/graph"
)

// unscoped says what is wrong with a query that does not mention $repo: it would
// return, and pass on to the model, what is in other repos.
func unscoped(query string) string {
	names, err := cypher.ReadNames(query)
	if err != nil || slices.Contains(names.Params, "repo") {
		return "" // the check of the query itself reports the error
	}
	return "The query does not use $repo, so it reads all repositories. Every pattern has to start from nodes with {repo: $repo}."
}

// unknownNames lists the labels, types and properties in a query that the schema
// does not have. Neo4j does not complain about them, but finds nothing.
func unknownNames(query string, schema *graph.Schema) []string {
	names, err := cypher.ReadNames(query)
	if err != nil {
		return nil
	}
	nodes, relationships := map[string]graph.SchemaEntry{}, map[string]graph.SchemaEntry{}
	for _, n := range schema.Nodes {
		nodes[n.Name] = n
	}
	for _, r := range schema.Relationships {
		relationships[r.Name] = r.SchemaEntry
	}
	var problems []string
	report := func(format string, args ...any) {
		if p := fmt.Sprintf(format, args...); !slices.Contains(problems, p) {
			problems = append(problems, p)
		}
	}
	entries := map[string][]graph.SchemaEntry{} // what a variable may be
	property := func(of []graph.SchemaEntry, name string) {
		var labels, known []string
		for _, e := range of {
			labels = append(labels, e.Name)
			for _, p := range e.Properties {
				if p.Name == name {
					return
				}
				known = append(known, p.Name)
			}
		}
		if len(known) == 0 {
			known = []string{"no properties"}
		}
		report("%s has no property %s; it has %s.", strings.Join(labels, " and "), name, strings.Join(known, ", "))
	}
	for _, p := range names.Patterns {
		all, what := nodes, "label"
		if p.Relationship {
			all, what = relationships, "relationship type"
		}
		var of []graph.SchemaEntry
		for _, name := range p.Names {
			if e, ok := all[name]; ok {
				of = append(of, e)
			} else {
				report("There is no %s %s.", what, name)
			}
		}
		if len(of) == 0 {
			continue
		}
		for _, key := range p.Keys {
			property(of, key)
		}
		if p.Variable != "" {
			entries[p.Variable] = append(entries[p.Variable], of...)
		}
	}
	for _, a := range names.Accesses {
		if of := entries[a.Variable]; len(of) > 0 {
			property(of, a.Property)
		}
	}
	return problems
}

// hollow reports whether a result may be the consequence of a wrong name: it has
// no rows, or a column without a value.
func hollow(r *graph.QueryResult) bool {
	if len(r.Rows) == 0 {
		return true
	}
	for i := range r.Columns {
		if !slices.ContainsFunc(r.Rows, func(row []any) bool { return row[i] != nil }) {
			return true
		}
	}
	return false
}
