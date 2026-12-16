.DEFAULT_GOAL := help

MODULE = $(shell go list -m)
VERSION ?= $(shell git describe --tags --always --dirty --match=v* 2> /dev/null || echo "1.0.0")
PACKAGES = $(shell go list ./... | grep -v /vendor/)
LDFLAGS := -ldflags "-X main.Version=${VERSION}"
GOBIN ?= $(shell go env GOBIN)
GO_BIN = $(if $(GOBIN),$(GOBIN),$(shell go env GOPATH | cut -d: -f1)/bin)
BINARY ?= tsl-tool-linux-amd64
TAG ?= $(VERSION)
DIR ?= dist

.PHONY: install-deps-ubuntu
install-deps-ubuntu: ## install Ubuntu Go, test and lint dependencies
	sudo apt-get update
	sudo apt-get install -y build-essential libsofthsm2-dev softhsm2 opensc xmlsec1 openssl jq python3-cryptography xsltproc shellcheck
	@set -e; if ! command -v go >/dev/null 2>&1; then \
		sudo apt-get install -y golang-go; \
		if [ -z "$$(cd / && go env GOTOOLCHAIN 2>/dev/null)" ]; then \
			sudo apt-get install -y golang-1.21-go; \
			sudo ln -s /usr/lib/go-1.21/bin/go /usr/local/bin/go; \
		fi; \
	fi
	@test -n "$$(cd / && go env GOTOOLCHAIN 2>/dev/null)" || { echo "Go 1.21 or newer is required for automatic toolchain selection" >&2; exit 1; }
	go install github.com/securego/gosec/v2/cmd/gosec@latest
	go install honnef.co/go/tools/cmd/staticcheck@latest

.PHONY: install-go-test-coverage
install-go-test-coverage: ## install the coverage checker
	go install github.com/vladopajic/go-test-coverage/v2@latest

.PHONY: coverage-profile
coverage-profile: ## generate cover.out
	go test -tags softhsm ./... -coverprofile=./cover.out -covermode=atomic -coverpkg=./...

.PHONY: check-coverage
check-coverage: install-go-test-coverage coverage-profile ## generate and check coverage
	"$(GO_BIN)/go-test-coverage" --config=./.testcoverage.yml

.PHONY: default
default: build ## build the default binary

# generate help info from comments: thanks to https://marmelab.com/blog/2016/02/29/auto-documented-makefile.html
.PHONY: help
help: ## help information about make commands
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | sort | awk 'BEGIN {FS = ":.*?## "}; {printf "\033[36m%-30s\033[0m %s\n", $$1, $$2}'

.PHONY: test
test: ## run the Go tests
	go test -tags softhsm -v ./...

.PHONY: build
build: tsl-tool ## build tsl-tool binary

.PHONY: tsl-tool
tsl-tool: ## build the tsl-tool binary
	go build ${LDFLAGS} -o tsl-tool -a cmd/tsl-tool/main.go

.PHONY: release-build
release-build: ## build a release binary and check its baseline ISA
	go build ${LDFLAGS} -o "$(BINARY)" ./cmd/tsl-tool
	$(MAKE) check-baseline-isa BINARY="$(BINARY)"

.PHONY: check-baseline-isa
check-baseline-isa: ## check a binary's baseline instruction set
	scripts/check-baseline-isa.sh "$(BINARY)"

.PHONY: publish-release
publish-release: ## create or update a GitHub release from DIR for TAG
	scripts/publish-release.sh "$(TAG)" "$(DIR)"

.PHONY: test-trust-lists
test-trust-lists: ## build tsl-tool and test the trust-list scripts with SoftHSM2
	go build -o tsl-tool ./cmd/tsl-tool
	scripts/trust-lists/test.sh ./tsl-tool

.PHONY: govulncheck
govulncheck: ## install and run govulncheck
	go install golang.org/x/vuln/cmd/govulncheck@v1.9.0
	"$(GO_BIN)/govulncheck" ./...

.PHONY: lint
lint: gosec staticcheck ## run Go security and static analysis

.PHONY: shellcheck
shellcheck: ## lint shell scripts
	shellcheck scripts/*.sh scripts/trust-lists/*.sh

.PHONY: clean
clean: ## remove temporary files
	go clean
	rm -f *.out *.log tsl-tool

.PHONY: realclean
realclean: ## remove generated files - requires "make gen"
	rm -f pkg/etsi119612/*.xsd.go
	rm -f pkg/etsi119602/xmltypes/*.xsd.go

# horrid
.PHONY: gen
gen: gen-tsl gen-lote ## generate code from xsd

.PHONY: gen-tsl
gen-tsl: ## generate TS 119 612 (TSL) types from xsd
	xgen -i xsd2024 -o pkg/etsi119612 -l Go -p etsi119612
	sed -i 's/xml:lang/lang/g' pkg/etsi119612/*.xsd.go
	sed -i 's/tsl://g' pkg/etsi119612/*.xsd.go
	sed -i 's/*NonEmptyNormalizedString/*NonEmptyNormalizedString `xml:",chardata"`/g' pkg/etsi119612/*.xsd.go
	sed -i 's/*NonEmptyString/*NonEmptyString `xml:",chardata"`/g' pkg/etsi119612/*.xsd.go

.PHONY: gen-lote
gen-lote: ## generate TS 119 602 (LoTE) XML types from xsd
	xgen -i xsd_lote -o pkg/etsi119602/xmltypes -l Go -p xmltypes
	# xml:lang is in the XML namespace; a bare "lang,attr" tag marshals as an unqualified lang attribute.
	sed -i 's|xml:"xml:lang,attr"|xml:"http://www.w3.org/XML/1998/namespace lang,attr"|g' pkg/etsi119602/xmltypes/*.xsd.go
	sed -i 's/lote://g' pkg/etsi119602/xmltypes/*.xsd.go
	sed -i 's/tie://g' pkg/etsi119602/xmltypes/*.xsd.go
	sed -i 's/*NonEmptyNormalizedString/*NonEmptyNormalizedString `xml:",chardata"`/g' pkg/etsi119602/xmltypes/*.xsd.go
	sed -i 's/*NonEmptyString/*NonEmptyString `xml:",chardata"`/g' pkg/etsi119602/xmltypes/*.xsd.go
	sed -i '/^type AnyType struct {/{n;s/^}$$/\tContent string `xml:",chardata"`\n}/}' pkg/etsi119602/xmltypes/1960201_xsd_schema.xsd.go

.PHONY: gosec
gosec: ## run gosec
	$(info Run gosec)
	# G107 is excluded because where http.Get(url) is used the url can't be a constant.
	PATH="$(GO_BIN):$$PATH" gosec -exclude=G107 -color -nosec -tests ./...

.PHONY: staticcheck
staticcheck: ## run staticcheck
	$(info Run staticcheck)
	PATH="$(GO_BIN):$$PATH" staticcheck ./...


.PHONY: vscode
vscode: ## install development tools
	$(info Install APT packages)
	sudo apt-get update && sudo apt-get install -y \
		protobuf-compiler \
		netcat-openbsd
	$(info Install go packages)
	go install golang.org/x/tools/cmd/deadcode@latest && \
	go install github.com/securego/gosec/v2/cmd/gosec@latest && \
	go install honnef.co/go/tools/cmd/staticcheck@latest
	go install github.com/xuri/xgen/cmd/xgen@latest
