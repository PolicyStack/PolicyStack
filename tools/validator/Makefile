BINARY := bin/policystack-validator
PKG := ./cmd/policystack-validator
ROOT := ../..
# validate runs from the repo root, where CI annotations and --extra-values paths resolve. ELEMENT
# limits validate and preview to one chart. BASE_BRANCH is the branch HEAD merges into: POLICY052
# resolves a revision naming it to HEAD, and a repository without an origin remote needs it. POLICY053
# compares fleet files with it, or with DEFAULT_BRANCH when that is set.
VALIDATOR := $(abspath $(BINARY)) --repo-root . $(if $(CI),--github) $(if $(ELEMENT),--element $(ELEMENT)) $(if $(BASE_BRANCH),--base-branch $(BASE_BRANCH))
BASELINE := tools/validator/testdata/baseline.yaml
# Upstream's example fleet. copier leaves it out of a copy, so an adopter's validate checks fleet/ only.
FIXTURES := tools/validator/testdata/clusters
# Config the all-on run needs (pass 2 of validate).
INPUTS := tools/validator/testdata/inputs.yaml
# Every chart that depends on policy-library, TestConformance's fixture included.
CHARTS := $(patsubst %/Chart.yaml,%,$(wildcard $(ROOT)/stack/*/Chart.yaml)) $(ROOT)/lifecycle $(ROOT)/tools/sample-element internal/chart/testdata/element

.PHONY: build test lint fmt clean run tidy deps crds validate preview test-element ci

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

build:
	go build -trimpath -o $(BINARY) $(PKG)

test:
	go test -race ./...

# golangci-lint also reports gofmt and goimports drift (.golangci.yml); make fmt fixes it.
lint:
	golangci-lint run
	go mod tidy -diff
	go tool govulncheck ./...

fmt:
	golangci-lint fmt

tidy:
	go mod tidy

clean:
	rm -rf bin

run: build
	./$(BINARY) --repo-root ../..

# Packages lib/policy-library into every chart's charts/ ahead of time. validate does it on every run.
# Every dependency is file://: no repositories.yaml, whose uncached indexes helm would still open.
deps:
	@for c in $(CHARTS); do HELM_REPOSITORY_CONFIG=/dev/null helm dependency update --skip-refresh $$c >/dev/null || exit 1; done

# Run by hand: refetches crds/ from the pinned SHAs.
crds:
	@rm -rf $(CRDS) && mkdir -p $(CRDS) && \
	for u in $(CRD_URLS); do curl -fsSL --retry 3 -o "$(CRDS)/$${u##*/}" "$$u" || exit 1; done

# Prints a values file turning element $(1) on: stack.<its camelCase key>.enabled: true.
enable_values = printf 'stack:\n  %s:\n    enabled: true\n' "$$(echo "$(1)" | awk -F- '{printf "%s", $$1; for (i = 2; i <= NF; i++) printf "%s", toupper(substr($$i, 1, 1)) substr($$i, 2)}')"

# Runs each element test case, stack/<element>/tests/<case>/ holding expected.yaml or absent.yaml
# (docs/develop/elements.md#tests), limited by ELEMENT and CASE, from the repository root: one render
# of the element alone, turned on over the baseline and the case's values.yaml, for a fleet file
# named test with no values/ layers, on a cluster holding the case's cluster.yaml. POLICY084 compares
# it with the case. $(1) is the rules and threshold; $(2) runs when a case fails. Sets n, the number
# of cases run.
define element_tests
n=0; empty=$$(mktemp -d) && fleet=$$(mktemp -d) && enable=$$(mktemp) && \
echo 'revision: main' > "$$fleet/test.yaml" && \
for c in stack/$(or $(ELEMENT),*)/tests/$(or $(CASE),*)/; do \
  [ -f "$${c}expected.yaml" ] || [ -f "$${c}absent.yaml" ] || continue; \
  el=$${c#stack/}; el=$${el%%/*}; n=$$((n + 1)); echo "$$c"; \
  $(call enable_values,$$el) > "$$enable"; \
  values=; [ -f "$${c}values.yaml" ] && values=",$${c}values.yaml"; \
  objects=; [ -f "$${c}cluster.yaml" ] && objects="$${c}cluster.yaml"; \
  $(abspath $(BINARY)) --repo-root . $(if $(CI),--github) --element "$$el" --values-dir "$$empty" --fixtures-dir "$$fleet" \
    --extra-values "$(BASELINE),$$enable$$values" $${objects:+--objects "$$objects"} --expect "$$c" $(1) || $(2); \
done; rm -f "$$fleet/test.yaml" "$$enable"; rmdir "$$empty" "$$fleet"
endef

# Four passes, all run, any failure fails. Passes 1 and 2 render the fixtures, so they run only
# where FIXTURES exists (upstream):
# 1. Fixture clusters plus tools/sample-element. POLICY081 runs in pass 2, where every converter
#    renders. POLICY071 (install/) runs here, or in pass 4 where FIXTURES doesn't exist.
# 2. --all-on turns every element and policy on, tools/sample-element too, under INPUTS; then each
#    testdata/profiles file alone (docs/develop/validation.md#profiles). In CI, sort -u drops the
#    annotations two runs both report.
# 3. Element test cases, POLICY084 only: a mismatch warns here and fails test-element.
# 4. A copy's real fleet, when it has one. Upstream ships none. POLICY052 (fleet pins), POLICY053
#    (promoted commits) and POLICY055 (lifecycle changes) run here only: the fixtures' revisions are
#    not real pins. A copy
#    with neither renders nothing, which it says, so a silent run is not read as a pass.
validate: build
	@cd $(ROOT) && failed=0; skip=; \
	if [ -d $(FIXTURES) ]; then \
	  skip="--skip POLICY071"; \
	  $(VALIDATOR) --extra-values $(BASELINE) --include-sample-element --skip POLICY052,POLICY053,POLICY055,POLICY081 || failed=1; \
	  acm=$$(mktemp); \
	  $(VALIDATOR) --all-on --extra-values $(BASELINE),$(INPUTS) --include-sample-element --skip POLICY052,POLICY053,POLICY055,POLICY071 >> "$$acm" || failed=1; \
	  for p in tools/validator/testdata/profiles/*.yaml; do \
	    $(VALIDATOR) --extra-values "$(BASELINE),$$p" --include-sample-element --skip POLICY052,POLICY053,POLICY055,POLICY071 >> "$$acm" || failed=1; \
	  done; \
	  $(if $(CI),sort -u,cat) "$$acm"; rm -f "$$acm"; \
	fi; \
	$(call element_tests,--only POLICY084,echo "$(if $(CI),::warning file=$$c::,warning: )$$c: the test case did not run (make -C tools/validator test-element shows why)"); \
	if [ -n "$$(ls fleet/*.yaml fleet/hubs/*.yaml 2>/dev/null)" ]; then \
	  $(VALIDATOR) --fixtures-dir fleet --extra-values $(BASELINE) $$skip || failed=1; \
	elif [ ! -d $(FIXTURES) ]; then \
	  echo "nothing rendered: fleet/ has no fleet file (fleet/<cluster>.yaml or fleet/hubs/<hub>.yaml), see https://policystk.io/develop/validation/#what-validate-runs"; \
	fi; \
	exit $$failed

# Renders ELEMENT, turned on, for CLUSTER (default every fixture, or every fleet file where FIXTURES
# doesn't exist) into a new directory, or PREVIEW (relative to tools/validator): <fleet file>/<element>.yaml holds the Policies and
# <element>.evaluated.yaml the objects ACM applies, ACM templates resolved on a cluster holding the
# objects in OBJECTS (a .yaml file or directory), else an empty one. LAYER is a comma-separated list
# of values files layered over the element's cascade for this run, the last winning (not lifecycle's). OBJECTS and LAYER
# are relative to the repository root. Prints both files when CLUSTER is set.
comma := ,
preview: build
	@test -n "$(ELEMENT)" || { echo "usage: make preview ELEMENT=<element> [CLUSTER=<fleet file>] [OBJECTS=<file|dir>] [LAYER=<file>[,<file>...]]"; exit 2; }
	@dir=$${PREVIEW:-$$(mktemp -d)} && mkdir -p "$$dir" && dir=$$(cd "$$dir" && pwd) && \
	enable=$$(mktemp) && trap 'rm -f "$$enable"' EXIT && \
	$(call enable_values,$(ELEMENT)) > "$$enable" && \
	cd $(ROOT) && failed=0; \
	$(VALIDATOR) --extra-values "$(BASELINE),$$enable$(if $(LAYER),$(comma)$(LAYER))" --include-sample-element $(if $(CLUSTER),--cluster $(CLUSTER)) $(if $(OBJECTS),--objects "$(OBJECTS)") \
	  $$([ -d $(FIXTURES) ] || echo --fixtures-dir fleet) --only RENDER000,POLICY081 --render-dir "$$dir" --evaluate || failed=1; \
	find "$$dir" -name '*.yaml' | sort | $(if $(CLUSTER),xargs tail -n +1,cat); \
	exit $$failed

# Fails on any finding, POLICY084 mismatches included, unlike the validate pass.
test-element: build
	@cd $(ROOT) && failed=0; \
	$(call element_tests,--only RENDER000$(comma)POLICY081$(comma)POLICY084 --severity warning,failed=1); \
	[ $$n -gt 0 ] || { echo "no test case under stack/$(or $(ELEMENT),*)/tests/$(or $(CASE),*)/"; failed=$(if $(ELEMENT)$(CASE),1,0); }; \
	exit $$failed

# test reads upstream's test data, which copier leaves out of a copy, so test and ci run upstream only.
ci: lint validate test test-element
