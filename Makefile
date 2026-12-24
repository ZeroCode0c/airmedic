VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)
BIN     := bin/airmedic
WEB_SRC := $(shell find web/src web/index.html web/package.json web/vite.config.ts -type f 2>/dev/null)

.PHONY: all build web test test-race vet fmt-check web-check check cross install clean

all: build

# The dashboard is built once and embedded; Go alone can build without it (placeholder page).
webui/dist/index.html: $(WEB_SRC)
	npm --prefix web ci
	npm --prefix web run build
	find webui/dist -mindepth 1 ! -name .gitkeep -exec rm -rf {} +
	cp -r web/dist/. webui/dist/

web: webui/dist/index.html

build: web
	CGO_ENABLED=0 go build -trimpath -ldflags '$(LDFLAGS)' -o $(BIN) ./cmd/airmedic

test:
	go test ./...

test-race:
	go test -race ./...

vet:
	go vet ./...
	GOOS=darwin go vet ./...
	GOOS=windows go vet ./...

fmt-check:
	@test -z "$$(gofmt -l cmd internal i18n webui)" || (gofmt -l cmd internal i18n webui; exit 1)

web-check:
	npm --prefix web ci
	npm --prefix web run check

# What CI runs.
check: fmt-check vet test-race web-check build

cross: web
	for t in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64; do \
	  os=$${t%/*}; arch=$${t#*/}; ext=; [ $$os = windows ] && ext=.exe; \
	  CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -ldflags '$(LDFLAGS)' \
	    -o dist/airmedic-$$os-$$arch$$ext ./cmd/airmedic || exit 1; \
	done

install: build
	install -Dm755 $(BIN) $(DESTDIR)$(or $(PREFIX),$(HOME)/.local)/bin/airmedic

clean:
	rm -rf bin dist web/dist
	find webui/dist -mindepth 1 ! -name .gitkeep -exec rm -rf {} +
