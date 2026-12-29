.PHONY: help up start down stop db dev build test

ADDR := $(or $(LANGSPIDER_ADDR),127.0.0.1:8080)
PID  := bin/langspider.pid
LOG  := bin/langspider.log

# stops the server that `make up` started, and only that one
stop_server = if [ -f $(PID) ]; then pid=$$(cat $(PID)); \
	if [ "$$(ps -p $$pid -o comm= 2>/dev/null)" = langspider ]; then kill $$pid; \
	while kill -0 $$pid 2>/dev/null; do sleep 0.1; done; fi; rm -f $(PID); fi

help: ## show this list
	@grep -E '^[a-z]+:.*## ' $(MAKEFILE_LIST) | sed -E 's/^([a-z]+):.*## /  make \1\t/' | expand -t 14

up: db build ## start Neo4j and LangSpider in the background; the UI is then at http://localhost:8080
	@$(stop_server)
	@nohup bin/langspider serve >$(LOG) 2>&1 & echo $$! >$(PID)
	@for i in $$(seq 50); do \
		curl -fs -o /dev/null http://$(ADDR)/api/health && break; \
		kill -0 $$(cat $(PID)) 2>/dev/null || break; sleep 0.2; done; \
	if curl -fs -o /dev/null http://$(ADDR)/api/health; then \
		echo "LangSpider is running at http://$(subst 127.0.0.1,localhost,$(ADDR))  (log: $(LOG), stop: make down)"; \
	else echo "LangSpider did not start; last lines of $(LOG):"; tail -n 20 $(LOG); rm -f $(PID); exit 1; fi

start: up ## the same as make up

down: ## stop LangSpider and Neo4j; the data stays in a Docker volume
	@$(stop_server)
	docker compose down

stop: down ## the same as make down

db: ## start only Neo4j in Docker and wait until it is ready
	docker compose up -d --wait

dev: db web/node_modules ## run the API on 127.0.0.1:8080 and the UI with live reload on http://localhost:5173
	@$(stop_server)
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
