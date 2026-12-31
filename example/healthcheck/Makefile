.PHONY: help build servicea serviceb servicec serviced run-a run-b run-c run-d

help:
	@echo "Available targets:"
	@echo "  make servicea  (or run-a)  - Run servicea (:8081)"
	@echo "  make serviceb  (or run-b)  - Run serviceb (:8082)"
	@echo "  make servicec  (or run-c)  - Run servicec (:8083)"
	@echo "  make serviced  (or run-d)  - Run serviced (:8084)"
	@echo "  make build                 - Build all example services"

servicea run-a:
	cd servicea && go run .

serviceb run-b:
	cd serviceb && go run .

servicec run-c:
	cd servicec && go run .

serviced run-d:
	cd serviced && go run .

build:
	@tmpbin=$$(mktemp -d); \
	trap 'rm -rf "$$tmpbin"' EXIT; \
	for dir in servicea serviceb servicec serviced; do \
		echo "==> Building $$dir"; \
		(cd "$$dir" && go build -o "$$tmpbin/" ./...) || exit 1; \
	done
