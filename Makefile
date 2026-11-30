.PHONY: build test

build:
	go build -o lc-cli .

test:
	go test ./...
