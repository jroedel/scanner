# The commands CLAUDE.md and the skills refer to. From reconcile-checks
# v0.1.7's Makefile (itself seeded from drop-in forms' and sion-backup's),
# less Windows, IPP, the golden renders, the JavaScript tests and the icon
# drawing, none of which Scanner has yet.
#
# Anything added here gets a "## " comment on its target line, which is what
# "make help" reads.

GO                   := go
APP                  := scanner
TOOLS_DIR            := $(shell $(GO) env GOPATH)/bin
GOPLS_VERSION        ?= 0.23.0
STATICCHECK_VERSION  ?= 2026.1

# The version stamped into a build. A release passes VERSION=vX.Y.Z
# (docs/09-releases-and-ci.md); anything else is not a strict vX.Y.Z and so
# never updates itself.
VERSION              ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

# The public half of the release signing key, as base64 of its 32 bytes, from
# release-key.pub, which a person commits once the key is made (docs/09, "Set
# up once, by a person"). Until then builds have no key and never update. The
# self-update test passes a key of its own.
RELEASE_KEY          ?= $(shell cat release-key.pub 2>/dev/null)

LDFLAGS              := -s -w -X main.version=$(VERSION) -X main.releaseKey=$(RELEASE_KEY)

.DEFAULT_GOAL := help

