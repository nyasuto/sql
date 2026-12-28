package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/nyasuto/sql/internal/compiler"
	"github.com/nyasuto/sql/internal/storage"
	"github.com/nyasuto/sql/internal/vm"
)

func main() {
	fmt.Println("sqldb - SQLite-compatible database engine")
	fmt.Println("Type SQL statements or .exit to quit.")

	var pager *storage.Pager
	var err error

	if len(os.Args) > 1 {
		pager, err = storage.OpenPager(os.Args[1])
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error opening database: %v\n", err)
			os.Exit(1)
		}
		defer func() { _ = pager.Close() }()
	} else {
		pager = storage.NewMemoryPager()
	}

	engine, err := vm.New(pager)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error initializing database: %v\n", err)
		os.Exit(1)
	}
	scanner := bufio.NewScanner(os.Stdin)

	for {
		fmt.Print("sqldb> ")
		if !scanner.Scan() {
			break
		}

		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		if strings.HasPrefix(line, ".") {
			if line == ".exit" {
				fmt.Println("Bye!")
				return
			}
			fmt.Printf("Unknown command: %s\n", line)
			continue
		}

		p := compiler.NewParser(line)
		stmt, err := p.Parse()
		if err != nil {
			fmt.Printf("Error: %v\n", err)
			continue
		}

		result, err := engine.Execute(stmt)
		if err != nil {
			fmt.Printf("Error: %v\n", err)
			continue
		}

		if result.Message != "" {
			fmt.Println(result.Message)
		}

		if len(result.Rows) > 0 {
			fmt.Println(strings.Join(result.Columns, "|"))
			for _, row := range result.Rows {
				fmt.Println(strings.Join(row, "|"))
			}
		}
	}
}
