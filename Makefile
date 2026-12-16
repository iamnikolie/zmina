.PHONY: build build-testturn install uninstall test test-fast test-slow verify verify-changed lint vet fmt fmt-check clean public-check sim tmux-left ui-dev ui-build ui-vite

BIN := zmina
TURNBIN := zmina-testturn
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

# The machine's test turn (tools/testturn, see TURN below) as a binary, built the same way. A script outside this
# repository takes the turn with zmina-testturn <command>: go tool testturn works only in a module whose go.mod has a
# tool line for it.
build-testturn:
	go build -ldflags "-s -w" -o $(TURNBIN).new ./tools/testturn
	mv -f $(TURNBIN).new $(TURNBIN)

# Links zmina and zmina-testturn into $(PREFIX)/bin; uninstall removes both links.
install: build build-testturn
	mkdir -p $(PREFIX)/bin
	ln -sf $(CURDIR)/$(BIN) $(PREFIX)/bin/$(BIN)
	ln -sf $(CURDIR)/$(TURNBIN) $(PREFIX)/bin/$(TURNBIN)
	@echo "linked $(PREFIX)/bin/$(BIN) -> $(CURDIR)/$(BIN)"
	@echo "linked $(PREFIX)/bin/$(TURNBIN) -> $(CURDIR)/$(TURNBIN)"

uninstall:
	rm -f $(PREFIX)/bin/$(BIN) $(PREFIX)/bin/$(TURNBIN)

# Heavy test runs take the machine's turn first, one at a time whatever worktree they start in (tools/testturn: a
# flock on /tmp/zmina-test-turn.<n>, dropped by the kernel when the run ends or dies). A waiting run says who holds
# the turn; after ZMINA_TEST_WAIT (30m) it exits 75, could not run, not a test failure. ZMINA_TEST_SLOTS (1) runs
# more at once; a caller that holds the turn passes it down in ZMINA_TEST_TURN; CI set: no turn.
TURN := go tool testturn

# The gate before a push, as CI runs it: the race detector on, nothing taken from the test cache, and the slow tests in
# (-tags slow, see test-slow).
test: public-check fmt-check
	$(TURN) go test -tags slow -race -count=1 -timeout 40m ./...

# The gate a task closes on (the crew's done_check runs it in the task's worktree): what CI fails on, with cached test
# results and no race detector, so it fits the check's time; make test stays the gate before a push.
verify: public-check fmt-check vet lint test-fast

lint:
	golangci-lint run --allow-parallel-runners

# The fast gate (test-fast, so verify) leaves out the slow tests, the files tagged //go:build slow: tests that run a real
# program outside this repository (the Codex CLI, go, a second zmina), end process groups, or wait on real time, so a
# loaded machine moves what they wait for. make test and make test-slow run them. A new test of that kind goes behind
# the tag, in a file of its own; a test that waits on real time and can be made to poll or take a fake clock is fixed
# instead.
#
# A quicker loop while working: cached results, no race detector. 25m keeps make verify inside a done_check's 30m at
# most; the wait for the turn comes before it, so a done check takes the turn itself (ZMINA_TEST_TURN). Package cmd,
# most of the time, runs as SHARDS processes beside the other packages, all under the one turn (tools/testshard: each
# cmd process has its own sandbox HOME and tmux socket dir; every listed test must run in exactly one shard).
# 6 since 10 Dec: the slowest cmd process went from 2m38s at 3 to 1m34s at 6 on an 18-core machine, one run at a time.
SHARDS ?= 6
SHARD := go tool testshard -split ./cmd=$(SHARDS) -weights tools/testshard/cmd.weights
FAST := -timeout=25m
test-fast:
	$(TURN) $(SHARD) -- $(FAST) ./...

# Only the slow tests (see test-fast), under the turn, nothing taken from the test cache, the race detector off: in each
# package that has files tagged slow, the tests those files declare (a few names come from Go sources held in strings
# and match no test); the rest of the package is test-fast's. make test runs them with everything else, under the race
# detector. The lists are read from the files when this target runs, not kept anywhere.
SLOW_FILES = $(shell grep -rl --include='*_test.go' --exclude-dir=node_modules --exclude-dir=.git '^//go:build slow' .)
SLOW_PKGS = $(sort $(dir $(SLOW_FILES)))
SLOW_RUN = ^($(shell grep -hoE '^func Test[A-Za-z0-9_]+' $(SLOW_FILES) | sed 's/^func //' | sort -u | paste -s -d'|' -))$$
test-slow:
	$(TURN) go test -tags slow -count=1 -timeout 40m -run '$(SLOW_RUN)' $(SLOW_PKGS)

# A fix round's one run at its final commit, BASE the reviewed head (tools/verifychanged): a small fix runs the packages
# it touched whole with test-fast's own commands and flags (the same go test runs as make verify's, cached by go only
# while what the tests read is unchanged), then vet, lint, public-check and fmt-check, and ends on a proof line; any
# other change runs make verify.
verify-changed:
	go run ./tools/verifychanged -base '$(BASE)' -turn '$(TURN)' -shard '$(SHARD)' -flags '$(FAST)' -make '$(MAKE)'

# The long search of zmina sim: many seeded shifts under every fault (the tests run a few fixed seeds only). SEED and SEEDS
# move it. The default range holds; some seeds outside it break on shift defects not fixed yet (internal/reference/skill/skill_*.md, Sim).
SEED ?= 213
SEEDS ?= 30
sim:
	go run . sim run --seed $(SEED) --seeds $(SEEDS) --steps 400 --last 20

# CI fails on unformatted files; so does make test, before a push.
fmt-check:
	@out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "gofmt needed (make fmt):"; echo "$$out"; exit 1; fi

# Unpushed commits must not carry this machine's crew names, node and ssh host names, live task ids, IPs or
# private paths into the public repository, nor an AI attribution line in a commit message (tools/publiccheck).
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

# With the slow tag, so the slow tests' files are vetted too.
vet:
	go vet -tags slow ./...

fmt:
	gofmt -l -w .

clean:
	rm -f $(BIN) $(BIN).new $(TURNBIN) $(TURNBIN).new
	rm -rf dist
