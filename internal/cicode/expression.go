package cicode

import "strings"

type expressionParser struct {
	tokens []token
	index  int
}

func validExpression(tokens []token) (bool, Span) {
	if len(tokens) == 0 {
		return false, Span{}
	}
	parser := expressionParser{tokens: tokens}
	if !parser.parseBinary(1) || parser.index != len(tokens) {
		if parser.index < len(tokens) {
			return false, tokens[parser.index].span
		}
		last := tokens[len(tokens)-1].span
		return false, Span{Start: last.End, End: last.End}
	}
	return true, Span{}
}

func (parser *expressionParser) parseBinary(minimumPrecedence int) bool {
	if !parser.parseUnary() {
		return false
	}
	for parser.index < len(parser.tokens) {
		precedence := expressionPrecedence(parser.tokens[parser.index])
		if precedence < minimumPrecedence {
			break
		}
		parser.index++
		if !parser.parseBinary(precedence + 1) {
			return false
		}
	}
	return true
}

func (parser *expressionParser) parseUnary() bool {
	if parser.index < len(parser.tokens) {
		item := parser.tokens[parser.index]
		if item.text == "+" || item.text == "-" || item.ident && strings.EqualFold(item.text, "NOT") {
			parser.index++
			return parser.parseUnary()
		}
	}
	if !parser.parsePrimary() {
		return false
	}
	for parser.index < len(parser.tokens) {
		switch parser.tokens[parser.index].text {
		case "(":
			if !parser.parseCallArguments() {
				return false
			}
		case "[":
			if !parser.parseIndexArguments() {
				return false
			}
		case ".":
			parser.index++
			if parser.index >= len(parser.tokens) || !parser.tokens[parser.index].ident {
				return false
			}
			parser.index++
		case ":":
			parser.index++
			if !parser.consume("#") {
				return false
			}
			if parser.index < len(parser.tokens) && parser.tokens[parser.index].ident && (strings.EqualFold(parser.tokens[parser.index].text, "s") || strings.EqualFold(parser.tokens[parser.index].text, "d")) {
				parser.index++
			}
			if parser.index < len(parser.tokens) && parser.tokens[parser.index].kind == tokenNumber {
				parser.index++
			}
			for parser.consume("#") {
			}
			if parser.consume(".") && !parser.consume("#") {
				return false
			}
			for parser.consume("#") {
			}
		default:
			return true
		}
	}
	return true
}

func (parser *expressionParser) parsePrimary() bool {
	if parser.index >= len(parser.tokens) {
		return false
	}
	item := parser.tokens[parser.index]
	switch item.kind {
	case tokenIdentifier, tokenNumber, tokenString:
		parser.index++
		return true
	case tokenPunctuation:
		if item.text != "(" {
			return false
		}
		parser.index++
		if !parser.parseBinary(1) || !parser.consume(")") {
			return false
		}
		return true
	default:
		return false
	}
}

func (parser *expressionParser) parseCallArguments() bool {
	parser.index++
	if parser.consume(")") {
		return true
	}
	for {
		if !parser.parseBinary(1) {
			return false
		}
		if parser.consume(")") {
			return true
		}
		if !parser.consume(",") {
			return false
		}
	}
}

func (parser *expressionParser) parseIndexArguments() bool {
	parser.index++
	if parser.consume("]") {
		return false
	}
	for {
		if !parser.parseBinary(1) {
			return false
		}
		if parser.consume("]") {
			return true
		}
		if !parser.consume(",") {
			return false
		}
	}
}

func (parser *expressionParser) consume(text string) bool {
	if parser.index >= len(parser.tokens) || parser.tokens[parser.index].text != text {
		return false
	}
	parser.index++
	return true
}

func expressionPrecedence(item token) int {
	operator := strings.ToUpper(item.text)
	switch operator {
	case "OR", "||":
		return 1
	case "AND", "&&":
		return 2
	case "BITOR":
		return 3
	case "BITXOR":
		return 4
	case "BITAND":
		return 5
	case "=", "==", "!=", "<>", "<", ">", "<=", ">=":
		return 6
	case "+", "-":
		return 7
	case "*", "/", "%", "MOD", "DIV":
		return 8
	default:
		return 0
	}
}

func significantTokens(tokens []token) []token {
	filtered := make([]token, 0, len(tokens))
	for _, item := range tokens {
		if item.kind == tokenWhitespace || item.kind == tokenComment {
			continue
		}
		filtered = append(filtered, item)
	}
	return filtered
}

