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
}

// FileImport is an IMPORTS relationship, unique per Source and Target path.
type FileImport struct {
	Source, Target string
	Raw            string
	Line           int
	Kind           string
	Count          int
	TypeOnly       bool
}

// Snapshot is the complete graph of one repo.
type Snapshot struct {
	Repo    Repo
	Files   []File
	Imports []FileImport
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

	files := make([]map[string]any, len(s.Files))
	for i, f := range s.Files {
		files[i] = map[string]any{"path": f.Path, "language": f.Language, "loc": f.LOC}
	}
	imports := make([]map[string]any, len(s.Imports))
	for i, e := range s.Imports {
		imports[i] = map[string]any{"source": e.Source, "target": e.Target, "props": map[string]any{
			"raw": e.Raw, "line": e.Line, "kind": e.Kind, "count": e.Count, "typeOnly": e.TypeOnly,
		}}
	}

	done, total := 0, len(files)+len(imports)
	// MERGE rather than CREATE: the driver may retry a transaction that did commit.
	for _, step := range []struct {
		name, query string
		rows        []map[string]any
	}{
		{"files", `
			MATCH (r:Repo {id: $repo})
			UNWIND $rows AS row
			MERGE (f:File {repo: $repo, path: row.path})
			SET f.language = row.language, f.loc = row.loc
			MERGE (r)-[:CONTAINS]->(f)`, files},
		{"imports", `
			UNWIND $rows AS row
			MATCH (a:File {repo: $repo, path: row.source})
			MATCH (b:File {repo: $repo, path: row.target})
			MERGE (a)-[e:IMPORTS]->(b)
			SET e = row.props`, imports},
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
