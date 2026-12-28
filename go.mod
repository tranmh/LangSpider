module langspider

go 1.27

// npm packages occasionally ship .go files; keep them out of ./...
ignore ./web/node_modules

require (
	github.com/neo4j/neo4j-go-driver/v6 v6.4.0
	github.com/tree-sitter/go-tree-sitter v0.25.0
	github.com/tree-sitter/tree-sitter-go v0.25.0
	github.com/tree-sitter/tree-sitter-javascript v0.25.0
	github.com/tree-sitter/tree-sitter-typescript v0.23.2
	golang.org/x/mod v0.44.0
)

require github.com/mattn/go-pointer v0.0.1 // indirect
