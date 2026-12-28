package compiler

import (
	"fmt"
	"strconv"
	"strings"
)

type Parser struct {
	lexer   *Lexer
	current Token
	peek    Token

	args    []Expression // values for ? placeholders
	numArgs int          // placeholders seen so far
}

// NewParser returns a parser for a single SQL statement. Each ? placeholder in
// input is replaced, in order, by the literal expression in args. The values
// never become part of the SQL text, so they cannot change its structure.
func NewParser(input string, args ...Expression) *Parser {
	p := &Parser{lexer: NewLexer(input), args: args}
	p.nextToken()
	p.nextToken()
	return p
}

func (p *Parser) nextToken() {
	p.current = p.peek
	p.peek = p.lexer.NextToken()
}

func (p *Parser) expect(t TokenType) error {
	if p.current.Type != t {
		return fmt.Errorf("expected token type %d, got %d (%q)", t, p.current.Type, p.current.Literal)
	}
	p.nextToken()
	return nil
}

// Parse parses exactly one statement. Anything left over after the statement,
// or a mismatch between placeholders and values, is an error.
func (p *Parser) Parse() (Statement, error) {
	stmt, err := p.parseStatement()
	if err == nil && p.current.Type != TokenEOF {
		err = fmt.Errorf("unexpected %q after end of statement", p.current.Literal)
	}
	if p.lexer.err != nil {
		return nil, p.lexer.err // more specific than the parse error it caused
	}
	if err != nil {
		return nil, err
	}
	if p.numArgs != len(p.args) {
		return nil, fmt.Errorf("statement has %d placeholder(s), got %d value(s)", p.numArgs, len(p.args))
	}
	return stmt, nil
}

// nextArg consumes a ? placeholder and returns the value bound to it.
func (p *Parser) nextArg() (Expression, error) {
	p.numArgs++
	if p.numArgs > len(p.args) {
		return nil, fmt.Errorf("no value for placeholder %d, got %d value(s)", p.numArgs, len(p.args))
	}
	p.nextToken()
	return p.args[p.numArgs-1], nil
}

func (p *Parser) parseStatement() (Statement, error) {
	switch p.current.Type {
	case TokenSelect:
		return p.parseSelect()
	case TokenInsert:
		return p.parseInsert()
	case TokenCreate:
		return p.parseCreateTable()
	case TokenDrop:
		return p.parseDropTable()
	case TokenDelete:
		return p.parseDelete()
	case TokenUpdate:
		return p.parseUpdate()
	case TokenBegin:
		return p.parseBegin()
	case TokenCommit:
		return p.parseCommit()
	case TokenRollback:
		return p.parseRollback()
	default:
		return nil, fmt.Errorf("unexpected token: %q", p.current.Literal)
	}
}

func (p *Parser) parseSelect() (*SelectStatement, error) {
	p.nextToken() // skip SELECT

	stmt := &SelectStatement{}

	columns, err := p.parseSelectColumns()
	if err != nil {
		return nil, err
	}
	stmt.Columns = columns

	if err := p.expect(TokenFrom); err != nil {
		return nil, fmt.Errorf("expected FROM: %w", err)
	}

	if p.current.Type != TokenIdent {
		return nil, fmt.Errorf("expected table name, got %q", p.current.Literal)
	}
	stmt.TableName = p.current.Literal
	p.nextToken()

	if p.current.Type == TokenWhere {
		p.nextToken()
		where, err := p.parseExpression()
		if err != nil {
			return nil, err
		}
		stmt.Where = where
	}

	// optional ORDER BY
	if p.current.Type == TokenOrder {
		p.nextToken()
		if err := p.expect(TokenBy); err != nil {
			return nil, fmt.Errorf("expected BY after ORDER: %w", err)
		}
		orderBy, err := p.parseOrderByList()
		if err != nil {
			return nil, err
		}
		stmt.OrderBy = orderBy
	}

	// optional LIMIT
	if p.current.Type == TokenLimit {
		p.nextToken()
		n, err := p.parseRowCount("LIMIT")
		if err != nil {
			return nil, err
		}
		stmt.Limit = &n
	}

	// optional OFFSET
	if p.current.Type == TokenOffset {
		p.nextToken()
		n, err := p.parseRowCount("OFFSET")
		if err != nil {
			return nil, err
		}
		stmt.Offset = &n
	}

	// optional semicolon
	if p.current.Type == TokenSemicolon {
		p.nextToken()
	}

	return stmt, nil
}

