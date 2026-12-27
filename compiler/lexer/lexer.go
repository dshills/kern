package lexer

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Error is a lexical error at a byte offset.
type Error struct {
	Start, End int
	Msg        string
}

func (e Error) Error() string { return fmt.Sprintf("%d: %s", e.Start, e.Msg) }

// Lex tokenizes src. Newline tokens are emitted only where a statement may
// end (after an identifier, literal, closing bracket, '?', or one of the
// keywords return/break/continue/true/false/self), following Go's rule, so
// expressions may continue across lines after operators and commas.
func Lex(src []byte) ([]Token, []Error) {
	l := &lexer{
		src:    src,
		srcStr: string(src),
		toks:   make([]Token, 0, len(src)/4+8),
	}
	l.run()
	return l.toks, l.errs
}

// Comment is one `//` line comment. Text is the source text from the marker
// to the end of the line, excluding the line terminator. OwnLine reports that
// only whitespace precedes the comment on its line.
type Comment struct {
	Start, End int
	Text       string
	OwnLine    bool
}

// LexWithComments is Lex, additionally returning every comment in source
// order. Fixture header lines (`//!`) are returned as comments too. The
// tokens and errors are identical to those of Lex.
func LexWithComments(src []byte) ([]Token, []Comment, []Error) {
	l := &lexer{
		src:          src,
		srcStr:       string(src),
		toks:         make([]Token, 0, len(src)/4+8),
		keepComments: true,
	}
	l.run()
	return l.toks, l.comments, l.errs
}

type lexer struct {
	src          []byte
	srcStr       string
	pos          int
	toks         []Token
	errs         []Error
	keepComments bool
	comments     []Comment
}

func (l *lexer) emit(k Kind, start, end int, text string) {
	l.toks = append(l.toks, Token{Kind: k, Text: text, Start: start, End: end})
}

func (l *lexer) lastAllowsNewline() bool {
	if len(l.toks) == 0 {
		return false
	}
	switch l.toks[len(l.toks)-1].Kind {
	case Ident, Int, Float, String, RParen, RBrack, RBrace, Question,
		KwReturn, KwBreak, KwContinue, KwTrue, KwFalse, KwSelf, Underscore:
		return true
	}
	return false
}

func (l *lexer) run() {
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		switch {
		case c == '\n':
			if l.lastAllowsNewline() {
				l.emit(Newline, l.pos, l.pos+1, "\n")
			}
			l.pos++
		case c == ' ' || c == '\t' || c == '\r':
			l.pos++
		case c == '/' && l.peek(1) == '/':
			start := l.pos
			for l.pos < len(l.src) && l.src[l.pos] != '\n' {
				l.pos++
			}
			if l.keepComments {
				end := l.pos
				if end > start && l.src[end-1] == '\r' {
					end--
				}
				l.comments = append(l.comments, Comment{Start: start, End: end, Text: l.srcStr[start:end], OwnLine: l.ownLine(start)})
			}
		case c == '"':
			l.lexString()
		case isDigit(c):
			l.lexNumber()
		case c == '_' || isLetter(c):
			l.lexIdent()
		default:
			l.lexPunct()
		}
	}
	if l.lastAllowsNewline() {
		l.emit(Newline, l.pos, l.pos, "\n")
	}
	l.emit(EOF, l.pos, l.pos, "")
}

// ownLine reports whether only spaces and tabs precede offset start on its line.
func (l *lexer) ownLine(start int) bool {
	for i := start - 1; i >= 0; i-- {
		switch l.src[i] {
		case ' ', '\t', '\r':
			continue
		case '\n':
			return true
		default:
			return false
		}
	}
	return true
}

func (l *lexer) peek(n int) byte {
	if l.pos+n < len(l.src) {
		return l.src[l.pos+n]
	}
	return 0
}

func isDigit(c byte) bool  { return c >= '0' && c <= '9' }
func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80 }

func (l *lexer) lexIdent() {
	start := l.pos
	if c := l.src[l.pos]; c >= 0x80 {
		if r, _ := utf8.DecodeRune(l.src[l.pos:]); !unicode.IsLetter(r) {
			l.lexPunct() // a leading non-letter rune (digit, symbol, invalid byte)
			return
		}
	}
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		if c == '_' || isDigit(c) || isLetter(c) {
			if c >= 0x80 {
				r, n := utf8.DecodeRune(l.src[l.pos:])
				if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
					break
				}
				l.pos += n
				continue
			}
			l.pos++
			continue
		}
		break
	}
	if l.pos == start {
		// a non-ASCII byte that is not a letter: report and advance
		l.lexPunct()
		return
	}
	text := l.srcStr[start:l.pos]
	if k, ok := keywords[text]; ok {
		l.emit(k, start, l.pos, text)
		return
	}
	l.emit(Ident, start, l.pos, text)
}

