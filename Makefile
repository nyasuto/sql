.PHONY: build test test-safety test-compare benchmark quality fmt lint clean

SAFETY_TESTS = ^(TestKillDuringWrites|TestCrashDuringCommit|TestFailedCommitIsRestoredOnReopen|TestCloseRollsBackOpenTransaction|TestFailedExecChangesNothing|TestConcurrentLoans|TestCreateTableAfterPageSplits|TestInsertRowsOfMixedSizes|TestTableWithoutPrimaryKey|TestRollbackDropTable|TestInsertConvertsToColumnType)$$

build:
	go build -o bin/sqldb ./cmd/sqldb/

test:
	go test ./...

# 強制終了やデータ消失の再現テストだけを、名前つきで表示する
test-safety:
	go test -v -race -count=1 -run '$(SAFETY_TESTS)' ./sqldb ./internal/storage ./internal/vm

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
