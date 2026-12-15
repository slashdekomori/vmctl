# Static binaries; dependencies are vendored, so no network is needed to build.
LDFLAGS := -s -w

.PHONY: build build-arm64 test clean
build:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/vmctl-linux-amd64 .
build-arm64:
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/vmctl-linux-arm64 .
test:
	go vet . && go test .
clean:
	rm -f dist/vmctl-*
