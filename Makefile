# `make check` is the one command to run before calling a change done. CI runs the same steps.
BASE ?= origin/main
GOSEC := github.com/securego/gosec/v2/cmd/gosec@v2.31.0

.PHONY: check lint rendered test standards security fuzz mutate

check: lint rendered test standards security fuzz

lint:
	@test -z "$$(gofmt -l .)" || { gofmt -l .; echo "run gofmt -w"; exit 1; }
	go vet ./...

# Scheduled agents read the rendered prompts from main. Prompt text also comes from Go code,
# so check on every change, not only when .agent-factory/ changes.
rendered:
	go run ./cmd/agent-factory render --all --check

test:
	go test -race -count=1 ./...

standards:
	go run ./cmd/agent-factory standards --base $(BASE)

# Excluded: a CLI must read (G304) and write (G301, G306) paths and run commands (G204) it is given.
security:
	go run $(GOSEC) -quiet -severity medium -confidence medium -exclude=G204,G301,G304,G306 ./...

fuzz:
	go test -run='^$$' -fuzz=FuzzRunsPerDay -fuzztime=5s ./internal/config
	go test -run='^$$' -fuzz=FuzzCompileGlob -fuzztime=5s ./internal/config
	go test -run='^$$' -fuzz=FuzzParseResultBlock -fuzztime=5s ./internal/prcheck
	go test -run='^$$' -fuzz=FuzzTriggerWireDecoding -fuzztime=5s ./internal/gemini
	go test -run='^$$' -fuzz=FuzzChunkSource -fuzztime=5s ./internal/codeindex

# Lists operator changes on your changed lines that no test notices. Some are equivalent
# code, so this is not part of `check`: read the list and strengthen tests where it matters.
mutate:
	go run ./internal/tools/mutate -base $(BASE)
