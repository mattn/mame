package mame

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

//go:generate stringer -type=TokenType
type TokenType int

const (
	TOK_NUM TokenType = iota
	TOK_PLUS
	TOK_MINUS
	TOK_MUL
	TOK_DIV
	TOK_MOD
	TOK_LPAREN
	TOK_RPAREN
	TOK_LBRACE
	TOK_RBRACE
	TOK_LBRACKET
	TOK_RBRACKET
	TOK_IDENT
	TOK_ASSIGN
	TOK_EQ
	TOK_NE
	TOK_LT
	TOK_LE
	TOK_GT
	TOK_GE
	TOK_SHL
	TOK_SHR
	TOK_BITAND
	TOK_BITOR
	TOK_BITXOR
	TOK_BITNOT
	TOK_AND
	TOK_OR
	TOK_NOT
	TOK_PLUS_ASSIGN
	TOK_MINUS_ASSIGN
	TOK_MUL_ASSIGN
	TOK_DIV_ASSIGN
	TOK_MOD_ASSIGN
	TOK_SHL_ASSIGN
	TOK_SHR_ASSIGN
	TOK_BITAND_ASSIGN
	TOK_BITOR_ASSIGN
	TOK_BITXOR_ASSIGN
	TOK_COMMA
	TOK_SEMI
	TOK_STRING
	TOK_FNUM
	TOK_EOF
)

type Token struct {
	Type  TokenType
	Value int
	Float float64
	Name  string
	Line  int
	Col   int
}

type CompileError struct {
	Line    int
	Col     int
	Message string
}

func (e *CompileError) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("%d:%d: %s", e.Line, e.Col, e.Message)
	}
	return e.Message
}

func (c *Compiler) lineCol(pos int) (int, int) {
	line, col := 1, 1
	if pos > len(c.input) {
		pos = len(c.input)
	}
	for i := 0; i < pos; i++ {
		if c.input[i] == '\n' {
			line++
			col = 1
		} else {
			col++
		}
	}
	return line, col
}

func (c *Compiler) errorAt(line, col int, format string, args ...any) {
	panic(&CompileError{
		Line:    line,
		Col:     col,
		Message: fmt.Sprintf(format, args...),
	})
}

func (c *Compiler) lexError(pos int, format string, args ...any) {
	line, col := c.lineCol(pos)
	c.errorAt(line, col, format, args...)
}

func (c *Compiler) addToken(startPos int, tok Token) {
	tok.Line, tok.Col = c.lineCol(startPos)
	c.tokens = append(c.tokens, tok)
}

func isIdentStart(r rune) bool {
	return unicode.IsLetter(r) || r == '_'
}

func isIdentCont(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}

func (c *Compiler) Lex() {
	if err := c.LexErr(); err != nil {
		panic(err.Error())
	}
}

