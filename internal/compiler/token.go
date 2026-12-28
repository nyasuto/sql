package compiler

type TokenType int

const (
	// Special tokens
	TokenEOF TokenType = iota
	TokenIllegal

	// Literals
	TokenIdent   // column names, table names
	TokenInteger // 123
	TokenString  // 'hello'

	// Operators and delimiters
	TokenStar      // *
	TokenComma     // ,
	TokenLParen    // (
	TokenRParen    // )
	TokenSemicolon // ;
	TokenEquals    // =
	TokenNotEq     // !=
	TokenLT        // <
	TokenGT        // >
	TokenLTEq      // <=
	TokenGTEq      // >=
	TokenParam     // ? (placeholder)

	// Keywords
	TokenSelect
	TokenInsert
	TokenInto
	TokenValues
	TokenFrom
	TokenWhere
	TokenAnd
	TokenOr
	TokenCreate
	TokenTable
	TokenInteger_KW // INTEGER keyword (type)
	TokenText       // TEXT keyword (type)
	TokenDelete
	TokenUpdate
	TokenSet
	TokenPrimaryKey  // PRIMARY (used with KEY)
	TokenKey         // KEY
	TokenOrder       // ORDER
	TokenBy          // BY
	TokenAsc         // ASC
	TokenDesc        // DESC
	TokenBegin       // BEGIN
	TokenCommit      // COMMIT
	TokenRollback    // ROLLBACK
	TokenTransaction // TRANSACTION
	TokenLimit       // LIMIT
	TokenOffset      // OFFSET
	TokenNull        // NULL
	TokenIs          // IS
	TokenNot         // NOT
	TokenDrop        // DROP
	TokenLike        // LIKE
)

type Token struct {
	Type    TokenType
	Literal string
}

var keywords = map[string]TokenType{
	"SELECT":      TokenSelect,
	"INSERT":      TokenInsert,
	"INTO":        TokenInto,
	"VALUES":      TokenValues,
	"FROM":        TokenFrom,
	"WHERE":       TokenWhere,
	"AND":         TokenAnd,
	"OR":          TokenOr,
	"CREATE":      TokenCreate,
	"TABLE":       TokenTable,
	"INTEGER":     TokenInteger_KW,
	"TEXT":        TokenText,
	"DELETE":      TokenDelete,
	"UPDATE":      TokenUpdate,
	"SET":         TokenSet,
	"PRIMARY":     TokenPrimaryKey,
	"KEY":         TokenKey,
	"ORDER":       TokenOrder,
	"BY":          TokenBy,
	"ASC":         TokenAsc,
	"DESC":        TokenDesc,
	"BEGIN":       TokenBegin,
	"COMMIT":      TokenCommit,
	"ROLLBACK":    TokenRollback,
	"TRANSACTION": TokenTransaction,
	"LIMIT":       TokenLimit,
	"OFFSET":      TokenOffset,
	"NULL":        TokenNull,
	"IS":          TokenIs,
	"NOT":         TokenNot,
	"DROP":        TokenDrop,
	"LIKE":        TokenLike,
}

// reserved are words of SQL features to come (#1 to #11). A column of that name
// would become unreachable once they are keywords, as there are no quoted names,
// so CREATE TABLE rejects them. Move a word to keywords when its feature is
// added, and say in the PR that existing columns of that name become unreachable.
var reserved = map[string]bool{
	"AS": true, "BETWEEN": true, "DISTINCT": true, "GROUP": true, "HAVING": true,
	"IN": true, "INDEX": true, "INNER": true, "JOIN": true, "LEFT": true, "ON": true,
	"OUTER": true,
}

func LookupKeyword(ident string) TokenType {
	if tok, ok := keywords[ident]; ok {
		return tok
	}
	return TokenIdent
}
