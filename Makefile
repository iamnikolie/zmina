.PHONY: build install uninstall test test-fast verify verify-changed lint vet fmt fmt-check clean public-check sim tmux-left ui-dev ui-build ui-vite

BIN := zmina
PREFIX ?= $(HOME)/.local
PKG := github.com/iamnikolie/zmina/cmd

# Version stamped into the binary. Falls back to the short commit when the tree
# has no tag yet, so a local build is still identifiable.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X $(PKG).version=$(VERSION)

# Built next to the old binary and renamed over it: a role's hook or a tick that starts during the build runs the
# old zmina or the new one, never a half-written file.
build:
	go build -ldflags "$(LDFLAGS)" -o $(BIN).new .
	mv -f $(BIN).new $(BIN)

install: build
	mkdir -p $(PREFIX)/bin
	ln -sf $(CURDIR)/$(BIN) $(PREFIX)/bin/$(BIN)
	@echo "linked $(PREFIX)/bin/$(BIN) -> $(CURDIR)/$(BIN)"

uninstall:
	rm -f $(PREFIX)/bin/$(BIN)

# Heavy test runs take the machine's turn first, one at a time whatever worktree they start in (tools/testturn: a
# flock on /tmp/zmina-test-turn.<n>, dropped by the kernel when the run ends or dies). A waiting run says who holds
# the turn; after ZMINA_TEST_WAIT (30m) it exits 75, could not run, not a test failure. ZMINA_TEST_SLOTS (1) runs
# more at once; a caller that holds the turn passes it down in ZMINA_TEST_TURN; CI set: no turn.
TURN := go tool testturn

# The gate before a push, as CI runs it: the race detector on, nothing taken from the test cache.
test: public-check fmt-check
	$(TURN) go test -race -count=1 -timeout 40m ./...

# The gate a task closes on (the crew's done_check runs it in the task's worktree): what CI fails on, with cached test
# results and no race detector, so it fits the check's time; make test stays the gate before a push.
verify: public-check fmt-check vet lint test-fast

lint:
	golangci-lint run --allow-parallel-runners

# A quicker loop while working: cached results, no race detector. 25m keeps make verify inside a done_check's 30m at
# most; the wait for the turn comes before it, so a done check takes the turn itself (ZMINA_TEST_TURN). Package cmd,
# most of the time, runs as SHARDS processes beside the other packages, all under the one turn (tools/testshard: each
# cmd process has its own sandbox HOME and tmux socket dir; every listed test must run in exactly one shard).
SHARDS ?= 3
SHARD := go tool testshard -split ./cmd=$(SHARDS) -weights tools/testshard/cmd.weights
FAST := -timeout=25m
test-fast:
	$(TURN) $(SHARD) -- $(FAST) ./...

# A fix round's one run at its final commit, BASE the reviewed head (tools/verifychanged): a small fix runs the packages
# it touched whole with test-fast's own commands and flags (the same go test runs as make verify's, cached by go only
# while what the tests read is unchanged), then vet, lint, public-check and fmt-check, and ends on a proof line; any
# other change runs make verify.
verify-changed:
	go run ./tools/verifychanged -base '$(BASE)' -turn '$(TURN)' -shard '$(SHARD)' -flags '$(FAST)' -make '$(MAKE)'

# The long search of zmina sim: many seeded shifts under every fault (the tests run a few fixed seeds only). SEED and SEEDS
# move it. The default range holds; some seeds outside it break on shift defects not fixed yet (cmd/skill.md, Sim).
SEED ?= 213
SEEDS ?= 30
sim:
	go run . sim run --seed $(SEED) --seeds $(SEEDS) --steps 400 --last 20

# CI fails on unformatted files; so does make test, before a push.
fmt-check:
	@out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "gofmt needed (make fmt):"; echo "$$out"; exit 1; fi

# Unpushed commits must not carry this machine's crew names, node and ssh host names, live task ids, IPs or
# private paths into the public repository (tools/publiccheck).
public-check:
	go run ./tools/publiccheck

# Work on the page: zmina ui on 127.0.0.1:7518 reads internal/ui/static as it is and the open page reloads on every
# change; a Go change rebuilds zmina and restarts it (tools/uidev). The cockpit on 7517 stays as it is.
ui-dev:
	@go run ./tools/uidev

# The board page is React and TypeScript under web/. ui-build typechecks it and builds it into internal/ui/static
# (committed with the change, so go build needs no Node; a test fails when web/ changed and was not built).
ui-build:
	cd web && { [ -d node_modules ] || npm ci; } && npm run build

# Work on the board page with hot reload: Vite on 127.0.0.1:5173, and zmina ui --vite http://127.0.0.1:5173 takes the
# page from it, so a saved change shows in the open page at once. Without Vite running zmina ui serves the built page.
ui-vite:
	cd web && { [ -d node_modules ] || npm ci; } && npm run dev

# The tmux servers zmina's tests left running, found by the socket each holds (tools/tmuxleft): none prints nothing and
# exits 0. Not part of test or verify.
tmux-left:
	@go run ./tools/tmuxleft

vet:
	go vet ./...

fmt:
	gofmt -l -w .

clean:
	rm -f $(BIN) $(BIN).new
	rm -rf dist