.PHONY: help
help: ## List every target
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z0-9_-]+:.*?## / \
		{ printf "  \033[36m%-22s\033[0m %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

# ---------------------------------------------------------------------------
# Navigation. Both of these are gopls, which answers from the same type
# information the compiler uses -- so it knows which "New" is a method on which
# type, and it brings the doc comment with it. grep is still right for a
# config key or a string in a template; this is for the
# declaration of a Go identifier, which is the thing gopls is exact about.

.PHONY: sym
sym: ## Where is a Go symbol, and what is its declaration? (make sym NAME=Sessions.Mint)
	@scripts/sym "$(NAME)"

.PHONY: outline
outline: ## Every symbol in one file, with line numbers (make outline FILE=path/to/x.go)
	@if [ -z "$(FILE)" ]; then echo "usage: make outline FILE=path/to/file.go" >&2; exit 2; fi
	@command -v gopls >/dev/null || { echo "gopls is not installed. Run: make dev-tools" >&2; exit 1; }
	@# Rewritten into "file:line:col  name  kind", because gopls prints the
	@# position last and without the file -- and a position that is not a
	@# whole address is one somebody has to assemble by hand every time.
	@gopls symbols "$(FILE)" | awk -v f="$(FILE)" ' \
		{ \
			where = $$NF; sub(/-.*/, "", where); \
			$$NF = ""; sub(/ +$$/, "", $$0); \
			printf "%-52s %s\n", f ":" where, $$0 \
		} \
	'

.PHONY: dev-tools
dev-tools: ## Install the Go tooling this Makefile navigates and checks with (gopls, staticcheck)
	@# Pinned, so that two machines get the same answers.
	@GOBIN=$(TOOLS_DIR) $(GO) install golang.org/x/tools/gopls@v$(GOPLS_VERSION)
	@echo "installed $(TOOLS_DIR)/gopls ($$($(TOOLS_DIR)/gopls version | head -1))"
	@GOBIN=$(TOOLS_DIR) $(GO) install honnef.co/go/tools/cmd/staticcheck@$(STATICCHECK_VERSION)
	@echo "installed $(TOOLS_DIR)/staticcheck ($$($(TOOLS_DIR)/staticcheck -version))"
	@command -v gopls >/dev/null || echo "NOTE: $(TOOLS_DIR) is not on your PATH"

# ---------------------------------------------------------------------------
# The loop after touching Go, which is ardanlabs/kronk's and is followed here:
# format, vet, staticcheck, build, test -- every time, on the package that
# changed, fixing the code rather than suppressing the diagnostic.
#
# One package rather than the whole module. The module is new and clean, so
# the bound costs nothing today -- and the habit is in place before it is
# needed, which is the only time it can be adopted cheaply.

.PHONY: go-check
go-check: ## Format, vet, staticcheck, build and test one package (make go-check PKG=./app/sdk/presence)
	@if [ -z "$(PKG)" ]; then \
		echo "usage: make go-check PKG=./app/sdk/presence" >&2; \
		echo "       the package you changed, not ./... -- see the comment above this target" >&2; \
		exit 2; \
	fi
	@gofmt -s -w $(PKG)
	@$(GO) vet $(PKG)/...
	@# Under go.mod's Go release: staticcheck reads the compiler's export data,
	@# and a local toolchain newer than the one staticcheck was built for is
	@# one it can't read.
	@if command -v staticcheck >/dev/null; then \
		GOTOOLCHAIN=$(GO_MOD_RELEASE) staticcheck $(PKG)/...; \
	else \
		echo "staticcheck is not installed; run: make dev-tools"; exit 1; \
	fi
	@$(GO) build ./...
	@# -race, as make test-unit and CI run it: a race in a package's own
	@# tests (reconcile-checks found one in foundation/mdns) otherwise passes
	@# here and fails there.
	@GO=$(GO) scripts/go-test -race $(PKG)/...

.PHONY: vet
vet: ## go vet the whole module
	$(GO) vet ./...

.PHONY: fmt
fmt: ## Format all Go sources in place
	$(GO) fmt ./...

.PHONY: fmt-check
fmt-check: ## Fail, naming the files, if anything is not gofmt-clean
	@out=$$(gofmt -s -l .); \
	if [ -n "$$out" ]; then echo "not gofmt-clean:"; echo "$$out"; exit 1; fi

.PHONY: tidy-check
tidy-check: ## Fail if go.mod or go.sum is not tidy
	@cp go.mod go.mod.orig; cp go.sum go.sum.orig; \
	$(GO) mod tidy; \
	ok=1; cmp -s go.mod go.mod.orig && cmp -s go.sum go.sum.orig || ok=0; \
	mv go.mod.orig go.mod; mv go.sum.orig go.sum; \
	[ $$ok = 1 ] || { echo "go.mod or go.sum is not tidy; run: go mod tidy" >&2; exit 1; }

.PHONY: lint
lint: vet fmt-check ## vet + gofmt check

# The Go release go.mod names, exactly. CI installs it (setup-go reads
# go.mod), so the vulnerability scan runs under it here too: a newer local
# toolchain has its own standard-library advisories, and a scan that is red in
# one place and green in the other, for a reason neither reports, is the worst
# shape for a check to fail in (drop-in forms learned this).
GO_MOD_RELEASE       := go$(shell awk '/^go /{print $$2}' go.mod)

.PHONY: vuln-check
vuln-check: ## Check dependencies against the Go vulnerability database, under go.mod's Go release (needs network)
	GOTOOLCHAIN=$(GO_MOD_RELEASE) $(GO) tool govulncheck ./...

# ---------------------------------------------------------------- the release key
#
# These read secrets.env, which is not in the repository; it lives in the
# password vault. They are a person's, at a terminal: .claude/settings.json
# denies them to agents (CLAUDE.md, section 6). secrets.env.example says what
# goes in the file and in what order these are run.

.PHONY: release-keygen
release-keygen: ## Make the release key: the private half into secrets.env, the public into release-key.pub (once)
	@$(GO) run ./scripts/releasekey keygen

.PHONY: release-public-key
release-public-key: ## Write release-key.pub again from secrets.env
	@$(GO) run ./scripts/releasekey public

.PHONY: release-send-secret
release-send-secret: ## Send the private half from secrets.env to the GitHub Actions secret RELEASE_SIGNING_KEY
	@$(GO) run ./scripts/releasekey check
	@$(GO) run ./scripts/releasekey secret | gh secret set RELEASE_SIGNING_KEY
	@echo "Sent. GitHub keeps it write-only: nobody, the workflow aside, can read it back."

.PHONY: release-status
release-status: ## Ready to release? secrets.env, release-key.pub, main, and the GitHub secret
	@$(GO) run ./scripts/releasekey check
	@$(GO) run ./scripts/releasekey fingerprint
	@git fetch -q origin main && git diff --quiet origin/main -- release-key.pub 2>/dev/null \
		&& git cat-file -e origin/main:release-key.pub 2>/dev/null \
		&& echo "release-key.pub is on main, as it is here." \
		|| { echo "release-key.pub is not on main as it is here: commit it by pull request." >&2; exit 1; }
	@gh secret list --json name --jq '.[].name' | grep -qx RELEASE_SIGNING_KEY \
		&& echo "The GitHub Actions secret RELEASE_SIGNING_KEY is set." \
		|| { echo "The GitHub Actions secret RELEASE_SIGNING_KEY is not set: make release-send-secret." >&2; exit 1; }

.PHONY: selfupdate-e2e
selfupdate-e2e: ## Self-update end to end, in Docker, against a fake GitHub and a throwaway key (needs Docker)
	GO=$(GO) scripts/selfupdate-e2e/run

.PHONY: escl-fake
escl-fake: ## The eSCL client against a fake scanner on loopback; never a real scanner
	@# foundation/escl's tests, against foundation/escl/escltest: HTTP and
	@# HTTPS, the certificate pinned and changed, a scanner asleep, busy,
	@# jammed, or not a scanner at all. CI's test job runs this by name, so a
	@# change to the client shows here as its own line.
	@GO=$(GO) scripts/go-test -race ./foundation/escl/...

.PHONY: test-unit
test-unit: ## Run unit tests, with the race detector
	@# -race needs cgo and a C compiler; CGO_ENABLED=0 is for the release
	@# build, not for tests.
	@#
	@# The passing packages are counted rather than listed, by scripts/go-test.
	@# Everything else is printed untouched. See that script for why the filter
	@# lives there and not in a pipeline somebody adds to each run by hand.
	@GO=$(GO) scripts/go-test -race ./...

# The pages' scripts are plain ES modules with no build step (the
# writing-go-web skill); their unit tests are *_test.mjs beside them, run by
# Node's own test runner, found by name. Nothing to install but Node.
.PHONY: test-js
test-js: ## The scripts' unit tests, under Node's own test runner (needs Node 22 or later)
	@command -v node >/dev/null || { echo "node is not installed: the script tests need Node 22 or later" >&2; exit 1; }
	@node --test --test-reporter=dot $$(find app -name '*_test.mjs' -not -name '*_browser_test.mjs' | sort)

.PHONY: test
test: test-unit lint test-js ## Full local check: unit tests + lint + the scripts' tests

.PHONY: cover
cover: ## Unit tests with a coverage summary
	$(GO) test -cover ./...

.PHONY: tidy
tidy: ## Tidy go.mod
	$(GO) mod tidy

# ---------------------------------------------------------------------------
# Keeping up with GitHub. main moves only by a merged pull request (CLAUDE.md,
# section 6), so this checkout's main is never ahead of GitHub's: bringing it
# up to date is always a fast-forward, and anything else means something was
# committed here that shouldn't have been, which is said rather than merged.

.PHONY: sync
sync: ## Bring this checkout to GitHub's main: fetch, switch to main, fast-forward, drop merged branches
	@# Refused with changes not committed: switching branches would carry
	@# them along, onto main, which is the one branch nothing is written on.
	@git diff --quiet && git diff --cached --quiet || { \
		echo "sync: there are changes here not yet committed; commit them on their branch, or stash them, first" >&2; \
		exit 1; \
	}
	@git fetch --prune --quiet origin
	@git switch --quiet main
	@# Asked before the merge, not left to it: a main only ahead of GitHub's
	@# is a fast-forward of nothing, which --ff-only reports as success.
	@if [ -n "$$(git rev-list -1 origin/main..main)" ]; then \
		echo "sync: this main has commits GitHub's doesn't; nothing was changed" >&2; \
		echo "      (git log origin/main..main shows them: they belong on a branch, in a pull request)" >&2; \
		exit 1; \
	fi
	@git merge --ff-only --quiet origin/main
	@# A branch whose pull request was merged, and which GitHub then deleted,
	@# is "gone" upstream. git branch -d removes it only if main has every
	@# commit it has, so a branch with work never pushed is kept, and said so.
	@for b in $$(git for-each-ref --format='%(refname:short) %(upstream:track)' refs/heads | awk '$$2 == "[gone]" { print $$1 }'); do \
		if git branch -d --quiet "$$b" 2>/dev/null; then \
			echo "sync: removed $$b: merged, and deleted on GitHub"; \
		else \
			echo "sync: kept $$b: deleted on GitHub, but it has commits main doesn't"; \
		fi; \
	done
	@echo "sync: main is at $$(git log --oneline -1)"

# ---------------------------------------------------------------------------
# Building and running.

.PHONY: build
build: ## Build the program for this computer, into bin/
	$(GO) build -ldflags='$(LDFLAGS)' -o bin/$(APP) ./cmd/$(APP)

# The development config: local/ is gitignored, and the config's data folder
# is beside it, so that a development run never touches the real config, data
# or scans (CLAUDE.md, section 6). Made on the first run, with a port away
# from the usual one so that it never meets a real copy.
LOCAL_CONFIG         := local/config.toml

.PHONY: run
run: build ## Build and run against local/config.toml, with its own data folder (never the real one)
	@mkdir -p local
	@[ -f $(LOCAL_CONFIG) ] || printf 'port = 17470\nclose_after = "10m"\nlog_level = "debug"\n' > $(LOCAL_CONFIG)
	./bin/$(APP) --config $(LOCAL_CONFIG)

.PHONY: release-all
release-all: ## Build every release binary into dist/ (VERSION=vX.Y.Z)
	@# CGO off is not a preference: the result is one file with nothing to
	@# install beside it, which runs on any Ubuntu as it is (docs/02). amd64
	@# only until docs/02, Open questions 2, says arm64 too.
	@rm -rf dist && mkdir -p dist
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
		$(GO) build -trimpath -ldflags='$(LDFLAGS)' -o dist/$(APP)-linux-amd64 ./cmd/$(APP)

.PHONY: checksums
checksums: ## SHA256SUMS of everything in dist/
	cd dist && sha256sum $$(ls | grep -v '^SHA256SUMS') > SHA256SUMS
