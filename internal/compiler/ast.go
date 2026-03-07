package compiler

// Statement represents a SQL statement.
type Statement interface {
	statementNode()
}

// ColumnDef represents a column definition in CREATE TABLE.
type ColumnDef struct {
	Name       string
	Type       string
	PrimaryKey bool
}

// CreateTableStatement represents CREATE TABLE ...
type CreateTableStatement struct {
	TableName string
	Columns   []ColumnDef
}

func (*CreateTableStatement) statementNode() {}

// InsertStatement represents INSERT INTO ... VALUES ...
type InsertStatement struct {
	TableName string
	Columns   []string
	Values    []Expression
}

func (*InsertStatement) statementNode() {}

// OrderByClause represents a single ORDER BY column with direction.
type OrderByClause struct {
	Column string
	Desc   bool
}

// SelectStatement represents SELECT ... FROM ... WHERE ... ORDER BY ... LIMIT ... OFFSET ...
type SelectStatement struct {
	Columns   []Expression
	TableName string
	Where     Expression
	OrderBy   []OrderByClause
	Limit     *int
	Offset    *int
}

func (*SelectStatement) statementNode() {}

// DeleteStatement represents DELETE FROM ... WHERE ...
type DeleteStatement struct {
	TableName string
	Where     Expression
}

func (*DeleteStatement) statementNode() {}

// SetClause represents a single SET assignment (e.g., col = val).
type SetClause struct {
	Column string
	Value  Expression
}

// UpdateStatement represents UPDATE table SET col = val [WHERE ...]
type UpdateStatement struct {
	TableName  string
	SetClauses []SetClause
	Where      Expression
}

func (*UpdateStatement) statementNode() {}

// BeginStatement represents BEGIN [TRANSACTION].
type BeginStatement struct{}

func (*BeginStatement) statementNode() {}

// CommitStatement represents COMMIT [TRANSACTION].
type CommitStatement struct{}

func (*CommitStatement) statementNode() {}

// RollbackStatement represents ROLLBACK [TRANSACTION].
type RollbackStatement struct{}

func (*RollbackStatement) statementNode() {}

// DropTableStatement represents DROP TABLE ...
type DropTableStatement struct {
	TableName string
}

func (*DropTableStatement) statementNode() {}

// Expression represents a value expression.
type Expression interface {
	exprNode()
}

// StarExpr represents *.
type StarExpr struct{}

func (*StarExpr) exprNode() {}

// IdentExpr represents a column or table name reference.
type IdentExpr struct {
	Name string
}

func (*IdentExpr) exprNode() {}

// IntegerLiteral represents an integer constant.
type IntegerLiteral struct {
	Value string
}

func (*IntegerLiteral) exprNode() {}

// StringLiteral represents a string constant.
type StringLiteral struct {
	Value string
}

func (*StringLiteral) exprNode() {}

// NullLiteral represents the NULL keyword.
type NullLiteral struct{}

func (*NullLiteral) exprNode() {}

// IsNullExpr represents expr IS NULL.
type IsNullExpr struct {
	Expr Expression
}

func (*IsNullExpr) exprNode() {}

// IsNotNullExpr represents expr IS NOT NULL.
type IsNotNullExpr struct {
	Expr Expression
}

func (*IsNotNullExpr) exprNode() {}

// LikeExpr represents expr LIKE pattern.
type LikeExpr struct {
	Expr    Expression
	Pattern Expression
	Not     bool // true for NOT LIKE
}

func (*LikeExpr) exprNode() {}

// FunctionCallExpr represents a function call (e.g., COUNT(*), MIN(col)).
type FunctionCallExpr struct {
	Name string
	Args []Expression
}

func (*FunctionCallExpr) exprNode() {}

// BinaryExpr represents a binary expression (e.g., a = 1, a AND b).
type BinaryExpr struct {
	Left  Expression
	Op    TokenType
	Right Expression
}

func (*BinaryExpr) exprNode() {}
