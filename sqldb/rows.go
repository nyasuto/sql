package sqldb

import (
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
)

// Rows is the result of Query. Call Next before each row, and Err after the
// last one:
//
//	defer rows.Close()
//	for rows.Next() {
//		var title string
//		if err := rows.Scan(&title); err != nil { ... }
//	}
//	if err := rows.Err(); err != nil { ... }
//
// The rows are read completely before Query returns, so Err and Close always
// return nil at present. A later version may read them as Next is called.
type Rows struct {
	columns []string
	values  [][]any
	next    int // index of the row after the current one
}

// Columns returns the column names.
func (r *Rows) Columns() []string { return slices.Clone(r.columns) }

// Next moves to the next row, starting with the first. It returns false when
// there are no more rows.
func (r *Rows) Next() bool {
	if r.next >= len(r.values) {
		r.next = len(r.values) + 1
		return false
	}
	r.next++
	return true
}

// Err returns the error that made Next return false, or nil if there were no
// more rows.
func (r *Rows) Err() error { return nil }

// Close ends the reading; Next returns false from then on. Closing twice is
// allowed.
func (r *Rows) Close() error {
	r.next = len(r.values) + 1
	return nil
}

// Scan copies the current row into dest, one pointer per column.
//
// NULL and the empty string are different. NULL can be read into a *any (as
// nil), a pointer to a pointer such as **string (as nil), or a sql.Scanner such
// as *sql.NullString. Reading it into any other type is an error.
//
// A *any receives int64 for INTEGER, string for TEXT and float64 for AVG.
func (r *Rows) Scan(dest ...any) error {
	if r.next == 0 || r.next > len(r.values) {
		return errors.New("sqldb: Scan called without a current row")
	}
	row := r.values[r.next-1]
	if len(dest) != len(row) {
		return fmt.Errorf("sqldb: Scan got %d destinations for %d columns", len(dest), len(row))
	}
	for i, value := range row {
		if err := scanValue(dest[i], value); err != nil {
			return fmt.Errorf("sqldb: column %q: %w", r.columns[i], err)
		}
	}
	return nil
}

func scanValue(dest, value any) error {
	if scanner, ok := dest.(sql.Scanner); ok {
		return scanner.Scan(value)
	}
	ptr := reflect.ValueOf(dest)
	if ptr.Kind() != reflect.Pointer || ptr.IsNil() {
		return fmt.Errorf("destination must be a non-nil pointer, got %T", dest)
	}
	target := ptr.Elem()

	if value == nil {
		if target.Kind() == reflect.Pointer || target.Type() == reflect.TypeFor[any]() {
			target.SetZero()
			return nil
		}
		return fmt.Errorf("cannot store NULL in %s", target.Type())
	}
	if target.Kind() == reflect.Pointer {
		elem := reflect.New(target.Type().Elem())
		if err := scanValue(elem.Interface(), value); err != nil {
			return err
		}
		target.Set(elem)
		return nil
	}
	if target.Type() == reflect.TypeFor[any]() {
		target.Set(reflect.ValueOf(value))
		return nil
	}

	switch v := value.(type) {
	case string:
		if target.Kind() == reflect.String {
			target.SetString(v)
			return nil
		}
	case float64:
		if target.CanFloat() {
			target.SetFloat(v)
			return nil
		}
	case int64:
		return scanInteger(target, v)
	}
	return fmt.Errorf("cannot store %T in %s", value, target.Type())
}

func scanInteger(target reflect.Value, n int64) error {
	switch {
	case target.CanInt() && !target.OverflowInt(n):
		target.SetInt(n)
	case target.CanUint() && n >= 0 && !target.OverflowUint(uint64(n)):
		target.SetUint(uint64(n))
	case target.CanFloat():
		target.SetFloat(float64(n))
	case target.Kind() == reflect.String:
		target.SetString(strconv.FormatInt(n, 10))
	case target.Kind() == reflect.Bool && (n == 0 || n == 1):
		target.SetBool(n == 1)
	default:
		return fmt.Errorf("cannot store %d in %s", n, target.Type())
	}
	return nil
}