// parseRowCount parses the non-negative integer after LIMIT or OFFSET.
func (p *Parser) parseRowCount(keyword string) (int, error) {
	if p.current.Type != TokenInteger && p.current.Type != TokenParam {
		return 0, fmt.Errorf("expected integer after %s, got %q", keyword, p.current.Literal)
	}
	expr, err := p.parsePrimaryExpression()
	if err != nil {
		return 0, err
	}
	lit, ok := expr.(*IntegerLiteral)
	if !ok {
		return 0, fmt.Errorf("%s value must be an integer", keyword)
	}
	n, err := strconv.Atoi(lit.Value)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("invalid %s value: %s", keyword, lit.Value)
	}
	return n, nil
}

func (p *Parser) parseOrderByList() ([]OrderByClause, error) {
	var clauses []OrderByClause
	for {
		if p.current.Type != TokenIdent {
			return nil, fmt.Errorf("expected column name in ORDER BY, got %q", p.current.Literal)
		}
		clause := OrderByClause{Column: p.current.Literal}
		p.nextToken()

		switch p.current.Type {
		case TokenAsc:
			p.nextToken()
		case TokenDesc:
			clause.Desc = true
			p.nextToken()
		}

		clauses = append(clauses, clause)

		if p.current.Type != TokenComma {
			break
		}
		p.nextToken()
	}
	return clauses, nil
}

func (p *Parser) parseSelectColumns() ([]Expression, error) {
	if p.current.Type == TokenStar {
		p.nextToken()
		return []Expression{&StarExpr{}}, nil
	}

	var columns []Expression
	for {
		expr, err := p.parsePrimaryExpression()
		if err != nil {
			return nil, err
		}
		columns = append(columns, expr)

		if p.current.Type != TokenComma {
			break
		}
		p.nextToken() // skip comma
	}
	return columns, nil
}

func (p *Parser) parseInsert() (*InsertStatement, error) {
	p.nextToken() // skip INSERT

	if err := p.expect(TokenInto); err != nil {
		return nil, fmt.Errorf("expected INTO: %w", err)
	}

	stmt := &InsertStatement{}

	if p.current.Type != TokenIdent {
		return nil, fmt.Errorf("expected table name, got %q", p.current.Literal)
	}
	stmt.TableName = p.current.Literal
	p.nextToken()

	// optional column list
	if p.current.Type == TokenLParen {
		p.nextToken()
		cols, err := p.parseIdentList()
		if err != nil {
			return nil, err
		}
		stmt.Columns = cols
		if err := p.expect(TokenRParen); err != nil {
			return nil, err
		}
	}

	if err := p.expect(TokenValues); err != nil {
		return nil, fmt.Errorf("expected VALUES: %w", err)
	}

	if err := p.expect(TokenLParen); err != nil {
		return nil, err
	}

	values, err := p.parseExpressionList()
	if err != nil {
		return nil, err
	}
	stmt.Values = values

	if err := p.expect(TokenRParen); err != nil {
		return nil, err
	}

	if p.current.Type == TokenSemicolon {
		p.nextToken()
	}

	return stmt, nil
}

func (p *Parser) parseCreateTable() (*CreateTableStatement, error) {
	p.nextToken() // skip CREATE

	if err := p.expect(TokenTable); err != nil {
		return nil, fmt.Errorf("expected TABLE: %w", err)
	}

	stmt := &CreateTableStatement{}

	if err := p.checkNewName("table"); err != nil {
		return nil, err
	}
	stmt.TableName = p.current.Literal
	p.nextToken()

	if err := p.expect(TokenLParen); err != nil {
		return nil, err
	}

	for {
		col, err := p.parseColumnDef()
		if err != nil {
			return nil, err
		}
		stmt.Columns = append(stmt.Columns, col)

		if p.current.Type != TokenComma {
			break
		}
		p.nextToken()
	}

	if err := p.expect(TokenRParen); err != nil {
		return nil, err
	}

	if p.current.Type == TokenSemicolon {
		p.nextToken()
	}

	return stmt, nil
}

// checkNewName checks the current token as the name of a new table or column.
func (p *Parser) checkNewName(kind string) error {
	name := p.current.Literal
	if p.current.Type != TokenIdent {
		return fmt.Errorf("expected %s name, got %q", kind, name)
	}
	if reserved[strings.ToUpper(name)] {
		return fmt.Errorf("%q is reserved for a later version and cannot be a %s name", name, kind)
	}
	return nil
}

