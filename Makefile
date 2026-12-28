.PHONY: build test test-safety test-compare benchmark quality fmt lint clean

build:
	go build -o bin/sqldb ./cmd/sqldb/

test:
	go test ./...

# データの消失、上書き、破損を防ぐテストだけを、名前つきで表示する。
# 名前を TestSafety で始めたテストが対象になる。
test-safety:
	go test -v -race -count=1 -run '^TestSafety' ./...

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