func validExpressionList(tokens []token) (bool, Span) {
	depth := 0
	start := 0
	for index, item := range tokens {
		if item.kind != tokenString {
			switch item.text {
			case "(", "[", "{":
				depth++
			case ")", "]", "}":
				if depth > 0 {
					depth--
				}
			}
		}
		if item.text == "," && depth == 0 {
			if start == index {
				return false, item.span
			}
			if valid, span := validExpression(tokens[start:index]); !valid {
				return false, span
			}
			start = index + 1
		}
	}
	if start >= len(tokens) {
		if len(tokens) == 0 {
			return false, Span{}
		}
		last := tokens[len(tokens)-1].span
		return false, Span{Start: last.End, End: last.End}
	}
	return validExpression(tokens[start:])
}

type expressionStatement struct {
	tokens     []token
	terminated bool
}

func validateSimpleExpressions(sourceTokens []token) []Diagnostic {
	diagnostics := make([]Diagnostic, 0)
	for _, statement := range splitStatements(sourceTokens) {
		if len(statement.tokens) == 0 {
			continue
		}
		first := statement.tokens[0]
		if first.kind == tokenOperator || expressionPrecedence(first) > 0 || strings.EqualFold(first.text, "NOT") {
			continue
		}
		if first.ident && strings.EqualFold(first.text, "RETURN") {
			expression := statement.tokens[1:]
			if len(expression) == 0 {
				continue
			}
			if valid, span := validExpression(expression); !valid && (statement.terminated || !expressionCanContinue(expression)) {
				diagnostics = append(diagnostics, Diagnostic{Message: "invalid RETURN expression", Span: span})
			}
			continue
		}
		if first.ident && isValidationKeyword(first.text) {
			continue
		}
		assignment := topLevelAssignment(statement.tokens)
		if assignment < 0 {
			continue
		}
		expression := statement.tokens[assignment+1:]
		if len(expression) == 0 {
			if statement.terminated {
				item := statement.tokens[assignment]
				diagnostics = append(diagnostics, Diagnostic{
					Message: "missing assignment expression",
					Span:    Span{Start: item.span.End, End: item.span.End},
				})
			}
			continue
		}
		if valid, span := validExpressionList(expression); !valid && (statement.terminated || !expressionCanContinue(expression)) {
			diagnostics = append(diagnostics, Diagnostic{Message: "invalid assignment expression", Span: span})
		}
	}
	return diagnostics
}

func splitStatements(sourceTokens []token) []expressionStatement {
	statements := make([]expressionStatement, 0)
	current := make([]token, 0)
	depth := 0
	flush := func(terminated bool) {
		if len(current) > 0 {
			statements = append(statements, expressionStatement{tokens: current, terminated: terminated})
			current = make([]token, 0)
		}
	}
	for _, item := range sourceTokens {
		if item.kind == tokenWhitespace {
			if item.newlines > 0 && depth == 0 {
				flush(false)
			}
			continue
		}
		if item.kind == tokenComment {
			if strings.ContainsAny(item.text, "\r\n") && depth == 0 {
				flush(false)
			}
			continue
		}
		if item.kind != tokenString {
			switch item.text {
			case "(", "[", "{":
				depth++
			case ")", "]", "}":
				if depth > 0 {
					depth--
				}
			}
		}
		if item.text == ";" && depth == 0 {
			flush(true)
			continue
		}
		current = append(current, item)
	}
	flush(false)
	return statements
}

func topLevelAssignment(tokens []token) int {
	depth := 0
	for index, item := range tokens {
		if item.kind != tokenString {
			switch item.text {
			case "(", "[", "{":
				depth++
			case ")", "]", "}":
				if depth > 0 {
					depth--
				}
			}
		}
		if depth == 0 && (item.text == "=" || item.text == ":=" || item.text == "+=" || item.text == "-=" || item.text == "*=" || item.text == "/=") {
			return index
		}
	}
	return -1
}

func isValidationKeyword(word string) bool {
	switch strings.ToUpper(word) {
	case "IF", "WHILE", "FOR", "CASE", "SELECT", "ELSE", "ELSIF", "FUNCTION", "END", "ENDIF", "ENDWHILE", "ENDFOR", "ENDCASE", "ENDSELECT", "ENDFUNCTION", "REPEAT", "UNTIL", "BEGIN", "PRIVATE", "PUBLIC", "GLOBAL", "RETURN":
		return true
	default:
		return false
	}
}

func expressionCanContinue(tokens []token) bool {
	if len(tokens) == 0 {
		return true
	}
	last := tokens[len(tokens)-1]
	return expressionPrecedence(last) > 0 || last.text == "+" || last.text == "-" || last.text == "NOT" || last.text == "(" || last.text == "[" || last.text == "," || last.text == "." || last.text == ":"
}