func (c *Compiler) LexErr() (err error) {
	defer func() {
		if r := recover(); r != nil {
			if ce, ok := r.(*CompileError); ok {
				err = ce
				return
			}
			panic(r)
		}
	}()
	c.tokens = make([]Token, 0)
	c.pos = 0

	for c.pos < len(c.input) {
		start := c.pos
		ch := c.input[c.pos]
		if ch == '\n' {
			c.addToken(start, Token{Type: TOK_SEMI})
			c.pos++
			continue
		}
		if unicode.IsSpace(rune(ch)) {
			c.pos++
			continue
		}
		if ch == '#' {
			for c.pos < len(c.input) && c.input[c.pos] != '\n' {
				c.pos++
			}
			continue
		}
		if unicode.IsDigit(rune(ch)) {
			c.addToken(start, c.lexNumber())
			continue
		}
		if isIdentStart(rune(ch)) {
			var name strings.Builder
			for c.pos < len(c.input) && isIdentCont(rune(c.input[c.pos])) {
				name.WriteByte(c.input[c.pos])
				c.pos++
			}
			c.addToken(start, Token{Type: TOK_IDENT, Name: name.String()})
			continue
		}
		if ch == '+' {
			if c.pos+1 < len(c.input) && c.input[c.pos+1] == '=' {
				c.addToken(start, Token{Type: TOK_PLUS_ASSIGN})
				c.pos += 2
				continue
			}
			c.addToken(start, Token{Type: TOK_PLUS})
			c.pos++
			continue
		}
		if ch == '-' {
			if c.pos+1 < len(c.input) && c.input[c.pos+1] == '=' {
				c.addToken(start, Token{Type: TOK_MINUS_ASSIGN})
				c.pos += 2
				continue
			}
			c.addToken(start, Token{Type: TOK_MINUS})
			c.pos++
			continue
		}
		if ch == '*' {
			if c.pos+1 < len(c.input) && c.input[c.pos+1] == '=' {
				c.addToken(start, Token{Type: TOK_MUL_ASSIGN})
				c.pos += 2
				continue
			}
			c.addToken(start, Token{Type: TOK_MUL})
			c.pos++
			continue
		}
		if ch == '/' {
			if c.pos+1 < len(c.input) && c.input[c.pos+1] == '=' {
				c.addToken(start, Token{Type: TOK_DIV_ASSIGN})
				c.pos += 2
				continue
			}
			c.addToken(start, Token{Type: TOK_DIV})
			c.pos++
			continue
		}
		if ch == '%' {
			if c.pos+1 < len(c.input) && c.input[c.pos+1] == '=' {
				c.addToken(start, Token{Type: TOK_MOD_ASSIGN})
				c.pos += 2
				continue
			}
			c.addToken(start, Token{Type: TOK_MOD})
			c.pos++
			continue
		}
		if ch == '(' {
			c.addToken(start, Token{Type: TOK_LPAREN})
			c.pos++
			continue
		}
		if ch == ')' {
			c.addToken(start, Token{Type: TOK_RPAREN})
			c.pos++
			continue
		}
		if ch == '{' {
			c.addToken(start, Token{Type: TOK_LBRACE})
			c.pos++
			continue
		}
		if ch == '}' {
			c.addToken(start, Token{Type: TOK_RBRACE})
			c.pos++
			continue
		}
		if ch == '[' {
			c.addToken(start, Token{Type: TOK_LBRACKET})
			c.pos++
			continue
		}
		if ch == ']' {
			c.addToken(start, Token{Type: TOK_RBRACKET})
			c.pos++
			continue
		}
		if ch == '=' {
			if c.pos+1 < len(c.input) && c.input[c.pos+1] == '=' {
				c.addToken(start, Token{Type: TOK_EQ})
				c.pos += 2
				continue
			}
			c.addToken(start, Token{Type: TOK_ASSIGN})
			c.pos++
			continue
		}
		if ch == '!' {
			if c.pos+1 < len(c.input) && c.input[c.pos+1] == '=' {
				c.addToken(start, Token{Type: TOK_NE})
				c.pos += 2
				continue
			}
			c.addToken(start, Token{Type: TOK_NOT})
			c.pos++
			continue
		}
		if ch == '&' {
			if c.pos+1 < len(c.input) && c.input[c.pos+1] == '&' {
				c.addToken(start, Token{Type: TOK_AND})
				c.pos += 2
				continue
			}
			if c.pos+1 < len(c.input) && c.input[c.pos+1] == '=' {
				c.addToken(start, Token{Type: TOK_BITAND_ASSIGN})
				c.pos += 2
				continue
			}
			c.addToken(start, Token{Type: TOK_BITAND})
			c.pos++
			continue
		}
		if ch == '|' {
			if c.pos+1 < len(c.input) && c.input[c.pos+1] == '|' {
				c.addToken(start, Token{Type: TOK_OR})
				c.pos += 2
				continue
			}
			if c.pos+1 < len(c.input) && c.input[c.pos+1] == '=' {
				c.addToken(start, Token{Type: TOK_BITOR_ASSIGN})
				c.pos += 2
				continue
			}
			c.addToken(start, Token{Type: TOK_BITOR})
			c.pos++
			continue
		}
		if ch == '^' {
			if c.pos+1 < len(c.input) && c.input[c.pos+1] == '=' {
				c.addToken(start, Token{Type: TOK_BITXOR_ASSIGN})
				c.pos += 2
				continue
			}
			c.addToken(start, Token{Type: TOK_BITXOR})
			c.pos++
			continue
		}
		if ch == '~' {
			c.addToken(start, Token{Type: TOK_BITNOT})
			c.pos++
			continue
		}
		if ch == '<' {
			if c.pos+1 < len(c.input) && c.input[c.pos+1] == '=' {
				c.addToken(start, Token{Type: TOK_LE})
				c.pos += 2
				continue
			}
			if c.pos+1 < len(c.input) && c.input[c.pos+1] == '<' {
				if c.pos+2 < len(c.input) && c.input[c.pos+2] == '=' {
					c.addToken(start, Token{Type: TOK_SHL_ASSIGN})
					c.pos += 3
					continue
				}
				c.addToken(start, Token{Type: TOK_SHL})
				c.pos += 2
				continue
			}
			c.addToken(start, Token{Type: TOK_LT})
			c.pos++
			continue
		}
		if ch == '>' {
			if c.pos+1 < len(c.input) && c.input[c.pos+1] == '=' {
				c.addToken(start, Token{Type: TOK_GE})
				c.pos += 2
				continue
			}
			if c.pos+1 < len(c.input) && c.input[c.pos+1] == '>' {
				if c.pos+2 < len(c.input) && c.input[c.pos+2] == '=' {
					c.addToken(start, Token{Type: TOK_SHR_ASSIGN})
					c.pos += 3
					continue
				}
				c.addToken(start, Token{Type: TOK_SHR})
				c.pos += 2
				continue
			}
			c.addToken(start, Token{Type: TOK_GT})
			c.pos++
			continue
		}
		if ch == ',' {
			c.addToken(start, Token{Type: TOK_COMMA})
			c.pos++
			continue
		}
		if ch == ';' {
			c.addToken(start, Token{Type: TOK_SEMI})
			c.pos++
			continue
		}
		if ch == '\'' {
			c.addToken(start, c.lexChar())
			continue
		}
		if ch == '"' {
			c.pos++
			var sb strings.Builder
			for c.pos < len(c.input) && c.input[c.pos] != '"' {
				if c.input[c.pos] == '\\' && c.pos+1 < len(c.input) {
					switch c.input[c.pos+1] {
					case 'n':
						sb.WriteByte('\n')
					case 't':
						sb.WriteByte('\t')
					case '\\':
						sb.WriteByte('\\')
					case '"':
						sb.WriteByte('"')
					default:
						c.lexError(c.pos, "unknown escape: \\%c", c.input[c.pos+1])
					}
					c.pos += 2
					continue
				}
				sb.WriteByte(c.input[c.pos])
				c.pos++
			}
			if c.pos >= len(c.input) {
				c.lexError(start, "unterminated string")
			}
			c.pos++
			c.addToken(start, Token{Type: TOK_STRING, Name: sb.String()})
			continue
		}
		c.lexError(start, "unknown char: %c", ch)
	}
	c.addToken(len(c.input), Token{Type: TOK_EOF})
	return nil
}

