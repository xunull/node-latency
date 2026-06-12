# node-latency Makefile
#
# Targets:
#   make              — same as `make help`
#   make build        — compile binary to ./node-latency
#   make test         — run go test ./...
#   make vet          — run go vet
#   make verify       — vet + test (pre-commit sanity check)
#   make fmt          — run gofmt -w on all .go files
#   make tidy         — go mod tidy
#   make clean        — remove ./node-latency binary
#   make run ARGS=... — build + run, forwarding ARGS to the binary
#
# All targets are .PHONY (no file with these names should ever exist).

BINARY      := node-latency
PKG         := ./...
GO          := go
GOFLAGS     :=

.DEFAULT_GOAL := help

.PHONY: help
help:
	@echo "node-latency Makefile"
	@echo ""
	@echo "Targets:"
	@echo "  build   compile $(BINARY) (output: ./$(BINARY))"
	@echo "  test    run unit tests"
	@echo "  vet     run go vet"
	@echo "  verify  vet + test (run this before pushing)"
	@echo "  fmt     gofmt -w on all .go files"
	@echo "  tidy    go mod tidy"
	@echo "  clean   remove ./$(BINARY)"
	@echo "  run     build + run, pass args via ARGS=\"...\""
	@echo ""
	@echo "Examples:"
	@echo "  make build"
	@echo "  make test"
	@echo "  make run ARGS=\"-url https://airport.example.com/sub\""
	@echo "  make verify"

.PHONY: build
build:
	$(GO) build $(GOFLAGS) -o $(BINARY) .

# First build pulls the full mihomo dep graph (sing-*, quic-go, mieru,
# wireguard-go, ...) and takes 1-2 min. Subsequent builds are incremental
# and fast. There is no separate "deps" target — `go build` does it.

.PHONY: test
test:
	$(GO) test $(PKG)

.PHONY: vet
vet:
	$(GO) vet $(PKG)

.PHONY: verify
verify: vet test

.PHONY: fmt
fmt:
	$(GO) fmt $(PKG)

.PHONY: tidy
tidy:
	$(GO) mod tidy

.PHONY: clean
clean:
	rm -f $(BINARY)

.PHONY: run
run: build
	./$(BINARY) $(ARGS)
