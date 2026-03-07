.PHONY: build test benchmark quality fmt lint clean

build:
	go build -o bin/sqldb ./cmd/sqldb/

test:
	go test ./...

benchmark:
	go test -bench=. -benchmem ./...

quality: test fmt lint

fmt:
	@test -z "$$(gofmt -l .)" || (echo "gofmt failed:"; gofmt -l .; exit 1)

lint:
	golangci-lint run ./...

clean:
	rm -rf bin/