var primSuffixes = []string{"isize", "usize", "i8", "i16", "i32", "i64", "u8", "u16", "u32", "u64", "f32", "f64"}

func (l *lexer) lexNumber() {
	start := l.pos
	isFloat := false
	for l.pos < len(l.src) && (isDigit(l.src[l.pos]) || l.src[l.pos] == '_') {
		l.pos++
	}
	if l.pos < len(l.src) && l.src[l.pos] == '.' && isDigit(l.peek(1)) {
		isFloat = true
		l.pos++
		for l.pos < len(l.src) && isDigit(l.src[l.pos]) {
			l.pos++
		}
	}
	if l.pos < len(l.src) {
		c := l.src[l.pos]
		if c == 'i' || c == 'u' || c == 'f' {
			rest := l.srcStr[l.pos:]
			for _, s := range primSuffixes {
				if strings.HasPrefix(rest, s) {
					after := l.pos + len(s)
					if after < len(l.src) && (isLetter(l.src[after]) || isDigit(l.src[after]) || l.src[after] == '_') {
						continue
					}
					l.pos = after
					break
				}
			}
		}
	}
	k := Int
	if isFloat {
		k = Float
	}
	l.emit(k, start, l.pos, l.srcStr[start:l.pos])
}

// hexVal is the value of a hexadecimal digit, or -1.
func hexVal(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

func (l *lexer) lexString() {
	start := l.pos
	l.pos++ // opening quote
	// Fast path: scan unescaped string contents directly into a slice of srcStr.
	bodyStart := l.pos
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		if c == '"' {
			text := l.srcStr[bodyStart:l.pos]
			l.pos++
			l.emit(String, start, l.pos, text)
			return
		}
		if c == '\\' {
			break
		}
		if c == '\n' {
			text := l.srcStr[bodyStart:l.pos]
			l.errs = append(l.errs, Error{start, l.pos, "unterminated string"})
			l.emit(String, start, l.pos, text)
			return
		}
		l.pos++
	}
	if l.pos >= len(l.src) {
		l.errs = append(l.errs, Error{start, l.pos, "unterminated string"})
		l.emit(String, start, l.pos, l.srcStr[bodyStart:l.pos])
		return
	}
	var sb strings.Builder
	sb.WriteString(l.srcStr[bodyStart:l.pos])
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		switch c {
		case '"':
			l.pos++
			l.emit(String, start, l.pos, sb.String())
			return
		case '\\':
			if l.pos+1 >= len(l.src) {
				l.pos++
				continue
			}
			l.pos++
			switch l.src[l.pos] {
			case 'n':
				sb.WriteByte('\n')
			case 't':
				sb.WriteByte('\t')
			case 'r':
				sb.WriteByte('\r')
			case 'x':
				// \xHH: the byte with that value, two hexadecimal digits
				if l.pos+2 < len(l.src) && hexVal(l.src[l.pos+1]) >= 0 && hexVal(l.src[l.pos+2]) >= 0 {
					sb.WriteByte(byte(hexVal(l.src[l.pos+1])<<4 | hexVal(l.src[l.pos+2])))
					l.pos += 2
				} else {
					l.errs = append(l.errs, Error{l.pos - 1, l.pos + 1, "unknown escape"})
				}
			case '"':
				sb.WriteByte('"')
			case '\\':
				sb.WriteByte('\\')
			case '0':
				sb.WriteByte(0)
			default:
				l.errs = append(l.errs, Error{l.pos - 1, l.pos + 1, "unknown escape"})
			}
			l.pos++
		case '\n':
			l.errs = append(l.errs, Error{start, l.pos, "unterminated string"})
			l.emit(String, start, l.pos, sb.String())
			return
		default:
			sb.WriteByte(c)
			l.pos++
		}
	}
	l.errs = append(l.errs, Error{start, l.pos, "unterminated string"})
	l.emit(String, start, l.pos, sb.String())
}

