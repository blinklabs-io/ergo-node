# Determine root directory
ROOT_DIR=$(shell dirname $(realpath $(firstword $(MAKEFILE_LIST))))

# Gather all .go files for formatting. Exclude local git
# worktrees so sibling checkouts do not affect formatting.
GO_FILES=$(shell find $(ROOT_DIR) -path '$(ROOT_DIR)/.worktrees' -prune -o -name '*.go' -print)

# Gather list of expected binaries
BINARIES=$(shell cd $(ROOT_DIR)/cmd && ls -1 | grep -v ^common)
GOOS ?= $(shell go env GOOS)
BINARY_SUFFIX := $(if $(filter windows,$(GOOS)),.exe,)
BINARY_OUTPUTS := $(addsuffix $(BINARY_SUFFIX),$(BINARIES))

# Extract Go module name from go.mod
GOMODULE=$(shell grep ^module $(ROOT_DIR)/go.mod | awk '{ print $$2 }')

# Set version strings based on git tag and current ref
GO_LDFLAGS=-ldflags "-s -w -X '$(GOMODULE)/internal/version.Version=$(shell git describe --tags --exact-match 2>/dev/null)' -X '$(GOMODULE)/internal/version.CommitHash=$(shell git rev-parse --short HEAD 2>/dev/null)'"

# Binaries are phony so that a new tag or commit restamps the version. The Go
# build cache keeps an unchanged rebuild cheap.
.PHONY: all build mod-tidy clean format golines lint test fixtures $(BINARY_OUTPUTS)

all: format build

# Alias for building program binaries
build: $(BINARY_OUTPUTS)

mod-tidy:
	go mod tidy

clean:
	rm -f $(BINARIES) $(addsuffix .exe,$(BINARIES))

format:
	gofmt -s -w $(GO_FILES)

golines:
	golines -w --ignore-generated --chain-split-dots --max-len=80 --reformat-tags .

lint:
	golangci-lint run ./...

test:
	go test -v -race ./...

# Rewrite the values extracted from the reference node and show what changed.
# Needs Docker. The file is replaced only when extraction succeeds.
ORACLE_IMAGE ?= ergo-node-oracle
REFERENCE_PARAMS = params/testdata/reference.json
fixtures:
	docker build -q -t $(ORACLE_IMAGE) conformance/oracle
	docker run --rm $(ORACLE_IMAGE) NetworkParams > $(REFERENCE_PARAMS).tmp
	mv $(REFERENCE_PARAMS).tmp $(REFERENCE_PARAMS)
	git diff --stat -- $(REFERENCE_PARAMS)

# Build our program binaries
$(BINARY_OUTPUTS):
	CGO_ENABLED=0 \
	go build -trimpath \
		$(GO_LDFLAGS) \
		-o $(@) \
		./cmd/$(patsubst %.exe,%,$(@))
