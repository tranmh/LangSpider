// Package graph stores and queries dependency graphs in Neo4j.
package graph

import (
	"context"
	"fmt"

	"github.com/neo4j/neo4j-go-driver/v6/neo4j"
)

// Client wraps the Neo4j driver. It is safe for concurrent use.
type Client struct {
	driver neo4j.Driver
}

// New creates a client. It does not connect; use Ping to check connectivity.
func New(uri, user, password string) (*Client, error) {
	driver, err := neo4j.NewDriver(uri, neo4j.BasicAuth(user, password, ""))
	if err != nil {
		return nil, fmt.Errorf("create neo4j driver: %w", err)
	}
	return &Client{driver: driver}, nil
}

// Ping reports whether Neo4j is reachable and accepts the credentials.
func (c *Client) Ping(ctx context.Context) error {
	return c.driver.VerifyConnectivity(ctx)
}

func (c *Client) Close(ctx context.Context) error {
	return c.driver.Close(ctx)
}
