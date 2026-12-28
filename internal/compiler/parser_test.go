package compiler

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseSelect(t *testing.T) {
	tests := []struct {
		input     string
		tableName string
		numCols   int
		hasWhere  bool
	}{
		{"SELECT * FROM users", "users", 1, false},
		{"SELECT id, name FROM users", "users", 2, false},
		{"SELECT id FROM users WHERE id = 1", "users", 1, true},
		{"select * from users;", "users", 1, false},
	}

	for _, tt := range tests {
		p := NewParser(tt.input)
		stmt, err := p.Parse()
		if err != nil {
			t.Errorf("Parse(%q) error: %v", tt.input, err)
			continue
		}

		sel, ok := stmt.(*SelectStatement)
		if !ok {
			t.Errorf("Parse(%q) expected *SelectStatement, got %T", tt.input, stmt)
			continue
		}

		if sel.TableName != tt.tableName {
			t.Errorf("Parse(%q) table = %q, want %q", tt.input, sel.TableName, tt.tableName)
		}
		if len(sel.Columns) != tt.numCols {
			t.Errorf("Parse(%q) columns = %d, want %d", tt.input, len(sel.Columns), tt.numCols)
		}
		if (sel.Where != nil) != tt.hasWhere {
			t.Errorf("Parse(%q) hasWhere = %v, want %v", tt.input, sel.Where != nil, tt.hasWhere)
		}
	}
}

func TestParseSelectWhere(t *testing.T) {
	p := NewParser("SELECT id FROM users WHERE id = 1")
	stmt, err := p.Parse()
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}

	sel := stmt.(*SelectStatement)
	bin, ok := sel.Where.(*BinaryExpr)
	if !ok {
		t.Fatalf("expected *BinaryExpr, got %T", sel.Where)
	}

	ident, ok := bin.Left.(*IdentExpr)
	if !ok || ident.Name != "id" {
		t.Errorf("left = %v, want IdentExpr{id}", bin.Left)
	}
	if bin.Op != TokenEquals {
		t.Errorf("op = %d, want TokenEquals", bin.Op)
	}
	lit, ok := bin.Right.(*IntegerLiteral)
	if !ok || lit.Value != "1" {
		t.Errorf("right = %v, want IntegerLiteral{1}", bin.Right)
	}
}

func TestParseSelectWhereAnd(t *testing.T) {
	p := NewParser("SELECT * FROM users WHERE id = 1 AND name = 'Alice'")
	stmt, err := p.Parse()
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}

	sel := stmt.(*SelectStatement)
	bin, ok := sel.Where.(*BinaryExpr)
	if !ok {
		t.Fatalf("expected *BinaryExpr, got %T", sel.Where)
	}
	if bin.Op != TokenAnd {
		t.Errorf("op = %d, want TokenAnd", bin.Op)
	}
}

func TestParseInsert(t *testing.T) {
	p := NewParser("INSERT INTO users (id, name, email) VALUES (1, 'Alice', 'alice@example.com')")
	stmt, err := p.Parse()
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}

	ins, ok := stmt.(*InsertStatement)
	if !ok {
		t.Fatalf("expected *InsertStatement, got %T", stmt)
	}

	if ins.TableName != "users" {
		t.Errorf("table = %q, want 'users'", ins.TableName)
	}
	if len(ins.Columns) != 3 {
		t.Errorf("columns = %d, want 3", len(ins.Columns))
	}
	if len(ins.Values) != 3 {
		t.Errorf("values = %d, want 3", len(ins.Values))
	}
}

func TestParseCreateTable(t *testing.T) {
	p := NewParser("CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT, email TEXT)")
	stmt, err := p.Parse()
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}

	create, ok := stmt.(*CreateTableStatement)
	if !ok {
		t.Fatalf("expected *CreateTableStatement, got %T", stmt)
	}

	if create.TableName != "users" {
		t.Errorf("table = %q, want 'users'", create.TableName)
	}
	if len(create.Columns) != 3 {
		t.Errorf("columns = %d, want 3", len(create.Columns))
	}
	if !create.Columns[0].PrimaryKey {
		t.Error("expected first column to be PRIMARY KEY")
	}
	if create.Columns[0].Type != "INTEGER" {
		t.Errorf("column[0].Type = %q, want 'INTEGER'", create.Columns[0].Type)
	}
	if create.Columns[1].Type != "TEXT" {
		t.Errorf("column[1].Type = %q, want 'TEXT'", create.Columns[1].Type)
	}
}