func (p *Parser) parseColumnDef() (ColumnDef, error) {
	col := ColumnDef{}

	if err := p.checkNewName("column"); err != nil {
		return col, err
	}
	col.Name = p.current.Literal
	p.nextToken()

	// column type
	switch p.current.Type {
	case TokenInteger_KW:
		col.Type = "INTEGER"
		p.nextToken()
	case TokenText:
		col.Type = "TEXT"
		p.nextToken()
	default:
		return col, fmt.Errorf("expected column type (INTEGER or TEXT), got %q", p.current.Literal)
	}

	// optional PRIMARY KEY
	if p.current.Type == TokenPrimaryKey {
		p.nextToken()
		if err := p.expect(TokenKey); err != nil {
			return col, fmt.Errorf("expected KEY after PRIMARY: %w", err)
		}
		col.PrimaryKey = true
	}

	return col, nil
}

func (p *Parser) parseIdentList() ([]string, error) {
	var idents []string
	for {
		if p.current.Type != TokenIdent {
			return nil, fmt.Errorf("expected identifier, got %q", p.current.Literal)
		}
		idents = append(idents, p.current.Literal)
		p.nextToken()

		if p.current.Type != TokenComma {
			break
		}
		p.nextToken()
	}
	return idents, nil
}

func (p *Parser) parseExpressionList() ([]Expression, error) {
	var exprs []Expression
	for {
		expr, err := p.parsePrimaryExpression()
		if err != nil {
			return nil, err
		}
		exprs = append(exprs, expr)

		if p.current.Type != TokenComma {
			break
		}
		p.nextToken()
	}
	return exprs, nil
}

func (p *Parser) parseExpression() (Expression, error) {
	return p.parseOrExpression()
}

func (p *Parser) parseOrExpression() (Expression, error) {
	left, err := p.parseAndExpression()
	if err != nil {
		return nil, err
	}

	for p.current.Type == TokenOr {
		op := p.current.Type
		p.nextToken()
		right, err := p.parseAndExpression()
		if err != nil {
			return nil, err
		}
		left = &BinaryExpr{Left: left, Op: op, Right: right}
	}
	return left, nil
}

func (p *Parser) parseAndExpression() (Expression, error) {
	left, err := p.parseComparison()
	if err != nil {
		return nil, err
	}

	for p.current.Type == TokenAnd {
		op := p.current.Type
		p.nextToken()
		right, err := p.parseComparison()
		if err != nil {
			return nil, err
		}
		left = &BinaryExpr{Left: left, Op: op, Right: right}
	}
	return left, nil
}

func (p *Parser) parseComparison() (Expression, error) {
	left, err := p.parsePrimaryExpression()
	if err != nil {
		return nil, err
	}

	switch p.current.Type {
	case TokenEquals, TokenNotEq, TokenLT, TokenGT, TokenLTEq, TokenGTEq:
		op := p.current.Type
		p.nextToken()
		right, err := p.parsePrimaryExpression()
		if err != nil {
			return nil, err
		}
		return &BinaryExpr{Left: left, Op: op, Right: right}, nil
	case TokenLike:
		p.nextToken() // skip LIKE
		pattern, err := p.parsePrimaryExpression()
		if err != nil {
			return nil, err
		}
		return &LikeExpr{Expr: left, Pattern: pattern, Not: false}, nil
	case TokenNot:
		if p.peek.Type == TokenLike {
			p.nextToken() // skip NOT
			p.nextToken() // skip LIKE
			pattern, err := p.parsePrimaryExpression()
			if err != nil {
				return nil, err
			}
			return &LikeExpr{Expr: left, Pattern: pattern, Not: true}, nil
		}
		return left, nil
	case TokenIs:
		p.nextToken() // skip IS
		if p.current.Type == TokenNot {
			p.nextToken() // skip NOT
			if err := p.expect(TokenNull); err != nil {
				return nil, fmt.Errorf("expected NULL after IS NOT: %w", err)
			}
			return &IsNotNullExpr{Expr: left}, nil
		}
		if err := p.expect(TokenNull); err != nil {
			return nil, fmt.Errorf("expected NULL after IS: %w", err)
		}
		return &IsNullExpr{Expr: left}, nil
	}

	return left, nil
}

func (p *Parser) parsePrimaryExpression() (Expression, error) {
	switch p.current.Type {
	case TokenIdent:
		name := p.current.Literal
		if p.peek.Type == TokenLParen {
			return p.parseFunctionCall(name)
		}
		expr := &IdentExpr{Name: name}
		p.nextToken()
		return expr, nil
	case TokenInteger:
		expr := &IntegerLiteral{Value: p.current.Literal}
		p.nextToken()
		return expr, nil
	case TokenString:
		expr := &StringLiteral{Value: p.current.Literal}
		p.nextToken()
		return expr, nil
	case TokenParam:
		return p.nextArg()
	case TokenNull:
		p.nextToken()
		return &NullLiteral{}, nil
	case TokenStar:
		expr := &StarExpr{}
		p.nextToken()
		return expr, nil
	default:
		return nil, fmt.Errorf("unexpected token in expression: %q", p.current.Literal)
	}
}

