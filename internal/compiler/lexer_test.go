package compiler

import "testing"

func TestLexerSelect(t *testing.T) {
	input := "SELECT id, name FROM users WHERE id = 1;"
	tokens := Tokenize(input)

	expected := []struct {
		typ     TokenType
		literal string
	}{
		{TokenSelect, "SELECT"},
		{TokenIdent, "id"},
		{TokenComma, ","},
		{TokenIdent, "name"},
		{TokenFrom, "FROM"},
		{TokenIdent, "users"},
		{TokenWhere, "WHERE"},
		{TokenIdent, "id"},
		{TokenEquals, "="},
		{TokenInteger, "1"},
		{TokenSemicolon, ";"},
		{TokenEOF, ""},
	}

	if len(tokens) != len(expected) {
		t.Fatalf("expected %d tokens, got %d", len(expected), len(tokens))
	}

	for i, exp := range expected {
		if tokens[i].Type != exp.typ || tokens[i].Literal != exp.literal {
			t.Errorf("token[%d]: expected {%d, %q}, got {%d, %q}",
				i, exp.typ, exp.literal, tokens[i].Type, tokens[i].Literal)
		}
	}
}

func TestLexerInsert(t *testing.T) {
	input := "INSERT INTO users (id, name) VALUES (1, 'Alice')"
	tokens := Tokenize(input)

	expected := []struct {
		typ     TokenType
		literal string
	}{
		{TokenInsert, "INSERT"},
		{TokenInto, "INTO"},
		{TokenIdent, "users"},
		{TokenLParen, "("},
		{TokenIdent, "id"},
		{TokenComma, ","},
		{TokenIdent, "name"},
		{TokenRParen, ")"},
		{TokenValues, "VALUES"},
		{TokenLParen, "("},
		{TokenInteger, "1"},
		{TokenComma, ","},
		{TokenString, "Alice"},
		{TokenRParen, ")"},
		{TokenEOF, ""},
	}

	if len(tokens) != len(expected) {
		t.Fatalf("expected %d tokens, got %d", len(expected), len(tokens))
	}

	for i, exp := range expected {
		if tokens[i].Type != exp.typ || tokens[i].Literal != exp.literal {
			t.Errorf("token[%d]: expected {%d, %q}, got {%d, %q}",
				i, exp.typ, exp.literal, tokens[i].Type, tokens[i].Literal)
		}
	}
}

func TestLexerCreateTable(t *testing.T) {
	input := "CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT)"
	tokens := Tokenize(input)

	expected := []struct {
		typ     TokenType
		literal string
	}{
		{TokenCreate, "CREATE"},
		{TokenTable, "TABLE"},
		{TokenIdent, "users"},
		{TokenLParen, "("},
		{TokenIdent, "id"},
		{TokenInteger_KW, "INTEGER"},
		{TokenPrimaryKey, "PRIMARY"},
		{TokenKey, "KEY"},
		{TokenComma, ","},
		{TokenIdent, "name"},
		{TokenText, "TEXT"},
		{TokenRParen, ")"},
		{TokenEOF, ""},
	}

	if len(tokens) != len(expected) {
		t.Fatalf("expected %d tokens, got %d", len(expected), len(tokens))
	}

	for i, exp := range expected {
		if tokens[i].Type != exp.typ || tokens[i].Literal != exp.literal {
			t.Errorf("token[%d]: expected {%d, %q}, got {%d, %q}",
				i, exp.typ, exp.literal, tokens[i].Type, tokens[i].Literal)
		}
	}
}

func TestLexerComparisonOperators(t *testing.T) {
	input := "a != b AND c <= d OR e >= f"
	tokens := Tokenize(input)

	expected := []struct {
		typ     TokenType
		literal string
	}{
		{TokenIdent, "a"},
		{TokenNotEq, "!="},
		{TokenIdent, "b"},
		{TokenAnd, "AND"},
		{TokenIdent, "c"},
		{TokenLTEq, "<="},
		{TokenIdent, "d"},
		{TokenOr, "OR"},
		{TokenIdent, "e"},
		{TokenGTEq, ">="},
		{TokenIdent, "f"},
		{TokenEOF, ""},
	}

	if len(tokens) != len(expected) {
		t.Fatalf("expected %d tokens, got %d", len(expected), len(tokens))
	}

	for i, exp := range expected {
		if tokens[i].Type != exp.typ || tokens[i].Literal != exp.literal {
			t.Errorf("token[%d]: expected {%d, %q}, got {%d, %q}",
				i, exp.typ, exp.literal, tokens[i].Type, tokens[i].Literal)
		}
	}
}

func TestLexerCaseInsensitive(t *testing.T) {
	input := "select * from users"
	tokens := Tokenize(input)

	if tokens[0].Type != TokenSelect {
		t.Errorf("expected SELECT token for lowercase 'select', got %d", tokens[0].Type)
	}
	if tokens[2].Type != TokenFrom {
		t.Errorf("expected FROM token for lowercase 'from', got %d", tokens[2].Type)
	}
}

func TestLexerStringEscape(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{`'it''s'`, "it's"},
		{`''`, ""},
		{`''''`, "'"},
		{`'a'''`, "a'"},
		{`'''a'`, "'a"},
		{`'a''''b'`, "a''b"},
		{`'吾輩は''猫'''`, "吾輩は'猫'"},
		{"'a\x00b'", "a\x00b"},
	}

	for _, tt := range tests {
		tokens := Tokenize(tt.input)
		if len(tokens) != 2 || tokens[0].Type != TokenString || tokens[0].Literal != tt.want {
			t.Errorf("Tokenize(%q) = %v, want string %q", tt.input, tokens, tt.want)
		}
	}
}

func TestLexerComment(t *testing.T) {
	tokens := Tokenize("-- first\nSELECT '--x' -- last")
	if len(tokens) != 3 || tokens[0].Type != TokenSelect || tokens[1].Literal != "--x" || tokens[2].Type != TokenEOF {
		t.Errorf("unexpected tokens: %v", tokens)
	}
}
