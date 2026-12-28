.PHONY: up down dev build test

up:
	docker compose up -d --wait

down:
	docker compose down

# Backend on 127.0.0.1:8080, Vite dev server (proxying /api) on localhost:5173. Ctrl-C stops both.
dev: web/node_modules
	go build -o bin/langspider ./cmd/langspider
	@bin/langspider serve & pid=$$!; \
	trap 'kill $$pid 2>/dev/null' EXIT; trap 'exit 130' INT TERM; \
	npm --prefix web run dev

build: web/node_modules
	npm --prefix web run build
	go build -o bin/langspider ./cmd/langspider

test:
	go test ./...

web/node_modules: web/package.json web/package-lock.json
	npm --prefix web ci
	@touch $@
