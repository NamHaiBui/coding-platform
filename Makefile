.PHONY: build build-cli build-server build-icli run-server run-icli cli test clean

# ── Binary names ──────────────────────────────────────────────
BIN_DIR     := bin
CLI_BIN     := $(BIN_DIR)/coding-platform
SERVER_BIN  := $(BIN_DIR)/coding-platform-server
ICLI_BIN    := $(BIN_DIR)/uistudiocli

# ── Build ─────────────────────────────────────────────────────
build: build-cli build-server build-icli

build-cli:
	@mkdir -p $(BIN_DIR)
	go build -o $(CLI_BIN) ./cmd/cli

build-server:
	@mkdir -p $(BIN_DIR)
	go build -o $(SERVER_BIN) ./cmd/server

build-icli:
	@mkdir -p $(BIN_DIR)
	go build -o $(ICLI_BIN) ./cmd/uistudiocli

# ── Run ───────────────────────────────────────────────────────
run-server: build-server
	$(SERVER_BIN)

# Run the full workflow on an HTML file:
#   make cli FILE=mockup.html
cli: build-cli
	$(CLI_BIN) run --file $(FILE)

# Analyze only:
#   make analyze FILE=mockup.html
analyze: build-cli
	$(CLI_BIN) analyze --file $(FILE)

# Interactive agent CLI:
#   make icli
#   make icli ARGS="--model gpt-4o --auto-accept"
run-icli: build-icli
	$(ICLI_BIN) $(ARGS)

# ── Test ──────────────────────────────────────────────────────
test:
	go test -v ./...

test-agents:
	go test -v ./internal/agent/...

test-cli:
	go test -v ./cmd/cli/...

# ── Clean ─────────────────────────────────────────────────────
clean:
	rm -rf $(BIN_DIR)
