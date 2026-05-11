BINARY  := mcp-telegram
GOOS    := linux
GOARCH  := amd64

.PHONY: build tidy clean

build: tidy
	CGO_ENABLED=0 GOOS=$(GOOS) GOARCH=$(GOARCH) \
		go build -p 1 -ldflags="-s -w" -o $(BINARY) .
	@echo "Built $(BINARY) ($(shell ls -sh $(BINARY) | cut -d' ' -f1))"

tidy:
	go mod tidy

clean:
	rm -f $(BINARY)
