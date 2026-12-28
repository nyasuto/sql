package sqldb

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"reflect"
	"strconv"

	"github.com/nyasuto/sql/internal/compiler"
)

// parseExec parses a statement for Exec.
func parseExec(query string, args []any) (compiler.Statement, error) {
	stmt, err := parse(query, args)
	if err != nil {
		return nil, err
	}
	switch stmt.(type) {
	case *compiler.SelectStatement:
		return nil, errors.New("sqldb: use Query to run SELECT")
	case *compiler.BeginStatement, *compiler.CommitStatement, *compiler.RollbackStatement:
		return nil, errors.New("sqldb: use Begin, Commit and Rollback to control transactions")
	}
	return stmt, nil
}

// parseQuery parses a statement for Query.
func parseQuery(query string, args []any) (compiler.Statement, error) {
	stmt, err := parse(query, args)
	if err != nil {
		return nil, err
	}
	if _, ok := stmt.(*compiler.SelectStatement); !ok {
		return nil, errors.New("sqldb: Query only runs SELECT, use Exec")
	}
	return stmt, nil
}

func parse(query string, args []any) (compiler.Statement, error) {
	literals := make([]compiler.Expression, len(args))
	for i, arg := range args {
		literal, err := toLiteral(arg)
		if err != nil {
			return nil, fmt.Errorf("sqldb: argument %d: %w", i+1, err)
		}
		literals[i] = literal
	}
	stmt, err := compiler.NewParser(query, literals...).Parse()
	if err != nil {
		return nil, fmt.Errorf("sqldb: %w", err)
	}
	return stmt, nil
}

func toLiteral(arg any) (compiler.Expression, error) {
	if valuer, ok := arg.(driver.Valuer); ok {
		if v := reflect.ValueOf(arg); v.Kind() == reflect.Pointer && v.IsNil() {
			return &compiler.NullLiteral{}, nil
		}
		value, err := valuer.Value()
		if err != nil {
			return nil, err
		}
		arg = value
	}
	if arg == nil {
		return &compiler.NullLiteral{}, nil
	}

	v := reflect.ValueOf(arg)
	switch v.Kind() {
	case reflect.String:
		return &compiler.StringLiteral{Value: v.String()}, nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return &compiler.IntegerLiteral{Value: strconv.FormatInt(v.Int(), 10)}, nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return &compiler.IntegerLiteral{Value: strconv.FormatUint(v.Uint(), 10)}, nil
	case reflect.Bool:
		if v.Bool() {
			return &compiler.IntegerLiteral{Value: "1"}, nil
		}
		return &compiler.IntegerLiteral{Value: "0"}, nil
	default:
		return nil, fmt.Errorf("unsupported type %T", arg)
	}
}
