.PHONY: help up down dev build test

help: ## show this list
	@grep -E '^[a-z]+:.*## ' $(MAKEFILE_LIST) | sed -E 's/^([a-z]+):.*## /  make \1\t/' | expand -t 14

up: ## start Neo4j in Docker and wait until it is ready
	docker compose up -d --wait

down: ## stop Neo4j; its data stays in a Docker volume
	docker compose down

dev: web/node_modules ## run the API on 127.0.0.1:8080 and the UI with live reload on http://localhost:5173
	go build -o bin/langspider ./cmd/langspider
	@bin/langspider serve & pid=$$!; \
	trap 'kill $$pid 2>/dev/null' EXIT; trap 'exit 130' INT TERM; \
	npm --prefix web run dev

build: web/node_modules ## build the UI and bin/langspider, which contains it
	npm --prefix web run build
	go build -o bin/langspider ./cmd/langspider

test: ## run the Go tests; those of the graph need Neo4j and are skipped without it
	go test ./...

web/node_modules: web/package.json web/package-lock.json
	npm --prefix web ci
	@touch $@