func TestParseFunctionCall(t *testing.T) {
	tests := []struct {
		input    string
		funcName string
		numArgs  int
		isStar   bool // first arg is *
	}{
		{"SELECT COUNT(*) FROM users", "COUNT", 1, true},
		{"SELECT MIN(age) FROM users", "MIN", 1, false},
		{"SELECT MAX(age) FROM users", "MAX", 1, false},
		{"SELECT count(*) FROM users", "count", 1, true},
	}

	for _, tt := range tests {
		p := NewParser(tt.input)
		stmt, err := p.Parse()
		if err != nil {
			t.Errorf("Parse(%q) error: %v", tt.input, err)
			continue
		}

		sel, ok := stmt.(*SelectStatement)
		if !ok {
			t.Errorf("Parse(%q) expected *SelectStatement, got %T", tt.input, stmt)
			continue
		}

		if len(sel.Columns) != 1 {
			t.Errorf("Parse(%q) expected 1 column, got %d", tt.input, len(sel.Columns))
			continue
		}

		fn, ok := sel.Columns[0].(*FunctionCallExpr)
		if !ok {
			t.Errorf("Parse(%q) expected *FunctionCallExpr, got %T", tt.input, sel.Columns[0])
			continue
		}

		if fn.Name != tt.funcName {
			t.Errorf("Parse(%q) funcName = %q, want %q", tt.input, fn.Name, tt.funcName)
		}
		if len(fn.Args) != tt.numArgs {
			t.Errorf("Parse(%q) args = %d, want %d", tt.input, len(fn.Args), tt.numArgs)
		}
		if tt.isStar {
			if _, ok := fn.Args[0].(*StarExpr); !ok {
				t.Errorf("Parse(%q) expected StarExpr arg, got %T", tt.input, fn.Args[0])
			}
		}
	}
}

func TestParseLimitOffset(t *testing.T) {
	tests := []struct {
		input  string
		limit  *int
		offset *int
	}{
		{"SELECT * FROM users LIMIT 10", intPtr(10), nil},
		{"SELECT * FROM users LIMIT 10 OFFSET 5", intPtr(10), intPtr(5)},
		{"SELECT * FROM users WHERE id > 3 LIMIT 2", intPtr(2), nil},
		{"SELECT * FROM users ORDER BY id LIMIT 5 OFFSET 0", intPtr(5), intPtr(0)},
	}

	for _, tt := range tests {
		p := NewParser(tt.input)
		stmt, err := p.Parse()
		if err != nil {
			t.Errorf("Parse(%q) error: %v", tt.input, err)
			continue
		}

		sel, ok := stmt.(*SelectStatement)
		if !ok {
			t.Errorf("Parse(%q) expected *SelectStatement, got %T", tt.input, stmt)
			continue
		}

		if tt.limit == nil {
			if sel.Limit != nil {
				t.Errorf("Parse(%q) expected Limit=nil, got %d", tt.input, *sel.Limit)
			}
		} else {
			if sel.Limit == nil {
				t.Errorf("Parse(%q) expected Limit=%d, got nil", tt.input, *tt.limit)
			} else if *sel.Limit != *tt.limit {
				t.Errorf("Parse(%q) Limit=%d, want %d", tt.input, *sel.Limit, *tt.limit)
			}
		}

		if tt.offset == nil {
			if sel.Offset != nil {
				t.Errorf("Parse(%q) expected Offset=nil, got %d", tt.input, *sel.Offset)
			}
		} else {
			if sel.Offset == nil {
				t.Errorf("Parse(%q) expected Offset=%d, got nil", tt.input, *tt.offset)
			} else if *sel.Offset != *tt.offset {
				t.Errorf("Parse(%q) Offset=%d, want %d", tt.input, *sel.Offset, *tt.offset)
			}
		}
	}
}

func intPtr(n int) *int { return &n }

