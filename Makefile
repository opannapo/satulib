LIB_MODS := $(shell find lib -name go.mod 2>/dev/null | sort)
EXAMPLE_MODS := $(shell find example -name go.mod 2>/dev/null | sort)
ALL_MODS := $(LIB_MODS) $(EXAMPLE_MODS)

.PHONY: help test vet fmt fmt-check build-examples ci

help:
	@echo "Available targets:"
	@echo "  make test            - Run unit tests (-race) for all modules under lib/"
	@echo "  make vet             - Run go vet across all modules (lib/ and example/)"
	@echo "  make fmt             - Format all Go files with gofmt"
	@echo "  make fmt-check       - Verify all Go files are formatted with gofmt"
	@echo "  make build-examples  - Build all modules under example/"
	@echo "  make ci              - Run fmt-check, vet, test, and build-examples"

test:
	@for mod in $(LIB_MODS); do \
		dir=$$(dirname "$$mod"); \
		echo "==> Testing $$dir"; \
		(cd "$$dir" && go test -v -race ./...) || exit 1; \
	done

vet:
	@for mod in $(ALL_MODS); do \
		dir=$$(dirname "$$mod"); \
		echo "==> Vetting $$dir"; \
		(cd "$$dir" && go vet ./...) || exit 1; \
	done

fmt:
	gofmt -w .

fmt-check:
	@unformatted=$$(gofmt -l .); \
	if [ -n "$$unformatted" ]; then \
		echo "The following files are not formatted with gofmt:"; \
		echo "$$unformatted"; \
		exit 1; \
	fi

build-examples:
	@tmpbin=$$(mktemp -d); \
	trap 'rm -rf "$$tmpbin"' EXIT; \
	for mod in $(EXAMPLE_MODS); do \
		dir=$$(dirname "$$mod"); \
		echo "==> Building $$dir"; \
		(cd "$$dir" && go build -o "$$tmpbin/" ./...) || exit 1; \
	done

ci: fmt-check vet test build-examples
