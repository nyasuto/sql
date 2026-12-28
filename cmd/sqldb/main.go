package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/nyasuto/sql/internal/compiler"
	"github.com/nyasuto/sql/internal/storage"
	"github.com/nyasuto/sql/internal/vm"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// run executes the statements read from in, one per line, and returns the exit
// code.
func run(args []string, in io.Reader, out, errOut io.Writer) (code int) {
	printf := func(format string, a ...any) { _, _ = fmt.Fprintf(out, format, a...) }
	printf("sqldb - SQLite-compatible database engine\n")
	printf("Type SQL statements or .exit to quit.\n")

	var pager *storage.Pager
	var err error

	if len(args) > 0 {
		pager, err = storage.OpenPager(args[0])
		if err != nil {
			_, _ = fmt.Fprintf(errOut, "Error opening database: %v\n", err)
			return 1
		}
		defer func() {
			// Changes made outside a transaction are written here.
			if err := pager.Close(); err != nil {
				_, _ = fmt.Fprintf(errOut, "Error saving database: %v\n", err)
				code = 1
			}
		}()
	} else {
		pager = storage.NewMemoryPager()
	}

	engine, err := vm.New(pager)
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "Error initializing database: %v\n", err)
		return 1
	}
	scanner := bufio.NewScanner(in)

	for {
		printf("sqldb> ")
		if !scanner.Scan() {
			break
		}

		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		if strings.HasPrefix(line, ".") {
			if line == ".exit" {
				printf("Bye!\n")
				return 0
			}
			printf("Unknown command: %s\n", line)
			continue
		}

		p := compiler.NewParser(line)
		stmt, err := p.Parse()
		if err != nil {
			printf("Error: %v\n", err)
			continue
		}

		result, err := engine.Execute(stmt)
		if err != nil {
			printf("Error: %v\n", err)
			continue
		}

		if result.Message != "" {
			printf("%s\n", result.Message)
		}

		if len(result.Rows) > 0 {
			printf("%s\n", strings.Join(result.Columns, "|"))
			for _, row := range result.Rows {
				printf("%s\n", strings.Join(row, "|"))
			}
		}
	}
	return 0
}
