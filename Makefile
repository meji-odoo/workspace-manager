-include .dev.local.mk

APP := odoo-workspace-manager
VERSION ?= 0.10.1
GO ?= go
WAILS ?= $(shell $(GO) env GOPATH)/bin/wails
DESKTOP_TAGS := desktop,production,webkit2_41
PACKAGE := build/$(APP)_$(VERSION)_$(shell dpkg --print-architecture).deb

.PHONY: setup dev build test lint package clean install uninstall desktop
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
	CGO_ENABLED=1 $(GO) build -tags $(DESKTOP_TAGS) -trimpath -ldflags "-X $(APP)/internal/manager.Version=$(VERSION)" -o build/bin/$(APP) .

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

# Registers the launcher and icon for the current user, so GNOME shows the app's icon in the dock
# and Alt+Tab when it runs from build/bin (make dev or make build) instead of the installed package.
DESKTOP_DIR := $(HOME)/.local/share/applications
ICON_DIR := $(HOME)/.local/share/icons/hicolor
desktop:
	install -Dm0644 packaging/$(APP).png "$(ICON_DIR)/256x256/apps/$(APP).png"
	install -Dm0644 packaging/$(APP).svg "$(ICON_DIR)/scalable/apps/$(APP).svg"
	sed "s|^Exec=.*|Exec=$(CURDIR)/build/bin/$(APP)|" packaging/$(APP).desktop > "$(DESKTOP_DIR)/$(APP).desktop"
	-gtk-update-icon-cache -q -t "$(ICON_DIR)"
	-update-desktop-database -q "$(DESKTOP_DIR)"
