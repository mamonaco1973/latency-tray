# latency-tray build. Everything cross-compiles from Linux with CGO disabled.

VERSION ?= 0.1.0
APP     := latency-tray
PKG     := ./cmd/$(APP)
GO      ?= go

export CGO_ENABLED := 0

LDFLAGS := -H windowsgui -X main.version=$(VERSION)
BUILD   := $(GO) build -trimpath -ldflags "$(LDFLAGS)"

.PHONY: all build build-windows-amd64 build-windows-arm64 winres icon test lint sign-stub clean

all: lint test build

build: build-windows-amd64 build-windows-arm64

# Windows resources (icon, version info, asInvoker manifest) as .syso files
# that go build links in automatically. Generated, not committed.
winres:
	$(GO) tool go-winres make --in $(PKG)/winres/winres.json --out $(PKG)/rsrc \
		--arch amd64,arm64 --product-version $(VERSION).0 --file-version $(VERSION).0

build-windows-amd64: winres
	GOOS=windows GOARCH=amd64 $(BUILD) -o dist/$(APP)-windows-amd64.exe $(PKG)

build-windows-arm64: winres
	GOOS=windows GOARCH=arm64 $(BUILD) -o dist/$(APP)-windows-arm64.exe $(PKG)

# Regenerate the exe icon PNG from the tray icon code.
icon:
	$(GO) run ./tools/genicon $(PKG)/winres/icon.png

test:
	$(GO) test -count=1 ./...

# gofmt + go vet for the host and both Windows targets. No extra linters,
# so nothing beyond the Go toolchain is needed.
lint:
	@out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi
	$(GO) vet ./...
	GOOS=windows GOARCH=amd64 $(GO) vet ./...
	GOOS=windows GOARCH=arm64 $(GO) vet ./...

# Code signing is out of scope for v0.1. This target documents the intended
# commands and signs nothing. See README "Allowlisting".
sign-stub:
	@echo "Not signing (v0.1). When a certificate is available, one of:"
	@echo "  osslsigncode sign -pkcs11module <module> -certs cert.pem -key <key-uri> \\"
	@echo "      -n $(APP) -t http://timestamp.digicert.com -h sha256 \\"
	@echo "      -in dist/$(APP)-windows-amd64.exe -out dist/$(APP)-windows-amd64-signed.exe"
	@echo "  jsign --storetype <PKCS11|AZUREKEYVAULT|...> --keystore <...> --alias <...> \\"
	@echo "      --tsaurl http://timestamp.digicert.com dist/$(APP)-windows-*.exe"
	@echo "Then verify on Windows: Get-AuthenticodeSignature .\\$(APP)-windows-amd64.exe"

clean:
	rm -f dist/$(APP)-windows-amd64.exe dist/$(APP)-windows-arm64.exe
	rm -f cmd/$(APP)/rsrc_windows_amd64.syso cmd/$(APP)/rsrc_windows_arm64.syso