func (c *Compiler) lexChar() Token {
	start := c.pos
	c.pos++ // skip opening '\''
	if c.pos >= len(c.input) {
		c.lexError(start, "unterminated char literal")
	}
	var val int
	if c.input[c.pos] == '\\' {
		escPos := c.pos
		c.pos++
		if c.pos >= len(c.input) {
			c.lexError(start, "unterminated char literal")
		}
		switch c.input[c.pos] {
		case 'n':
			val = '\n'
		case 't':
			val = '\t'
		case 'r':
			val = '\r'
		case '0':
			val = 0
		case '\\':
			val = '\\'
		case '\'':
			val = '\''
		default:
			c.lexError(escPos, "unknown char escape: \\%c", c.input[c.pos])
		}
		c.pos++
	} else {
		r, size := utf8.DecodeRuneInString(c.input[c.pos:])
		val = int(r)
		c.pos += size
	}
	if c.pos >= len(c.input) || c.input[c.pos] != '\'' {
		c.lexError(start, "unterminated char literal")
	}
	c.pos++ // skip closing '\''
	return Token{Type: TOK_NUM, Value: val}
}

func hexDigit(ch byte) (int, bool) {
	switch {
	case ch >= '0' && ch <= '9':
		return int(ch - '0'), true
	case ch >= 'a' && ch <= 'f':
		return int(ch-'a') + 10, true
	case ch >= 'A' && ch <= 'F':
		return int(ch-'A') + 10, true
	}
	return 0, false
}

