BINARY := bin/policystack-validator
PKG := ./cmd/policystack-validator
ROOT := ../..
# Upstream builds the validator from cmd/ with the Go mise.upstream.toml pins. A copy runs the release
# binary mise.toml pins, from PATH. Keyed on mise.upstream.toml, which copier has never copied: a copy
# made before the source was left out may still hold it.
UPSTREAM := $(wildcard $(ROOT)/mise.upstream.toml)
BIN := $(if $(UPSTREAM),$(abspath $(BINARY)),policystack-validator)
# validate runs from the repo root, where annotations and --extra-values paths resolve. On GitHub
# Actions findings are annotations, elsewhere text. ELEMENT limits validate and preview to one chart.
# BASE_BRANCH is the branch HEAD merges into: POLICY052 resolves a revision naming it to HEAD, and a
# repository without an origin remote needs it. POLICY053 compares fleet files with it, or with
# DEFAULT_BRANCH when that is set.
VALIDATOR := $(BIN) --repo-root . $(if $(GITHUB_ACTIONS),--github) $(if $(ELEMENT),--element $(ELEMENT)) $(if $(BASE_BRANCH),--base-branch $(BASE_BRANCH))
# The element test cases, stack/*/tests.yaml, limited by ELEMENT.
TEST := $(BIN) test --repo-root . $(if $(GITHUB_ACTIONS),--github) $(if $(ELEMENT),--element $(ELEMENT))
# Upstream's example fleet. copier leaves it out of a copy, so an adopter's validate checks fleet/ only.
FIXTURES := tools/validator/testdata/clusters
# Config the all-on run needs (pass 2 of fixtures).
INPUTS := tools/validator/testdata/inputs.yaml
# Every chart that depends on policy-library, TestConformance's fixture included where it exists
# (copier leaves it out of a copy).
CHARTS := $(patsubst %/Chart.yaml,%,$(wildcard $(ROOT)/stack/*/Chart.yaml internal/chart/testdata/element/Chart.yaml)) $(ROOT)/lifecycle $(ROOT)/tools/sample-element

.PHONY: build test lint fmt clean run tidy deps crds validate fixtures preview test-element ci

# CRDs POLICY080 validates rendered objects against, at the ACM 2.16 floor (docs/develop/validation.md#crd-schemas),
# committed in crds/ so validate runs offline. Upstream's Renovate bumps each SHA to its branch head;
# the branches move with the floor, by hand. After either, run make crds and commit crds/: upstream CI fails while
# crds/ differs from the pinned files.
CRDS := crds
# renovate: datasource=git-refs depName=https://github.com/stolostron/governance-policy-propagator branch=release-2.16
PROPAGATOR_SHA ?= d96d5cea510b75704ca5ac8c7ebebc615a82d02a
# renovate: datasource=git-refs depName=https://github.com/stolostron/config-policy-controller branch=release-2.16
CPC_SHA ?= 73e204e0b98c4a03e8c7aac8d6dc4da77c4a2ace
# renovate: datasource=git-refs depName=https://github.com/stolostron/cert-policy-controller branch=release-2.16
CERT_SHA ?= b274b410e6fa824b20cca59ab32d359320beed86
# The open-cluster-management.io/api version propagator release-2.16 requires (v1.2.0).
# renovate: datasource=git-refs depName=https://github.com/open-cluster-management-io/api branch=release-1.2
OCM_API_SHA ?= b449b3b4e4b95955b76c2babed59cae51e70fe53
RAW := https://raw.githubusercontent.com
CRD_URLS := \
	$(foreach k,policies placementbindings policysets,$(RAW)/stolostron/governance-policy-propagator/$(PROPAGATOR_SHA)/deploy/crds/policy.open-cluster-management.io_$(k).yaml) \
	$(foreach k,configurationpolicies operatorpolicies,$(RAW)/stolostron/config-policy-controller/$(CPC_SHA)/deploy/crds/policy.open-cluster-management.io_$(k).yaml) \
	$(RAW)/stolostron/cert-policy-controller/$(CERT_SHA)/deploy/crds/policy.open-cluster-management.io_certificatepolicies.yaml \
	$(RAW)/open-cluster-management-io/api/$(OCM_API_SHA)/cluster/v1beta1/0000_02_clusters.open-cluster-management.io_placements.crd.yaml

# A no-op in a copy.
build:
	$(if $(UPSTREAM),go build -trimpath -o $(BINARY) $(PKG))

# Every test, then the race detector on the packages that call run.Run, the only code that starts
# goroutines. Elsewhere it finds nothing and slows Helm's template engine sevenfold.
# TestProfileCoverage renders the whole repository through the same goroutines the other run tests
# start, so it is left out of the second pass.
test:
	go test ./...
	go test -race -skip TestProfileCoverage ./cmd/... ./internal/imageset ./internal/run

# golangci-lint also reports gofmt and goimports drift (.golangci.yml); make fmt fixes it.
# govulncheck fails on any called vulnerability but VULN_ALLOW: Helm 3.18.4's, fixed in 3.18.5, whose
# new schema validator renders differently from the 3.18.4 Argo CD runs. Both are denial of service by
# a hostile chart, which the helm binary also had. Drop them when the Helm pin moves.
VULN_ALLOW := GO-2025-3887 GO-2025-3888
lint:
	golangci-lint run
	go mod tidy -diff
	@ids=$$(go tool govulncheck -format json ./... | jq -r 'select(.finding.trace[0].function != null) | .finding.osv' | sort -u | grep -vxF $(VULN_ALLOW:%=-e %)); \
	if [ -n "$$ids" ]; then go tool govulncheck ./...; echo "not allowed: $$ids"; exit 1; fi

fmt:
	golangci-lint fmt

tidy:
	go mod tidy

clean:
	rm -rf bin

run: build
	$(BIN) --repo-root $(ROOT)

# Packages lib/policy-library into every chart's charts/ ahead of time. validate does it on every run.
# Every dependency is file://: no repositories.yaml, whose uncached indexes helm would still open.
deps:
	@for c in $(CHARTS); do HELM_REPOSITORY_CONFIG=/dev/null helm dependency update --skip-refresh $$c >/dev/null || exit 1; done

# Run by hand: refetches crds/ from the pinned SHAs.
crds:
	@rm -rf $(CRDS) && mkdir -p $(CRDS) && \
	for u in $(CRD_URLS); do curl -fsSL --retry 3 -o "$(CRDS)/$${u##*/}" "$$u" || exit 1; done

# Two passes, both run, either failure fails. Upstream, where FIXTURES exists, fixtures runs first.
# 1. Element test cases, stack/*/tests.yaml (docs/develop/elements.md#tests). An ELEMENT without a
#    tests.yaml skips it.
# 2. The real fleet, fleet/. POLICY052 (fleet pins), POLICY053 (promoted commits) and POLICY055
#    (lifecycle changes) run here only. A copy without fleet files renders nothing, which it says, so
#    a silent run is not read as a pass.
validate: build
	@cd $(ROOT) && failed=0; \
	if [ -d $(FIXTURES) ]; then $(MAKE) -s --no-print-directory -C tools/validator fixtures || failed=1; fi; \
	$(if $(ELEMENT),[ ! -f stack/$(ELEMENT)/tests.yaml ] ||) $(TEST) || failed=1; \
	if [ -n "$$(ls fleet/*.yaml fleet/hubs/*.yaml 2>/dev/null)" ]; then \
	  $(VALIDATOR) --fixtures-dir fleet || failed=1; \
	elif [ ! -d $(FIXTURES) ]; then \
	  echo "nothing rendered: fleet/ has no fleet file (fleet/<cluster>.yaml or fleet/hubs/<hub>.yaml), see https://policystk.io/develop/validation/#what-validate-runs"; \
	fi; \
	exit $$failed

# Upstream only: copier leaves FIXTURES and INPUTS out of a copy. Both passes run, either failure
# fails. The fixtures' revisions are not real pins, so POLICY052, POLICY053 and POLICY055 are skipped.
# 1. Fixture clusters plus tools/sample-element, which a fixture run includes, and POLICY071
#    (install/). POLICY081 runs in pass 2, where every converter renders.
# 2. --all-on turns every element and policy on, tools/sample-element too, under INPUTS; then each
#    testdata/profiles file alone (docs/develop/validation.md#profiles). On GitHub, sort -u drops the
#    annotations two runs both report.
fixtures: build
	@cd $(ROOT) && failed=0; \
	$(VALIDATOR) --skip POLICY052,POLICY053,POLICY055,POLICY081 || failed=1; \
	acm=$$(mktemp); \
	$(VALIDATOR) --all-on --extra-values $(INPUTS) --skip POLICY052,POLICY053,POLICY055,POLICY071 >> "$$acm" || failed=1; \
	for p in tools/validator/testdata/profiles/*.yaml; do \
	  $(VALIDATOR) --extra-values "$$p" --skip POLICY052,POLICY053,POLICY055,POLICY071 >> "$$acm" || failed=1; \
	done; \
	$(if $(GITHUB_ACTIONS),sort -u,cat) "$$acm"; rm -f "$$acm"; \
	exit $$failed

# Renders ELEMENT, turned on, for CLUSTER (default every fixture, or every fleet file where FIXTURES
# doesn't exist) into a new directory, or PREVIEW (relative to tools/validator): <fleet file>/<element>.yaml holds the Policies and
# <element>.evaluated.yaml the objects ACM applies, ACM templates resolved on a cluster holding the
# objects in OBJECTS (a .yaml file or directory), else an empty one. LAYER is a comma-separated list
# of values files layered over the element's cascade for this run, the last winning (not lifecycle's). OBJECTS and LAYER
# are relative to the repository root. Prints both files when CLUSTER is set.
preview: build
	@test -n "$(ELEMENT)" || { echo "usage: make preview ELEMENT=<element> [CLUSTER=<fleet file>] [OBJECTS=<file|dir>] [LAYER=<file>[,<file>...]]"; exit 2; }
	@dir=$${PREVIEW:-$$(mktemp -d)} && mkdir -p "$$dir" && dir=$$(cd "$$dir" && pwd) && \
	cd $(ROOT) && failed=0; \
	$(VALIDATOR) --enable $(ELEMENT) $(if $(LAYER),--extra-values "$(LAYER)") $(if $(CLUSTER),--cluster $(CLUSTER)) $(if $(OBJECTS),--objects "$(OBJECTS)") \
	  $$([ -d $(FIXTURES) ] || echo --fixtures-dir fleet) --only RENDER000,POLICY081 --render-dir "$$dir" --evaluate || failed=1; \
	find "$$dir" -name '*.yaml' | sort | $(if $(CLUSTER),xargs tail -n +1,cat); \
	exit $$failed

# The element test cases alone, limited by ELEMENT and CASE. PRINT=1 also prints each case's
# evaluated render.
test-element: build
	@cd $(ROOT) && $(TEST) $(if $(CASE),--case $(CASE)) $(if $(PRINT),--print)

# copier leaves the Go source and tests, their test data, Go and golangci-lint's pins
# (mise.upstream.toml) out of a copy, so test, lint, fmt, tidy, crds and ci run upstream only.
ci: lint validate test