func TestParseNullAndIsNull(t *testing.T) {
	tests := []struct {
		input string
		check func(t *testing.T, stmt Statement)
	}{
		{
			"INSERT INTO t VALUES (1, NULL)",
			func(t *testing.T, stmt Statement) {
				ins := stmt.(*InsertStatement)
				if _, ok := ins.Values[1].(*NullLiteral); !ok {
					t.Errorf("expected NullLiteral, got %T", ins.Values[1])
				}
			},
		},
		{
			"SELECT * FROM t WHERE name IS NULL",
			func(t *testing.T, stmt Statement) {
				sel := stmt.(*SelectStatement)
				isNull, ok := sel.Where.(*IsNullExpr)
				if !ok {
					t.Fatalf("expected IsNullExpr, got %T", sel.Where)
				}
				ident := isNull.Expr.(*IdentExpr)
				if ident.Name != "name" {
					t.Errorf("expected column 'name', got %q", ident.Name)
				}
			},
		},
		{
			"SELECT * FROM t WHERE name IS NOT NULL",
			func(t *testing.T, stmt Statement) {
				sel := stmt.(*SelectStatement)
				isNotNull, ok := sel.Where.(*IsNotNullExpr)
				if !ok {
					t.Fatalf("expected IsNotNullExpr, got %T", sel.Where)
				}
				ident := isNotNull.Expr.(*IdentExpr)
				if ident.Name != "name" {
					t.Errorf("expected column 'name', got %q", ident.Name)
				}
			},
		},
		{
			"SELECT * FROM t WHERE id = 1 AND name IS NULL",
			func(t *testing.T, stmt Statement) {
				sel := stmt.(*SelectStatement)
				bin, ok := sel.Where.(*BinaryExpr)
				if !ok {
					t.Fatalf("expected BinaryExpr (AND), got %T", sel.Where)
				}
				if bin.Op != TokenAnd {
					t.Errorf("expected AND, got %d", bin.Op)
				}
				if _, ok := bin.Right.(*IsNullExpr); !ok {
					t.Errorf("expected IsNullExpr on right, got %T", bin.Right)
				}
			},
		},
	}

	for _, tt := range tests {
		p := NewParser(tt.input)
		stmt, err := p.Parse()
		if err != nil {
			t.Errorf("Parse(%q) error: %v", tt.input, err)
			continue
		}
		tt.check(t, stmt)
	}
}

func TestParseDropTable(t *testing.T) {
	tests := []struct {
		input     string
		tableName string
	}{
		{"DROP TABLE users", "users"},
		{"DROP TABLE users;", "users"},
		{"drop table mytable", "mytable"},
	}

	for _, tt := range tests {
		p := NewParser(tt.input)
		stmt, err := p.Parse()
		if err != nil {
			t.Errorf("Parse(%q) error: %v", tt.input, err)
			continue
		}

		drop, ok := stmt.(*DropTableStatement)
		if !ok {
			t.Errorf("Parse(%q) expected *DropTableStatement, got %T", tt.input, stmt)
			continue
		}

		if drop.TableName != tt.tableName {
			t.Errorf("Parse(%q) TableName = %q, want %q", tt.input, drop.TableName, tt.tableName)
		}
	}
}

func TestParseLike(t *testing.T) {
	tests := []struct {
		input string
		check func(t *testing.T, stmt Statement)
	}{
		{
			"SELECT * FROM t WHERE name LIKE '%foo%'",
			func(t *testing.T, stmt Statement) {
				sel := stmt.(*SelectStatement)
				like, ok := sel.Where.(*LikeExpr)
				if !ok {
					t.Fatalf("expected LikeExpr, got %T", sel.Where)
				}
				if like.Not {
					t.Error("expected Not=false")
				}
				ident := like.Expr.(*IdentExpr)
				if ident.Name != "name" {
					t.Errorf("expected column 'name', got %q", ident.Name)
				}
				pat := like.Pattern.(*StringLiteral)
				if pat.Value != "%foo%" {
					t.Errorf("expected pattern '%%foo%%', got %q", pat.Value)
				}
			},
		},
		{
			"SELECT * FROM t WHERE name NOT LIKE 'test_'",
			func(t *testing.T, stmt Statement) {
				sel := stmt.(*SelectStatement)
				like, ok := sel.Where.(*LikeExpr)
				if !ok {
					t.Fatalf("expected LikeExpr, got %T", sel.Where)
				}
				if !like.Not {
					t.Error("expected Not=true")
				}
				pat := like.Pattern.(*StringLiteral)
				if pat.Value != "test_" {
					t.Errorf("expected pattern 'test_', got %q", pat.Value)
				}
			},
		},
		{
			"SELECT * FROM t WHERE id = 1 AND name LIKE 'a%'",
			func(t *testing.T, stmt Statement) {
				sel := stmt.(*SelectStatement)
				bin, ok := sel.Where.(*BinaryExpr)
				if !ok {
					t.Fatalf("expected BinaryExpr (AND), got %T", sel.Where)
				}
				if bin.Op != TokenAnd {
					t.Errorf("expected AND, got %d", bin.Op)
				}
				if _, ok := bin.Right.(*LikeExpr); !ok {
					t.Errorf("expected LikeExpr on right, got %T", bin.Right)
				}
			},
		},
	}

	for _, tt := range tests {
		p := NewParser(tt.input)
		stmt, err := p.Parse()
		if err != nil {
			t.Errorf("Parse(%q) error: %v", tt.input, err)
			continue
		}
		tt.check(t, stmt)
	}
}