// lexNumber reads integer (decimal, 0x hex, 0b binary, 0o octal) or float literals.
// Returns TOK_NUM or TOK_FNUM. The fractional part is built as an integer
// mantissa and divided once by 10^n so the result is single-rounded (matches
// strconv.ParseFloat for inputs that fit in int64).
func (c *Compiler) lexNumber() Token {
	start := c.pos
	if c.input[c.pos] == '0' && c.pos+1 < len(c.input) {
		next := c.input[c.pos+1]
		if next == 'x' || next == 'X' {
			c.pos += 2
			value := 0
			digits := 0
			for c.pos < len(c.input) {
				if c.input[c.pos] == '_' {
					c.pos++
					continue
				}
				d, ok := hexDigit(c.input[c.pos])
				if !ok {
					break
				}
				value = value*16 + d
				digits++
				c.pos++
			}
			if digits == 0 {
				c.lexError(start, "invalid hex literal")
			}
			return Token{Type: TOK_NUM, Value: value}
		}
		if next == 'b' || next == 'B' {
			c.pos += 2
			value := 0
			digits := 0
			for c.pos < len(c.input) {
				if c.input[c.pos] == '_' {
					c.pos++
					continue
				}
				if c.input[c.pos] != '0' && c.input[c.pos] != '1' {
					break
				}
				value = value*2 + int(c.input[c.pos]-'0')
				digits++
				c.pos++
			}
			if digits == 0 {
				c.lexError(start, "invalid binary literal")
			}
			return Token{Type: TOK_NUM, Value: value}
		}
		if next == 'o' || next == 'O' {
			c.pos += 2
			value := 0
			digits := 0
			for c.pos < len(c.input) {
				if c.input[c.pos] == '_' {
					c.pos++
					continue
				}
				if c.input[c.pos] < '0' || c.input[c.pos] > '7' {
					break
				}
				value = value*8 + int(c.input[c.pos]-'0')
				digits++
				c.pos++
			}
			if digits == 0 {
				c.lexError(start, "invalid octal literal")
			}
			return Token{Type: TOK_NUM, Value: value}
		}
	}
	value := 0
	for c.pos < len(c.input) && (unicode.IsDigit(rune(c.input[c.pos])) || c.input[c.pos] == '_') {
		if c.input[c.pos] == '_' {
			c.pos++
			continue
		}
		value = value*10 + int(c.input[c.pos]-'0')
		c.pos++
	}
	if c.pos+1 < len(c.input) && c.input[c.pos] == '.' && unicode.IsDigit(rune(c.input[c.pos+1])) {
		c.pos++
		mantissa := value
		scale := 1
		for c.pos < len(c.input) && unicode.IsDigit(rune(c.input[c.pos])) {
			mantissa = mantissa*10 + int(c.input[c.pos]-'0')
			scale *= 10
			c.pos++
		}
		return Token{Type: TOK_FNUM, Float: float64(mantissa) / float64(scale)}
	}
	return Token{Type: TOK_NUM, Value: value}
}

func (c *Compiler) peek() Token {
	if c.tokenPos >= len(c.tokens) {
		line, col := c.lineCol(len(c.input))
		return Token{Type: TOK_EOF, Line: line, Col: col}
	}
	return c.tokens[c.tokenPos]
}

func (c *Compiler) consume(typ TokenType) Token {
	tok := c.peek()
	if tok.Type == typ {
		c.tokenPos++
		return tok
	}
	c.errorAt(tok.Line, tok.Col, "expected %s, got %s", typ, tok.Type)
	return Token{}
}
