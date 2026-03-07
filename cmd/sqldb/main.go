package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/yast/sql/internal/compiler"
)

func main() {
	fmt.Println("sqldb - SQLite-compatible database engine")
	fmt.Println("Type SQL statements or .exit to quit.")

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

		fmt.Printf("Parsed: %T\n", stmt)
	}
}
