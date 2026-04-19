.PHONY: build run test tidy clean rl-audit latency

BIN := bin/server

build:
	@mkdir -p bin data
	go build -o $(BIN) ./cmd/server

run: build
	./$(BIN)

test:
	go test ./... -count=1

tidy:
	go mod tidy

clean:
	rm -rf bin data

# Scans structured logs (piped from a running server) for any rate-limit violation.
# Usage: ./bin/server 2>&1 | tee server.log ; make rl-audit
rl-audit:
	@echo "Scanning server.log for rate-limit violations..."
	@awk '/"rl.acquired"/ { \
		if (match($$0, /"c1s":([0-9]+)/, a) && a[1]+0 > 2) print "VIOLATION 1s: " $$0; \
		if (match($$0, /"c1m":([0-9]+)/, a) && a[1]+0 > 50) print "VIOLATION 1m: " $$0; \
		if (match($$0, /"c1h":([0-9]+)/, a) && a[1]+0 > 300) print "VIOLATION 1h: " $$0; \
	}' server.log || true
	@echo "done."

latency:
	go test ./tests -run TestAPILatency -v
