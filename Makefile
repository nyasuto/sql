.PHONY: build test test-compare benchmark quality fmt lint clean

build:
	go build -o bin/sqldb ./cmd/sqldb/

test:
	go test ./...

test-compare:
	go test -v -run TestCompare ./internal/testutil/

benchmark:
	go test -bench=. -benchmem -timeout 30m ./internal/testutil/

quality: test fmt lint

fmt:
	@test -z "$$(gofmt -l .)" || (echo "gofmt failed:"; gofmt -l .; exit 1)

lint:
	golangci-lint run ./...

clean:
	rm -rf bin/