func (p *Parser) parseFunctionCall(name string) (Expression, error) {
	p.nextToken() // skip function name
	p.nextToken() // skip '('

	var args []Expression
	if p.current.Type != TokenRParen {
		for {
			arg, err := p.parsePrimaryExpression()
			if err != nil {
				return nil, err
			}
			args = append(args, arg)
			if p.current.Type != TokenComma {
				break
			}
			p.nextToken() // skip ','
		}
	}

	if err := p.expect(TokenRParen); err != nil {
		return nil, fmt.Errorf("expected ')' after function arguments: %w", err)
	}

	return &FunctionCallExpr{Name: name, Args: args}, nil
}

func (p *Parser) parseDropTable() (*DropTableStatement, error) {
	p.nextToken() // skip DROP

	if err := p.expect(TokenTable); err != nil {
		return nil, fmt.Errorf("expected TABLE after DROP: %w", err)
	}

	if p.current.Type != TokenIdent {
		return nil, fmt.Errorf("expected table name, got %q", p.current.Literal)
	}
	stmt := &DropTableStatement{TableName: p.current.Literal}
	p.nextToken()

	if p.current.Type == TokenSemicolon {
		p.nextToken()
	}

	return stmt, nil
}

func (p *Parser) parseDelete() (*DeleteStatement, error) {
	p.nextToken() // skip DELETE

	if err := p.expect(TokenFrom); err != nil {
		return nil, fmt.Errorf("expected FROM: %w", err)
	}

	stmt := &DeleteStatement{}

	if p.current.Type != TokenIdent {
		return nil, fmt.Errorf("expected table name, got %q", p.current.Literal)
	}
	stmt.TableName = p.current.Literal
	p.nextToken()

	if p.current.Type == TokenWhere {
		p.nextToken()
		where, err := p.parseExpression()
		if err != nil {
			return nil, err
		}
		stmt.Where = where
	}

	if p.current.Type == TokenSemicolon {
		p.nextToken()
	}

	return stmt, nil
}

func (p *Parser) parseUpdate() (*UpdateStatement, error) {
	p.nextToken() // skip UPDATE

	stmt := &UpdateStatement{}

	if p.current.Type != TokenIdent {
		return nil, fmt.Errorf("expected table name, got %q", p.current.Literal)
	}
	stmt.TableName = p.current.Literal
	p.nextToken()

	if err := p.expect(TokenSet); err != nil {
		return nil, fmt.Errorf("expected SET: %w", err)
	}

	for {
		if p.current.Type != TokenIdent {
			return nil, fmt.Errorf("expected column name in SET clause, got %q", p.current.Literal)
		}
		colName := p.current.Literal
		p.nextToken()

		if err := p.expect(TokenEquals); err != nil {
			return nil, fmt.Errorf("expected '=' in SET clause: %w", err)
		}

		val, err := p.parsePrimaryExpression()
		if err != nil {
			return nil, fmt.Errorf("expected value in SET clause: %w", err)
		}

		stmt.SetClauses = append(stmt.SetClauses, SetClause{Column: colName, Value: val})

		if p.current.Type != TokenComma {
			break
		}
		p.nextToken()
	}

	if p.current.Type == TokenWhere {
		p.nextToken()
		where, err := p.parseExpression()
		if err != nil {
			return nil, err
		}
		stmt.Where = where
	}

	if p.current.Type == TokenSemicolon {
		p.nextToken()
	}

	return stmt, nil
}

func (p *Parser) parseBegin() (*BeginStatement, error) {
	p.nextToken() // skip BEGIN
	if p.current.Type == TokenTransaction {
		p.nextToken()
	}
	if p.current.Type == TokenSemicolon {
		p.nextToken()
	}
	return &BeginStatement{}, nil
}

func (p *Parser) parseCommit() (*CommitStatement, error) {
	p.nextToken() // skip COMMIT
	if p.current.Type == TokenTransaction {
		p.nextToken()
	}
	if p.current.Type == TokenSemicolon {
		p.nextToken()
	}
	return &CommitStatement{}, nil
}

func (p *Parser) parseRollback() (*RollbackStatement, error) {
	p.nextToken() // skip ROLLBACK
	if p.current.Type == TokenTransaction {
		p.nextToken()
	}
	if p.current.Type == TokenSemicolon {
		p.nextToken()
	}
	return &RollbackStatement{}, nil
}
