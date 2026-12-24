.PHONY: install build test typecheck check clean

install:
	npm ci
	npm --prefix web ci

build:
	npm --prefix web run build
	npx tsc

test:
	npx vitest run

typecheck:
	npx tsc --noEmit

# What CI runs.
check: typecheck test
	npm --prefix web run check
	$(MAKE) build

clean:
	rm -rf dist web/dist coverage