func (l *lexer) lexPunct() {
	c := l.src[l.pos]
	n := l.peek(1)
	switch c {
	case '(':
		l.emit(LParen, l.pos, l.pos+1, "(")
		l.pos++
		return
	case ')':
		l.emit(RParen, l.pos, l.pos+1, ")")
		l.pos++
		return
	case '[':
		l.emit(LBrack, l.pos, l.pos+1, "[")
		l.pos++
		return
	case ']':
		l.emit(RBrack, l.pos, l.pos+1, "]")
		l.pos++
		return
	case '{':
		l.emit(LBrace, l.pos, l.pos+1, "{")
		l.pos++
		return
	case '}':
		l.emit(RBrace, l.pos, l.pos+1, "}")
		l.pos++
		return
	case ',':
		l.emit(Comma, l.pos, l.pos+1, ",")
		l.pos++
		return
	case ';':
		l.emit(Semi, l.pos, l.pos+1, ";")
		l.pos++
		return
	case '+':
		l.emit(Plus, l.pos, l.pos+1, "+")
		l.pos++
		return
	case '*':
		l.emit(Star, l.pos, l.pos+1, "*")
		l.pos++
		return
	case '/':
		l.emit(Slash, l.pos, l.pos+1, "/")
		l.pos++
		return
	case '%':
		l.emit(Percent, l.pos, l.pos+1, "%")
		l.pos++
		return
	case '^':
		l.emit(Caret, l.pos, l.pos+1, "^")
		l.pos++
		return
	case '?':
		l.emit(Question, l.pos, l.pos+1, "?")
		l.pos++
		return
	case '.':
		if n == '.' {
			l.emit(DotDot, l.pos, l.pos+2, "..")
			l.pos += 2
			return
		}
		l.emit(Dot, l.pos, l.pos+1, ".")
		l.pos++
		return
	case ':':
		if n == '=' {
			l.emit(ColonEq, l.pos, l.pos+2, ":=")
			l.pos += 2
			return
		}
		l.emit(Colon, l.pos, l.pos+1, ":")
		l.pos++
		return
	case '-':
		if n == '>' {
			l.emit(Arrow, l.pos, l.pos+2, "->")
			l.pos += 2
			return
		}
		l.emit(Minus, l.pos, l.pos+1, "-")
		l.pos++
		return
	case '=':
		if n == '>' {
			l.emit(FatArrow, l.pos, l.pos+2, "=>")
			l.pos += 2
			return
		}
		if n == '=' {
			l.emit(Eq, l.pos, l.pos+2, "==")
			l.pos += 2
			return
		}
		l.emit(Assign, l.pos, l.pos+1, "=")
		l.pos++
		return
	case '!':
		if n == '=' {
			l.emit(Ne, l.pos, l.pos+2, "!=")
			l.pos += 2
			return
		}
		l.emit(Bang, l.pos, l.pos+1, "!")
		l.pos++
		return
	case '<':
		if n == '=' {
			l.emit(Le, l.pos, l.pos+2, "<=")
			l.pos += 2
			return
		}
		if n == '<' {
			l.emit(Shl, l.pos, l.pos+2, "<<")
			l.pos += 2
			return
		}
		l.emit(Lt, l.pos, l.pos+1, "<")
		l.pos++
		return
	case '>':
		if n == '=' {
			l.emit(Ge, l.pos, l.pos+2, ">=")
			l.pos += 2
			return
		}
		if n == '>' {
			l.emit(Shr, l.pos, l.pos+2, ">>")
			l.pos += 2
			return
		}
		l.emit(Gt, l.pos, l.pos+1, ">")
		l.pos++
		return
	case '&':
		if n == '&' {
			l.emit(AndAnd, l.pos, l.pos+2, "&&")
			l.pos += 2
			return
		}
		l.emit(Amp, l.pos, l.pos+1, "&")
		l.pos++
		return
	case '|':
		if n == '|' {
			l.emit(OrOr, l.pos, l.pos+2, "||")
			l.pos += 2
			return
		}
		l.emit(Pipe, l.pos, l.pos+1, "|")
		l.pos++
		return
	}
	rest := l.src[l.pos:]
	_, sz := utf8.DecodeRune(rest)
	l.errs = append(l.errs, Error{l.pos, l.pos + sz, fmt.Sprintf("unexpected character %q", l.srcStr[l.pos:l.pos+sz])})
	l.pos += sz
}
