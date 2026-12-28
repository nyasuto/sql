package vm

import (
	"cmp"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/nyasuto/sql/internal/compiler"
	"github.com/nyasuto/sql/internal/storage"
)

// operand is one side of a condition in a WHERE clause.
type operand struct {
	colType  string // type of the column, "" for a literal
	isNull   bool
	isNumber bool
	number   float64 // exact for every INTEGER, which has 32 bits
	str      string  // the value as written, "" for an INTEGER column
}

// text returns the value as text, also for numbers.
func (o operand) text() string {
	if o.isNumber && o.str == "" {
		return strconv.FormatInt(int64(o.number), 10)
	}
	return o.str
}

func resolveOperand(schema *storage.Schema, row *storage.Row, expr compiler.Expression) (operand, error) {
	switch e := expr.(type) {
	case *compiler.IdentExpr:
		idx := findColumn(schema, e.Name)
		if idx < 0 {
			return operand{}, fmt.Errorf("unknown column %q", e.Name)
		}
		value := row.Values[idx]
		switch {
		case value.IsNull:
			return operand{isNull: true}, nil
		case value.Type == storage.ColumnTypeInt:
			return operand{colType: value.Type, isNumber: true, number: float64(value.IntVal)}, nil
		default:
			return operand{colType: value.Type, str: value.StrVal}, nil
		}
	case *compiler.IntegerLiteral:
		text := integerText(e)
		number, _ := parseNumber(text)
		return operand{isNumber: true, number: number, str: text}, nil
	case *compiler.StringLiteral:
		return operand{str: e.Value}, nil
	case *compiler.NullLiteral:
		return operand{isNull: true}, nil
	default:
		return operand{}, fmt.Errorf("unsupported expression in comparison: %T", expr)
	}
}

// compareOperands compares two operands that are not NULL, by the rules of
// SQLite (https://www.sqlite.org/datatype3.html#comparisons): the type of a
// column decides how the other side is read, so that n < '10' compares numbers
// if n is INTEGER and text if it is TEXT. Text that is not a number is greater
// than every number.
func compareOperands(a, b operand) int {
	switch {
	case a.colType == storage.ColumnTypeInt || b.colType == storage.ColumnTypeInt:
		a, b = a.toNumber(), b.toNumber()
	case a.colType == storage.ColumnTypeText || b.colType == storage.ColumnTypeText:
		a.isNumber, b.isNumber = false, false
	}

	switch {
	case a.isNumber && b.isNumber:
		return cmp.Compare(a.number, b.number)
	case a.isNumber:
		return -1
	case b.isNumber:
		return 1
	default:
		return cmp.Compare(a.text(), b.text())
	}
}

// toNumber reads text as a number if it looks like one.
func (o operand) toNumber() operand {
	if !o.isNumber {
		o.number, o.isNumber = parseNumber(o.str)
	}
	return o
}

func parseNumber(s string) (float64, bool) {
	if n, err := strconv.ParseInt(s, 10, 32); err == nil {
		return float64(n), true // the usual case, and faster
	}
	s = strings.Trim(s, " \t\n\v\f\r")
	if strings.Trim(s, "+-.0123456789eE") != "" {
		return 0, false // ParseFloat also reads "inf", "nan" and "0x1p-2"
	}
	n, err := strconv.ParseFloat(s, 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		return 0, false
	}
	return n, true
}

// integerText returns the value of an integer literal as text, without the
// leading zeros that 007 may have in SQL.
func integerText(lit *compiler.IntegerLiteral) string {
	if text := strings.TrimLeft(lit.Value, "0"); text != "" {
		return text
	}
	return "0"
}
