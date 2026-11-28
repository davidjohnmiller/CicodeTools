package cicode

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

type formatToken struct {
	text        string
	word        bool
	comment     bool
	lineComment bool
	newline     int
}

// Format applies the canonical whitespace and block layout to Cicode source.
func Format(source string) string {
	tokens := scanFormatTokens(source)
	var output strings.Builder
	var line strings.Builder
	depth := 0
	previous := ""
	previousUnaryOperator := false
	blankLines := 0
	hasOutput := false
	functionHeader := false
	functionParentheses := 0
	functionHasParentheses := false

	writeIndent := func(b *strings.Builder, n int) {
		for range n {
			b.WriteByte('\t')
		}
	}
	flush := func() {
		if line.Len() == 0 {
			return
		}
		output.WriteString(line.String())
		output.WriteByte('\n')
		line.Reset()
		previous = ""
		previousUnaryOperator = false
		blankLines = 0
		hasOutput = true
	}
	writeToken := func(token formatToken) {
		if line.Len() == 0 {
			writeIndent(&line, depth)
		} else if needsFormatSpace(previous, token, previousUnaryOperator) {
			line.WriteByte(' ')
		}
		prior := previous
		line.WriteString(token.text)
		previous = token.text
		previousUnaryOperator = isUnaryFormatOperator(token.text, prior)
	}

	for tokenIndex, token := range tokens {
		if token.newline > 0 {
			flush()
			if hasOutput && blankLines == 0 && token.newline > 1 {
				output.WriteByte('\n')
				blankLines++
			}
			if functionHeader && !functionHasParentheses {
				depth++
				functionHeader = false
			}
			continue
		}

		if token.comment && strings.ContainsAny(token.text, "\r\n") {
			flush()
			writeIndent(&output, depth)
			output.WriteString(token.text)
			if !strings.HasSuffix(token.text, "\n") && !strings.HasSuffix(token.text, "\r") {
				output.WriteByte('\n')
			}
			hasOutput = true
			blankLines = 0
			previous = ""
			previousUnaryOperator = false
			continue
		}

		word := strings.ToUpper(token.text)
		if token.word && word == "FUNCTION" && depth == 0 && output.Len() > 0 && blankLines == 0 {
			output.WriteByte('\n')
			blankLines++
		}
		if token.word && isFormatCloser(word) {
			flush()
			if depth > 0 {
				depth--
			}
		}
		if token.word && (word == "ELSE" || word == "ELSIF") {
			flush()
			if depth > 0 {
				depth--
			}
		}

		writeToken(token)
		if token.word && word == "FUNCTION" {
			functionHeader = true
			functionHasParentheses = false
			functionParentheses = 0
		}
		if functionHeader && token.text == "(" {
			functionHasParentheses = true
			functionParentheses++
		} else if functionHeader && token.text == ")" && functionHasParentheses {
			functionParentheses--
			if functionParentheses == 0 {
				flush()
				depth++
				functionHeader = false
			}
		}

		if token.text == ";" && (tokenIndex+1 == len(tokens) || !tokens[tokenIndex+1].lineComment) || token.lineComment {
			flush()
			continue
		}
		if token.word && isFormatLineEnd(word) {
			flush()
			switch word {
			case "THEN", "DO", "BEGIN", "OF", "REPEAT":
				depth++
			case "ELSE", "ELSIF":
				depth++
			}
		}
	}
	flush()
	return output.String()
}

func isFormatCloser(word string) bool {
	switch word {
	case "END", "ENDIF", "ENDWHILE", "ENDFOR", "ENDCASE", "UNTIL":
		return true
	default:
		return false
	}
}

func isFormatLineEnd(word string) bool {
	switch word {
	case "THEN", "DO", "BEGIN", "OF", "REPEAT", "ELSE", "ELSIF", "END", "ENDIF", "ENDWHILE", "ENDFOR", "ENDCASE", "UNTIL":
		return true
	default:
		return false
	}
}

func needsFormatSpace(previous string, token formatToken, previousUnaryOperator bool) bool {
	if token.comment {
		return true
	}
	if previousUnaryOperator {
		return false
	}
	if previous == "" || previous == "(" || previous == "[" || previous == "." {
		return false
	}
	if strings.HasPrefix(previous, "/*") {
		return token.text != ")" && token.text != "]" && token.text != "," && token.text != ";"
	}
	if token.text == ")" || token.text == "]" || token.text == "," || token.text == ";" || token.text == "." {
		return false
	}
	if token.text == "(" {
		previousWord := strings.ToUpper(previous)
		return previousWord == "IF" || previousWord == "WHILE" || previousWord == "FOR" || previousWord == "CASE"
	}
	if isFormatOperator(previous) || isFormatOperator(token.text) {
		return true
	}
	return isFormatWord(previous) && token.word || previous == "," || previous == ")" || previous == "]"
}

func isUnaryFormatOperator(token, previous string) bool {
	if token != "+" && token != "-" {
		return false
	}
	if previous == "" || previous == "(" || previous == "[" || previous == "," || isFormatOperator(previous) {
		return true
	}
	switch strings.ToUpper(previous) {
	case "RETURN", "THEN", "DO", "TO", "OF", "NOT":
		return true
	default:
		return false
	}
}

func isFormatWord(text string) bool {
	if text == "" {
		return false
	}
	r, _ := utf8.DecodeRuneInString(text)
	return unicode.IsLetter(r) || r == '_' || unicode.IsDigit(r) || r == '\'' || r == '"'
}

func isFormatOperator(text string) bool {
	switch toUpperASCII(text) {
	case "=", ":=", "+", "-", "*", "/", "%", "<", ">", "<=", ">=", "<>", "==", "!=", "+=", "-=", "*=", "/=", "AND", "OR":
		return true
	default:
		return false
	}
}

func scanFormatTokens(source string) []formatToken {
	lexed, _ := lex(source)
	tokens := make([]formatToken, 0, len(lexed))
	for _, item := range lexed {
		switch item.kind {
		case tokenWhitespace:
			if item.newlines > 0 {
				tokens = append(tokens, formatToken{newline: item.newlines})
			}
		case tokenComment:
			tokens = append(tokens, formatToken{text: item.text, comment: true, lineComment: item.lineComment})
		case tokenString:
			tokens = append(tokens, formatToken{text: item.text, word: true})
		case tokenIdentifier:
			word := toUpperASCII(item.text)
			if _, keyword := nonReferences[word]; keyword || isTypeName(word) {
				item.text = word
			}
			tokens = append(tokens, formatToken{text: item.text, word: true})
		case tokenNumber:
			tokens = append(tokens, formatToken{text: item.text, word: true})
		default:
			tokens = append(tokens, formatToken{text: item.text})
		}
	}
	return tokens
}
