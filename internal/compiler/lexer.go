package compiler

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Lexer struct {
	input   string
	pos     int
	readPos int
	ch      byte
	err     error // first lexical error, if any
}

func NewLexer(input string) *Lexer {
	l := &Lexer{input: input}
	l.readChar()
	return l
}

func (l *Lexer) readChar() {
	if l.readPos >= len(l.input) {
		l.ch = 0
	} else {
		l.ch = l.input[l.readPos]
	}
	l.pos = l.readPos
	l.readPos++
}

func (l *Lexer) peekChar() byte {
	if l.readPos >= len(l.input) {
		return 0
	}
	return l.input[l.readPos]
}

func (l *Lexer) skipWhitespace() {
	for {
		switch {
		case l.ch == ' ' || l.ch == '\t' || l.ch == '\n' || l.ch == '\r':
			l.readChar()
		case l.ch == '-' && l.peekChar() == '-': // comment until end of line
			for l.ch != '\n' && l.pos < len(l.input) {
				l.readChar()
			}
		default:
			return
		}
	}
}

// illegal records the first lexical error and returns an illegal token.
func (l *Lexer) illegal(literal string, err error) Token {
	if l.err == nil {
		l.err = err
	}
	return Token{Type: TokenIllegal, Literal: literal}
}

func (l *Lexer) illegalChar() Token {
	r, _ := utf8.DecodeRuneInString(l.input[l.pos:])
	return l.illegal(string(l.ch), fmt.Errorf("unexpected character %q", r))
}

func (l *Lexer) NextToken() Token {
	l.skipWhitespace()

	var tok Token

	switch l.ch {
	case '*':
		tok = Token{Type: TokenStar, Literal: "*"}
	case ',':
		tok = Token{Type: TokenComma, Literal: ","}
	case '(':
		tok = Token{Type: TokenLParen, Literal: "("}
	case ')':
		tok = Token{Type: TokenRParen, Literal: ")"}
	case '?':
		tok = Token{Type: TokenParam, Literal: "?"}
	case ';':
		tok = Token{Type: TokenSemicolon, Literal: ";"}
	case '=':
		tok = Token{Type: TokenEquals, Literal: "="}
	case '!':
		if l.peekChar() == '=' {
			l.readChar()
			tok = Token{Type: TokenNotEq, Literal: "!="}
		} else {
			tok = l.illegalChar()
		}
	case '<':
		if l.peekChar() == '=' {
			l.readChar()
			tok = Token{Type: TokenLTEq, Literal: "<="}
		} else {
			tok = Token{Type: TokenLT, Literal: "<"}
		}
	case '>':
		if l.peekChar() == '=' {
			l.readChar()
			tok = Token{Type: TokenGTEq, Literal: ">="}
		} else {
			tok = Token{Type: TokenGT, Literal: ">"}
		}
	case '\'':
		s, ok := l.readString()
		if !ok {
			return l.illegal(s, errors.New("unterminated string literal"))
		}
		return Token{Type: TokenString, Literal: s}
	default:
		if l.pos >= len(l.input) {
			return Token{Type: TokenEOF, Literal: ""}
		}
		if isDigit(l.ch) {
			tok.Type = TokenInteger
			tok.Literal = l.readNumber()
			return tok
		} else if isLetter(l.ch) {
			literal := l.readIdentifier()
			upper := strings.ToUpper(literal)
			tok.Type = LookupKeyword(upper)
			tok.Literal = literal
			return tok
		}
		tok = l.illegalChar()
	}

	l.readChar()
	return tok
}

// readString reads a quoted string, treating a doubled quote as one quote.
// It returns false if the closing quote is missing.
func (l *Lexer) readString() (string, bool) {
	l.readChar() // skip opening quote
	start := l.pos
	for l.pos < len(l.input) {
		if l.ch != '\'' {
			l.readChar()
			continue
		}
		if l.peekChar() == '\'' {
			l.readChar() // skip both quotes
			l.readChar()
			continue
		}
		s := l.input[start:l.pos]
		l.readChar() // skip closing quote
		return strings.ReplaceAll(s, "''", "'"), true
	}
	return l.input[start:], false
}

func (l *Lexer) readNumber() string {
	start := l.pos
	for isDigit(l.ch) {
		l.readChar()
	}
	return l.input[start:l.pos]
}

func (l *Lexer) readIdentifier() string {
	start := l.pos
	for isLetter(l.ch) || isDigit(l.ch) || l.ch == '_' {
		l.readChar()
	}
	return l.input[start:l.pos]
}

func isDigit(ch byte) bool {
	return ch >= '0' && ch <= '9'
}

func isLetter(ch byte) bool {
	return unicode.IsLetter(rune(ch)) || ch == '_'
}

func Tokenize(input string) []Token {
	l := NewLexer(input)
	var tokens []Token
	for {
		tok := l.NextToken()
		tokens = append(tokens, tok)
		if tok.Type == TokenEOF {
			break
		}
	}
	return tokens
}
