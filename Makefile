SHELL := /bin/bash

.PHONY: build test vet tidy run-harvest run-check clean

build:
	go build -o bin/proxyharvest ./cmd/proxyharvest
	go build -o bin/proxycheck ./cmd/proxycheck

test:
	go test ./...

vet:
	go vet ./...

tidy:
	go mod tidy

run-harvest:
	go run ./cmd/proxyharvest \
		--protocols http,https,socks4,socks5 \
		--max-collect 50000 \
		--max-per-protocol 15000 \
		--fetch-workers 64 \
		--source-timeout 12s \
		--source-fail-threshold 3 \
		--source-cooldown 12h \
		--prefilter-timeout 1800ms \
		--prefilter-workers 200 \
		--prefilter-profile fast \
		--prefilter-min-pass 1 \
		--targets-file configs/targets.json \
		--sources-file configs/sources.json

run-check:
	go run ./cmd/proxycheck \
		--mode strict \
		--workers 300 \
		--max-eval 2000 \
		--connect-timeout 1800ms \
		--request-timeout 4500ms \
		--min-pass 2 \
		--max-latency 4500ms \
		--stability-retries 2 \
		--stability-gap 2s \
		--adaptive-min-pass 1 \
		--adaptive-max-latency 12s \
		--adaptive-no-stability \
		--targets-file configs/targets.json

clean:
	rm -rf bin
