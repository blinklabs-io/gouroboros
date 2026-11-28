ROOT_DIR=$(shell dirname $(realpath $(firstword $(MAKEFILE_LIST))))
GO_FILES=$(shell find $(ROOT_DIR) -name '*.go')

NILAWAY_FLAGS ?= -include-pkgs=github.com/blinklabs-io/gouroboros

.PHONY: mod-tidy format golines test lint

mod-tidy:
	# Needed to fetch new dependencies and add them to go.mod
	go mod tidy

format:
	go fmt ./...
	gofmt -s -w $(GO_FILES)

golines:
	golines -w --ignore-generated --chain-split-dots --max-len=80 --reformat-tags .

test: mod-tidy
	go test -v -race -timeout=60m ./...

lint:
	golangci-lint run ./...

nilaway: mod-tidy ## Run nilaway nil safety analysis
	go tool -modfile=tools/go.mod nilaway $(NILAWAY_FLAGS) ./...
