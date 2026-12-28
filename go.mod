module langspider

go 1.27

// npm packages occasionally ship .go files; keep them out of ./...
ignore ./web/node_modules

require github.com/neo4j/neo4j-go-driver/v6 v6.4.0
