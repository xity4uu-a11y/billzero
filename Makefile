VERSION ?= 1.0.0
LDFLAGS := -s -w -X github.com/xity4uu-a11y/billzero/internal/cli.Version=$(VERSION)

.PHONY: test vet build release-binaries validate-plugins clean

vet:
	CGO_ENABLED=0 go vet ./...

test: vet
	CGO_ENABLED=0 go test -v -count=1 ./...

validate-plugins:
	node scripts/validate-plugins.mjs

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o billzero ./cmd/billzero

release-binaries:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/billzero-windows-amd64.exe ./cmd/billzero
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/billzero-linux-amd64 ./cmd/billzero
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/billzero-darwin-arm64 ./cmd/billzero
	cd dist && sha256sum billzero-windows-amd64.exe billzero-linux-amd64 billzero-darwin-arm64 > SHA256SUMS.txt

clean:
	rm -rf dist billzero billzero.exe
