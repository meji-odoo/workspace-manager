-include .dev.local.mk

APP := odoo-workspace-manager
VERSION ?= 0.1.0
GO ?= go
WAILS ?= $(shell $(GO) env GOPATH)/bin/wails
DESKTOP_TAGS := desktop,production,webkit2_41
PACKAGE := build/$(APP)_$(VERSION)_$(shell dpkg --print-architecture).deb

.PHONY: setup dev build test lint package clean install uninstall
setup:
	$(GO) mod download
	$(GO) install github.com/wailsapp/wails/v2/cmd/wails@v2.10.2
	npm --prefix frontend ci

dev:
	test -f frontend/dist/index.html || npm --prefix frontend run build
	$(WAILS) dev -tags webkit2_41

build:
	npm --prefix frontend run build
	mkdir -p build/bin
	CGO_ENABLED=1 $(GO) build -tags $(DESKTOP_TAGS) -trimpath -o build/bin/$(APP) .

test:
	$(GO) test -race ./internal/...
	npm --prefix frontend test

lint:
	test -z "$$(gofmt -l main.go internal)"
	$(GO) vet ./internal/...
	npm --prefix frontend run lint
	npm --prefix frontend run typecheck

package: build
	bash packaging/deb.sh "$(VERSION)" "build/bin/$(APP)" "$(PACKAGE)"

clean:
	$(GO) clean
	test ! -e build/bin/$(APP) || unlink build/bin/$(APP)
	test ! -e "$(PACKAGE)" || unlink "$(PACKAGE)"

install: package
	sudo apt install "./$(PACKAGE)"

uninstall:
	sudo apt remove $(APP)
