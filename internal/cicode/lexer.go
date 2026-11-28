package cicode

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

type tokenKind uint8

const (
	tokenIdentifier tokenKind = iota + 1
	tokenNumber
	tokenString
	tokenComment
	tokenWhitespace
	tokenOperator
	tokenPunctuation
)

type token struct {
	text        string
	span        Span
	kind        tokenKind
	ident       bool
	lineComment bool
	newlines    int
}

type LexicalTokenKind uint8

const (
	LexicalIdentifier LexicalTokenKind = iota + 1
	LexicalString
	LexicalComment
)

type LexicalToken struct {
	Text string
	Span Span
	Kind LexicalTokenKind
}

var multiCharOperators = [...]string{":=", "<=", ">=", "<>", "==", "!=", "+=", "-=", "*=", "/=", "&&", "||"}

func matchMultiCharOperator(s string) string {
	if len(s) < 2 {
		return ""
	}
	prefix := s[:2]
	for _, op := range multiCharOperators {
		if prefix == op {
			return op
		}
	}
	return ""
}

// lex returns all source tokens, including whitespace, comments, and strings,
// so callers share the same Cicode boundaries and byte spans.
func lex(source string) ([]token, []Diagnostic) {
	tokens := make([]token, 0, len(source)/5)
	diagnostics := make([]Diagnostic, 0)
	for index := 0; index < len(source); {
		start := index
		r, size := utf8.DecodeRuneInString(source[index:])
		if unicode.IsSpace(r) {
			newlines := 0
			for index < len(source) {
				current, currentSize := utf8.DecodeRuneInString(source[index:])
				if !unicode.IsSpace(current) {
					break
				}
				if current == '\r' {
					newlines++
					index += currentSize
					if index < len(source) && source[index] == '\n' {
						index++
					}
					continue
				}
				if current == '\n' {
					newlines++
				}
				index += currentSize
			}
			tokens = append(tokens, token{
				text: source[start:index], span: Span{Start: start, End: index},
				kind: tokenWhitespace, newlines: newlines,
			})
			continue
		}

		if r == '!' || r == '/' && index+1 < len(source) && source[index+1] == '/' {
			if r == '/' {
				index += 2
			} else {
				index += size
			}
			for index < len(source) && source[index] != '\n' && source[index] != '\r' {
				index++
			}
			tokens = append(tokens, token{
				text: source[start:index], span: Span{Start: start, End: index},
				kind: tokenComment, lineComment: true,
			})
			continue
		}
		if r == '/' && index+1 < len(source) && source[index+1] == '*' {
			index += 2
			for index+1 < len(source) && source[index:index+2] != "*/" {
				_, commentSize := utf8.DecodeRuneInString(source[index:])
				index += commentSize
			}
			closed := index+1 < len(source)
			if closed {
				index += 2
			} else {
				diagnostics = append(diagnostics, Diagnostic{
					Message: "unterminated block comment",
					Span:    Span{Start: start, End: len(source)},
				})
				index = len(source)
			}
			tokens = append(tokens, token{
				text: source[start:index], span: Span{Start: start, End: index}, kind: tokenComment,
			})
			continue
		}
		if r == '"' || r == '\'' {
			quote := r
			index += size
			closed := false
			for index < len(source) {
				current, currentSize := utf8.DecodeRuneInString(source[index:])
				index += currentSize
				if current != quote {
					continue
				}
				if index >= 2 && source[index-2] == '^' || quote == '\'' && index >= 2 && source[index-2] == '\\' {
					continue
				}
				if index < len(source) && source[index] == byte(quote) {
					index++
					continue
				}
				closed = true
				break
			}
			if !closed {
				diagnostics = append(diagnostics, Diagnostic{
					Message: "unterminated string literal",
					Span:    Span{Start: start, End: len(source)},
				})
			}
			tokens = append(tokens, token{
				text: source[start:index], span: Span{Start: start, End: index}, kind: tokenString,
			})
			continue
		}
		if isIdentifierStart(r) {
			index += size
			for index < len(source) {
				current, currentSize := utf8.DecodeRuneInString(source[index:])
				if !isIdentifierContinue(current) {
					break
				}
				index += currentSize
			}
			tokens = append(tokens, token{
				text: source[start:index], span: Span{Start: start, End: index}, kind: tokenIdentifier, ident: true,
			})
			continue
		}
		if unicode.IsDigit(r) {
			index += size
			if r == '0' && index < len(source) && (source[index] == 'x' || source[index] == 'X') {
				index++
				digitsStart := index
				for index < len(source) && isHexDigit(source[index]) {
					index++
				}
				if index > digitsStart {
					tokens = append(tokens, token{
						text: source[start:index], span: Span{Start: start, End: index}, kind: tokenNumber,
					})
					continue
				}
				index = start + size
			}
			for index < len(source) {
				current, currentSize := utf8.DecodeRuneInString(source[index:])
				if !unicode.IsDigit(current) {
					break
				}
				index += currentSize
			}
			if index+1 < len(source) && source[index] == '.' && unicode.IsDigit(rune(source[index+1])) {
				index++
				for index < len(source) && source[index] >= '0' && source[index] <= '9' {
					index++
				}
			}
			exponentStart := index
			if index < len(source) && (source[index] == 'e' || source[index] == 'E') {
				index++
				if index < len(source) && (source[index] == '+' || source[index] == '-') {
					index++
				}
				digitsStart := index
				for index < len(source) && source[index] >= '0' && source[index] <= '9' {
					index++
				}
				if index == digitsStart {
					index = exponentStart
				}
			}
			tokens = append(tokens, token{
				text: source[start:index], span: Span{Start: start, End: index}, kind: tokenNumber,
			})
			continue
		}

		matched := matchMultiCharOperator(source[index:])
		if matched == "" {
			matched = source[index : index+size]
		}
		kind := tokenPunctuation
		if matched == ":=" || strings.ContainsRune("+-*/%=<>!&|^", rune(matched[0])) {
			kind = tokenOperator
		}
		index += len(matched)
		tokens = append(tokens, token{
			text: matched, span: Span{Start: start, End: index}, kind: kind,
		})
	}
	return tokens, diagnostics
}

// LexicalTokens returns identifiers, strings, and comments with byte-based spans.
func LexicalTokens(source string) []LexicalToken {
	tokens, _ := lex(source)
	result := make([]LexicalToken, 0, len(tokens))
	for _, item := range tokens {
		var kind LexicalTokenKind
		switch item.kind {
		case tokenIdentifier:
			kind = LexicalIdentifier
		case tokenString:
			kind = LexicalString
		case tokenComment:
			kind = LexicalComment
		default:
			continue
		}
		result = append(result, LexicalToken{Text: item.text, Span: item.span, Kind: kind})
	}
	return result
}

func codeTokens(tokens []token) []token {
	filtered := make([]token, 0, len(tokens))
	for _, item := range tokens {
		if item.kind != tokenWhitespace && item.kind != tokenComment && item.kind != tokenString {
			filtered = append(filtered, item)
		}
	}
	return filtered
}

func isIdentifierStart(r rune) bool {
	return r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= utf8.RuneSelf && unicode.IsLetter(r))
}

func isIdentifierContinue(r rune) bool {
	return isIdentifierStart(r) || (r >= '0' && r <= '9') || (r >= utf8.RuneSelf && unicode.IsDigit(r))
}

func isHexDigit(value byte) bool {
	return value >= '0' && value <= '9' || value >= 'a' && value <= 'f' || value >= 'A' && value <= 'F'
}