func TestParseError(t *testing.T) {
	tests := []string{
		"INVALID QUERY",
		"SELECT",
		"INSERT users",
	}

	for _, input := range tests {
		p := NewParser(input)
		_, err := p.Parse()
		if err == nil {
			t.Errorf("Parse(%q) expected error, got nil", input)
		}
	}
}

func TestSafetyParseRejectsMalformedStatement(t *testing.T) {
	tests := []struct {
		input   string
		wantErr string
	}{
		{"SELECT COUNT(*) FROM t WHERE s = 'abc", "unterminated string literal"},
		{"INSERT INTO t VALUES (1, 'it's')", "unterminated string literal"},
		{"SELECT * FROM t WHERE s = 'it''", "unterminated string literal"},
		{"DELETE FROM t WHER id = 1", "after end of statement"},
		{"DELETE FROM t; DROP TABLE t", "after end of statement"},
		{"DELETE FROM t WHERE id = 1 # x", "unexpected character '#'"},
		{"DELETE FROM t\x00 WHERE id = 1", "unexpected character"},
	}

	for _, tt := range tests {
		_, err := NewParser(tt.input).Parse()
		if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
			t.Errorf("Parse(%q) error = %v, want %q", tt.input, err, tt.wantErr)
		}
	}
}

// TestParseReservedNames lists the words again, so that none is dropped from
// reserved without becoming a keyword.
func TestParseReservedNames(t *testing.T) {
	words := []string{
		"as", "between", "distinct", "group", "having", "in", "index", "inner", "join", "left", "on", "outer",
	}
	for _, word := range words {
		for _, sql := range []string{"CREATE TABLE t (id INTEGER, " + word + " TEXT)", "CREATE TABLE " + word + " (id INTEGER)"} {
			if _, err := NewParser(sql).Parse(); err == nil {
				t.Errorf("Parse(%q): expected an error", sql)
			}
		}
	}
	// A database written by an earlier version may have such names.
	for word := range reserved {
		for _, sql := range []string{"SELECT " + word + " FROM t WHERE " + word + " = 1", "DROP TABLE " + word} {
			if _, err := NewParser(sql).Parse(); err != nil {
				t.Errorf("Parse(%q): %v", sql, err)
			}
		}
	}
}

func TestParsePlaceholders(t *testing.T) {
	evil := "x'); DROP TABLE t; --"
	stmt, err := NewParser("INSERT INTO t VALUES (?, '?', ?, ?)",
		&IntegerLiteral{Value: "-5"}, &StringLiteral{Value: evil}, &NullLiteral{}).Parse()
	if err != nil {
		t.Fatal(err)
	}
	want := []Expression{
		&IntegerLiteral{Value: "-5"}, &StringLiteral{Value: "?"}, &StringLiteral{Value: evil}, &NullLiteral{},
	}
	if got := stmt.(*InsertStatement).Values; !reflect.DeepEqual(got, want) {
		t.Errorf("values = %#v, want %#v", got, want)
	}

	stmt, err = NewParser("SELECT * FROM t WHERE id > ? AND s LIKE ? LIMIT ? OFFSET ?",
		&IntegerLiteral{Value: "1"}, &StringLiteral{Value: "a%"}, &IntegerLiteral{Value: "2"}, &IntegerLiteral{Value: "3"}).Parse()
	if err != nil {
		t.Fatal(err)
	}
	if sel := stmt.(*SelectStatement); *sel.Limit != 2 || *sel.Offset != 3 {
		t.Errorf("limit, offset = %d, %d, want 2, 3", *sel.Limit, *sel.Offset)
	}
}

func TestParsePlaceholderErrors(t *testing.T) {
	one := &IntegerLiteral{Value: "1"}
	tests := []struct {
		name  string
		input string
		args  []Expression
	}{
		{"no value", "SELECT * FROM t WHERE id = ?", nil},
		{"too few values", "INSERT INTO t VALUES (?, ?)", []Expression{one}},
		{"too many values", "SELECT * FROM t WHERE id = ?", []Expression{one, one}},
		{"table name", "SELECT * FROM ?", []Expression{&StringLiteral{Value: "t"}}},
		{"string limit", "SELECT * FROM t LIMIT ?", []Expression{&StringLiteral{Value: "1"}}},
		{"negative limit", "SELECT * FROM t LIMIT ?", []Expression{&IntegerLiteral{Value: "-1"}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := NewParser(tt.input, tt.args...).Parse(); err == nil {
				t.Errorf("Parse(%q) expected error, got nil", tt.input)
			}
		})
	}
}
