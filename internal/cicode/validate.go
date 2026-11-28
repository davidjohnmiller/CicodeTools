package cicode

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

type Diagnostic struct {
	Message  string
	Span     Span
	Code     string
	Severity DiagnosticSeverity
}

type DiagnosticSeverity uint8

const (
	DiagnosticError DiagnosticSeverity = iota
	DiagnosticWarning
)

type ValidationOptions struct {
	ProjectFunctions               []FunctionDeclaration
	ObsoleteFunctions              map[string]string
	StandardFunctionParameterTypes map[string][]string
	KnownNames                     map[string]struct{}
	UnusedVariables                bool
	UndeclaredNames                bool
	TypeChecking                   bool
	StrictTypes                    bool
	StyleChecks                    bool
	MaxLineLength                  int
	MaxNestingDepth                int
}

type syntaxToken = token

type syntaxBlock struct {
	kind        string
	span        Span
	elseSeen    bool
	headerReady bool
	hasTo       bool
	hasCase     bool
}

// Validate reports selected lexical, structural, expression, and call-arity
// issues. It does not validate the complete Cicode grammar or compiler rules.
func Validate(source string) []Diagnostic {
	return ValidateWithFunctions(source, nil)
}

// ValidateWithFunctions validates source against project function declarations.
// Incomplete and ambiguous declarations remain intentionally unresolved.
func ValidateWithFunctions(source string, projectFunctions []FunctionDeclaration) []Diagnostic {
	return ValidateWithOptions(source, ValidationOptions{ProjectFunctions: projectFunctions})
}

func ValidateWithOptions(source string, options ValidationOptions) []Diagnostic {
	allTokens, diagnostics := lex(source)
	tokens := significantTokens(allTokens)
	blocks := make([]syntaxBlock, 0)
	delimiters := make([]syntaxToken, 0)
	if options.StyleChecks && options.MaxLineLength <= 0 {
		options.MaxLineLength = 120
	}
	if options.StyleChecks && options.MaxNestingDepth <= 0 {
		options.MaxNestingDepth = 6
	}

	for index := 0; index < len(tokens); index++ {
		item := tokens[index]
		if options.StyleChecks && item.ident && IsKeyword(item.text) && item.text != strings.ToUpper(item.text) {
			diagnostics = append(diagnostics, Diagnostic{
				Message:  "keyword should use uppercase spelling: " + item.text,
				Span:     item.span,
				Code:     "cicode.style.keyword-case",
				Severity: DiagnosticWarning,
			})
		}
		if !item.ident {
			switch item.text {
			case "(", "[", "{":
				delimiters = append(delimiters, item)
			case ")", "]", "}":
				if len(delimiters) == 0 {
					diagnostics = append(diagnostics, Diagnostic{
						Message: "unmatched closing delimiter " + item.text,
						Span:    item.span,
						Code:    "cicode.syntax.unmatched-closing-delimiter",
					})
					continue
				}
				opening := delimiters[len(delimiters)-1]
				if matchingDelimiter(opening.text) != item.text {
					diagnostics = append(diagnostics, Diagnostic{
						Message: "mismatched closing delimiter " + item.text,
						Span:    item.span,
					})
					continue
				}
				delimiters = delimiters[:len(delimiters)-1]
			}
			continue
		}

		word := strings.ToUpper(item.text)
		blockDepthBefore := len(blocks)
		switch word {
		case "FUNCTION":
			blocks = append(blocks, syntaxBlock{kind: "FUNCTION", span: item.span})
		case "IF":
			validateControlExpression(tokens, index, "THEN", &diagnostics)
			blocks = append(blocks, syntaxBlock{kind: word, span: item.span})
		case "WHILE":
			validateControlExpression(tokens, index, "DO", &diagnostics)
			blocks = append(blocks, syntaxBlock{kind: word, span: item.span})
		case "FOR", "REPEAT", "BEGIN", "SELECT":
			blocks = append(blocks, syntaxBlock{kind: word, span: item.span})
		case "CASE":
			if selectIndex := nearestBlock(blocks, "SELECT"); selectIndex >= 0 {
				blocks[selectIndex].hasCase = true
			} else {
				blocks = append(blocks, syntaxBlock{kind: word, span: item.span})
			}
		case "THEN", "DO", "TO":
			validateHeaderKeyword(&blocks, word, item, &diagnostics)
		case "ELSE", "ELSIF":
			if index > 0 && tokens[index-1].ident && strings.EqualFold(tokens[index-1].text, "CASE") {
				continue
			}
			if word == "ELSIF" {
				validateControlExpression(tokens, index, "THEN", &diagnostics)
			}
			ifIndex := nearestBlock(blocks, "IF")
			if ifIndex < 0 {
				diagnostics = append(diagnostics, Diagnostic{
					Message: word + " without a matching IF",
					Span:    item.span,
				})
			} else if blocks[ifIndex].elseSeen {
				diagnostics = append(diagnostics, Diagnostic{
					Message: word + " cannot follow ELSE in the same IF block",
					Span:    item.span,
				})
			} else if word == "ELSE" {
				blocks[ifIndex].elseSeen = true
			} else {
				blocks[ifIndex].headerReady = false
			}
		case "END":
			if index+1 < len(tokens) && tokens[index+1].ident && !strings.ContainsAny(source[item.span.End:tokens[index+1].span.Start], "\r\n") {
				nextWord := strings.ToUpper(tokens[index+1].text)
				if isExplicitEndWord(nextWord) {
					closeSyntaxBlock(&blocks, "END"+nextWord, item, &diagnostics)
					index++
					continue
				}
			}
			closeSyntaxBlock(&blocks, word, item, &diagnostics)
		case "ENDIF", "ENDWHILE", "ENDFOR", "ENDCASE", "ENDSELECT", "ENDFUNCTION", "UNTIL":
			closeSyntaxBlock(&blocks, word, item, &diagnostics)
		}
		if options.StyleChecks && len(blocks) > blockDepthBefore {
			nestingDepth := 0
			for _, block := range blocks {
				if block.kind != "FUNCTION" {
					nestingDepth++
				}
			}
			if nestingDepth > options.MaxNestingDepth {
				diagnostics = append(diagnostics, Diagnostic{
					Message:  fmt.Sprintf("nesting depth exceeds configured maximum of %d", options.MaxNestingDepth),
					Span:     item.span,
					Code:     "cicode.style.nesting-depth",
					Severity: DiagnosticWarning,
				})
			}
		}
	}

	for _, delimiter := range delimiters {
		diagnostics = append(diagnostics, Diagnostic{
			Message: "unclosed delimiter " + delimiter.text,
			Span:    delimiter.span,
			Code:    "cicode.syntax.unclosed-delimiter",
		})
	}
	for _, block := range blocks {
		diagnostics = append(diagnostics, Diagnostic{
			Message: "unclosed " + block.kind + " block",
			Span:    block.span,
		})
	}
	diagnostics = append(diagnostics, validateSimpleExpressions(allTokens)...)
	document := parseTokens(source, codeTokens(allTokens), allTokens)
	if options.UnusedVariables {
		diagnostics = append(diagnostics, validateUnusedVariables(document)...)
	}
	if options.TypeChecking {
		diagnostics = append(diagnostics, validateAssignmentTypes(allTokens, document, options.ProjectFunctions)...)
	}
	diagnostics = append(diagnostics, validateDuplicateVariables(document)...)
	diagnostics = append(diagnostics, validateDuplicateFunctions(document, options.ProjectFunctions)...)
	diagnostics = append(diagnostics, validateFunctionCalls(document, tokens, options)...)
	if options.UndeclaredNames {
		diagnostics = append(diagnostics, validateUndeclaredNames(source, document, options)...)
	}
	if options.StrictTypes {
		diagnostics = append(diagnostics, validateUnknownDeclarationTypes(source, tokens)...)
	}
	if options.StyleChecks {
		diagnostics = append(diagnostics, validateStyle(source, options)...)
	}
	return diagnostics
}

type scopedIdentifier struct {
	scope string
	name  string
}

func validateFunctionCalls(document Document, tokens []token, options ValidationOptions) []Diagnostic {
	declarations := make(map[string][]FunctionDeclaration)
	localFunctions := make(map[string]struct{}, len(document.Functions))
	for _, function := range document.Functions {
		localFunctions[toUpperASCII(function.Name)] = struct{}{}
	}
	for _, function := range append(slices.Clone(document.Functions), options.ProjectFunctions...) {
		key := toUpperASCII(function.Name)
		declarations[key] = append(declarations[key], function)
	}
	if len(declarations) == 0 && len(options.ObsoleteFunctions) == 0 {
		return nil
	}

	referenceScopes := make(map[Span]string, len(document.References))
	for _, reference := range document.References {
		referenceScopes[reference.Span] = reference.Scope
	}
	variables := make(map[scopedIdentifier]struct{}, len(document.Symbols))
	for _, symbol := range document.Symbols {
		if symbol.Kind == Variable {
			variables[scopedIdentifier{
				scope: toUpperASCII(symbol.Scope),
				name:  toUpperASCII(symbol.Name),
			}] = struct{}{}
		}
	}

	diagnostics := make([]Diagnostic, 0)
	for index, item := range tokens {
		if !item.ident || index+1 >= len(tokens) || tokens[index+1].text != "(" {
			continue
		}
		if index > 0 && (tokens[index-1].text == "." || tokens[index-1].text == ":") {
			continue
		}
		name := toUpperASCII(item.text)
		functions := declarations[name]
		scope := toUpperASCII(referenceScopes[item.span])
		_, globalShadow := variables[scopedIdentifier{scope: "", name: name}]
		_, localShadow := variables[scopedIdentifier{scope: scope, name: name}]
		if globalShadow || (scope != "" && localShadow) {
			continue
		}
		argumentCount, complete := callArgumentCount(tokens, index+1)
		if !complete {
			continue
		}
		if options.TypeChecking {
			arguments, splitComplete := callArgumentTypes(tokens, index+1)
			if splitComplete {
				if len(functions) == 1 && functions[0].Complete &&
					len(functions[0].ParameterTypes) == functions[0].Parameters {
					appendCallTypeDiagnostics(&diagnostics, document, arguments, functions[0].ParameterTypes, functions[0].Name)
				} else if len(functions) == 0 {
					if parameterTypes := options.StandardFunctionParameterTypes[name]; len(parameterTypes) > 0 {
						appendCallTypeDiagnostics(&diagnostics, document, arguments, parameterTypes, item.text)
					}
				}
			}
		}
		if len(functions) == 0 {
			if obsoleteMessage, obsolete := options.ObsoleteFunctions[name]; obsolete {
				diagnostics = append(diagnostics, Diagnostic{
					Message:  fmt.Sprintf("call to obsolete built-in %s: %s", item.text, obsoleteMessage),
					Span:     item.span,
					Code:     "cicode.call.obsolete-built-in",
					Severity: DiagnosticWarning,
				})
			}
		}
		if len(functions) != 1 || !functions[0].HasParameterList || !functions[0].Complete ||
			functions[0].Span == item.span {
			continue
		}
		function := functions[0]
		_, localDeclaration := localFunctions[name]
		if function.Private && !localDeclaration {
			diagnostics = append(diagnostics, Diagnostic{
				Message:  fmt.Sprintf("call to %s is inaccessible because the function is PRIVATE", function.Name),
				Span:     item.span,
				Code:     "cicode.visibility.private-function",
				Severity: DiagnosticWarning,
			})
			continue
		}
		if argumentCount >= function.RequiredParameters && argumentCount <= function.Parameters {
			continue
		}
		expectation := fmt.Sprintf("%d", function.Parameters)
		if function.RequiredParameters != function.Parameters {
			expectation = fmt.Sprintf("%d to %d", function.RequiredParameters, function.Parameters)
		}
		diagnostics = append(diagnostics, Diagnostic{
			Message:  fmt.Sprintf("call to %s has %d arguments; function accepts %s", function.Name, argumentCount, expectation),
			Span:     item.span,
			Code:     "cicode.call.argument-count",
			Severity: DiagnosticWarning,
		})
	}
	return diagnostics
}

func validateUndeclaredNames(source string, document Document, options ValidationOptions) []Diagnostic {
	known := make(map[string]struct{}, len(options.KnownNames)+len(document.Symbols)+len(document.Functions)+len(options.ProjectFunctions))
	for name := range options.KnownNames {
		known[toUpperASCII(name)] = struct{}{}
	}
	for _, function := range document.Functions {
		known[toUpperASCII(function.Name)] = struct{}{}
	}
	for _, function := range options.ProjectFunctions {
		known[toUpperASCII(function.Name)] = struct{}{}
	}
	globals := make(map[string]struct{})
	locals := make(map[string]map[string]struct{})
	for _, symbol := range document.Symbols {
		if symbol.Kind != Variable {
			continue
		}
		name := toUpperASCII(symbol.Name)
		if symbol.Scope == "" {
			globals[name] = struct{}{}
		} else {
			scope := toUpperASCII(symbol.Scope)
			if locals[scope] == nil {
				locals[scope] = make(map[string]struct{})
			}
			locals[scope][name] = struct{}{}
		}
	}

	dotted := make([]DottedIdentifier, 0)
	for _, identifier := range DottedIdentifiers(source) {
		dotted = append(dotted, identifier)
	}

	diagnostics := make([]Diagnostic, 0)
	seen := make(map[Span]struct{})
	for _, reference := range document.References {
		if _, duplicate := seen[reference.Span]; duplicate {
			continue
		}
		seen[reference.Span] = struct{}{}
		insideDottedChain := false
		for _, identifier := range dotted {
			if reference.Span.Start >= identifier.Span.Start && reference.Span.End <= identifier.Span.End {
				insideDottedChain = true
				break
			}
		}
		if insideDottedChain {
			continue
		}
		name := toUpperASCII(reference.Name)
		if _, found := known[name]; found {
			continue
		}
		if _, found := globals[name]; found {
			continue
		}
		if reference.Scope != "" {
			if _, found := locals[toUpperASCII(reference.Scope)][name]; found {
				continue
			}
		}
		diagnostics = append(diagnostics, Diagnostic{
			Message:  "undeclared identifier " + reference.Name,
			Span:     reference.Span,
			Code:     "cicode.symbol.undeclared",
			Severity: DiagnosticWarning,
		})
	}
	return diagnostics
}

func validateAssignmentTypes(sourceTokens []token, document Document, projectFunctions []FunctionDeclaration) []Diagnostic {
	typeInfo := make(map[scopedIdentifier]string)
	for _, symbol := range document.Symbols {
		if symbol.Kind == Variable && symbol.Type != "" {
			typeInfo[scopedIdentifier{
				scope: toUpperASCII(symbol.Scope),
				name:  toUpperASCII(symbol.Name),
			}] = toUpperASCII(symbol.Type)
		}
	}
	functionTypes := make(map[string][]string)
	for _, function := range append(slices.Clone(document.Functions), projectFunctions...) {
		if function.Type != "" {
			key := toUpperASCII(function.Name)
			functionTypes[key] = append(functionTypes[key], toUpperASCII(function.Type))
		}
	}

	diagnostics := make([]Diagnostic, 0)
	for _, statement := range splitStatements(sourceTokens) {
		assignment := topLevelAssignment(statement.tokens)
		if assignment <= 0 {
			continue
		}
		leftName := ""
		leftSpan := Span{}
		leftScope := ""
		for index := assignment - 1; index >= 0; index-- {
			item := statement.tokens[index]
			if item.ident {
				leftName = item.text
				leftSpan = item.span
				break
			}
		}
		if leftName == "" {
			continue
		}
		key := scopedIdentifier{scope: "", name: toUpperASCII(leftName)}
		targetType, found := typeInfo[key]
		if !found {
			for _, symbol := range document.Symbols {
				if symbol.Kind == Variable && symbol.Type != "" &&
					strings.EqualFold(symbol.Name, leftName) &&
					symbol.Span.Start <= leftSpan.Start && symbol.Span.End >= leftSpan.End {
					targetType = toUpperASCII(symbol.Type)
					found = true
					leftScope = toUpperASCII(symbol.Scope)
					break
				}
			}
		}
		if !found {
			for _, reference := range document.References {
				if reference.Span == leftSpan {
					leftScope = toUpperASCII(reference.Scope)
					break
				}
			}
			targetType, found = typeInfo[scopedIdentifier{
				scope: leftScope,
				name:  toUpperASCII(leftName),
			}]
		}
		if !found {
			targetType, found = typeInfo[scopedIdentifier{
				scope: "",
				name:  toUpperASCII(leftName),
			}]
		}
		if !found {
			continue
		}
		rightType, known := inferExpressionType(statement.tokens[assignment+1:], document, functionTypes)
		if !known || !assignmentTypeMismatch(targetType, rightType) {
			continue
		}
		diagnostics = append(diagnostics, Diagnostic{
			Message:  "cannot assign " + rightType + " expression to " + targetType + " variable " + leftName,
			Span:     leftSpan,
			Code:     "cicode.type.assignment",
			Severity: DiagnosticWarning,
		})
	}
	return diagnostics
}

func inferExpressionType(tokens []token, document Document, functionTypes map[string][]string) (string, bool) {
	meaningful := significantTokens(tokens)
	if len(meaningful) == 0 {
		return "", false
	}
	hasString := false
	hasNumber := false
	hasBoolOperator := false
	for _, item := range meaningful {
		if item.kind == tokenString {
			hasString = true
		} else if item.kind == tokenNumber {
			hasNumber = true
		} else if item.ident {
			name := toUpperASCII(item.text)
			for _, symbol := range document.Symbols {
				if symbol.Kind == Variable && symbol.Type != "" && toUpperASCII(symbol.Name) == name {
					if toUpperASCII(symbol.Type) == "STRING" {
						hasString = true
					} else if isNumericType(toUpperASCII(symbol.Type)) {
						hasNumber = true
					}
				}
			}
			if types := functionTypes[name]; len(types) == 1 {
				if types[0] == "STRING" {
					hasString = true
				} else if isNumericType(types[0]) {
					hasNumber = true
				}
			}
		}
		operator := toUpperASCII(item.text)
		if operator == "AND" || operator == "OR" || operator == "NOT" ||
			operator == "==" || operator == "!=" || operator == "<>" ||
			operator == "<" || operator == ">" || operator == "<=" || operator == ">=" {
			hasBoolOperator = true
		}
	}
	if hasBoolOperator {
		return "BOOL", true
	}
	if hasString {
		return "STRING", true
	}
	if hasNumber {
		return "NUMBER", true
	}
	return "", false
}

func isNumericType(name string) bool {
	switch name {
	case "INT", "LONG", "REAL", "UINT", "ULONG", "WORD", "TIME", "TIMESTAMP", "OBJECT", "QUALITY":
		return true
	default:
		return false
	}
}

func assignmentTypeMismatch(target, right string) bool {
	switch target {
	case "STRING":
		return right == "NUMBER" || right == "BOOL"
	case "BOOL":
		return right == "STRING"
	case "INT", "LONG", "REAL", "UINT", "ULONG", "WORD", "TIME", "TIMESTAMP", "OBJECT", "QUALITY":
		return right == "STRING"
	default:
		return false
	}
}

func validateUnusedVariables(document Document) []Diagnostic {
	referenced := make(map[scopedIdentifier]struct{}, len(document.References))
	for _, reference := range document.References {
		referenced[scopedIdentifier{
			scope: toUpperASCII(reference.Scope),
			name:  toUpperASCII(reference.Name),
		}] = struct{}{}
	}
	var diagnostics []Diagnostic
	for _, symbol := range document.Symbols {
		if symbol.Kind != Variable || symbol.Scope == "" {
			continue
		}
		if _, used := referenced[scopedIdentifier{
			scope: toUpperASCII(symbol.Scope),
			name:  toUpperASCII(symbol.Name),
		}]; used {
			continue
		}
		diagnostics = append(diagnostics, Diagnostic{
			Message:  fmt.Sprintf("unused variable %s", symbol.Name),
			Span:     symbol.Span,
			Code:     "cicode.variable.unused",
			Severity: DiagnosticWarning,
		})
	}
	return diagnostics
}

func validateDuplicateVariables(document Document) []Diagnostic {
	seen := make(map[scopedIdentifier]struct{})
	var diagnostics []Diagnostic
	for _, symbol := range document.Symbols {
		if symbol.Kind != Variable {
			continue
		}
		key := scopedIdentifier{
			scope: toUpperASCII(symbol.Scope),
			name:  toUpperASCII(symbol.Name),
		}
		if _, duplicate := seen[key]; duplicate {
			diagnostics = append(diagnostics, Diagnostic{
				Message:  fmt.Sprintf("duplicate variable definition %s", symbol.Name),
				Span:     symbol.Span,
				Code:     "cicode.declaration.duplicate-variable",
				Severity: DiagnosticError,
			})
			continue
		}
		seen[key] = struct{}{}
	}
	return diagnostics
}

func validateDuplicateFunctions(document Document, projectFunctions []FunctionDeclaration) []Diagnostic {
	projectNames := make(map[string]struct{}, len(projectFunctions))
	for _, function := range projectFunctions {
		projectNames[toUpperASCII(function.Name)] = struct{}{}
	}
	seen := make(map[string]struct{}, len(document.Functions))
	var diagnostics []Diagnostic
	for _, function := range document.Functions {
		key := toUpperASCII(function.Name)
		if _, duplicate := seen[key]; duplicate {
			diagnostics = append(diagnostics, duplicateFunctionDiagnostic(function))
			continue
		}
		seen[key] = struct{}{}
		if _, duplicate := projectNames[key]; duplicate {
			diagnostics = append(diagnostics, duplicateFunctionDiagnostic(function))
		}
	}
	return diagnostics
}

func duplicateFunctionDiagnostic(function FunctionDeclaration) Diagnostic {
	return Diagnostic{
		Message:  fmt.Sprintf("duplicate function definition %s", function.Name),
		Span:     function.Span,
		Code:     "cicode.declaration.duplicate-function",
		Severity: DiagnosticError,
	}
}

func validateUnknownDeclarationTypes(source string, tokens []token) []Diagnostic {
	var diagnostics []Diagnostic
	for index, item := range tokens {
		if !item.ident || isTypeName(toUpperASCII(item.text)) || IsKeyword(item.text) ||
			!isLineStart(source, item.span.Start) || index+1 >= len(tokens) {
			continue
		}
		next := tokens[index+1]
		if !next.ident || IsKeyword(next.text) && !strings.EqualFold(next.text, "FUNCTION") {
			continue
		}
		diagnostics = append(diagnostics, Diagnostic{
			Message:  fmt.Sprintf("unrecognized declaration type %s", item.text),
			Span:     item.span,
			Code:     "cicode.declaration.unknown-type",
			Severity: DiagnosticWarning,
		})
	}
	return diagnostics
}

func isLineStart(source string, offset int) bool {
	if offset < 0 || offset > len(source) {
		return false
	}
	lineStart := strings.LastIndex(source[:offset], "\n") + 1
	return strings.TrimSpace(source[lineStart:offset]) == ""
}

func validateStyle(source string, options ValidationOptions) []Diagnostic {
	var diagnostics []Diagnostic
	lineStart := 0
	indentationStyle := byte(0)
	for lineStart <= len(source) {
		lineEnd := strings.IndexByte(source[lineStart:], '\n')
		hasNewline := lineEnd >= 0
		if hasNewline {
			lineEnd += lineStart
		} else {
			lineEnd = len(source)
		}
		textEnd := lineEnd
		if textEnd > lineStart && source[textEnd-1] == '\r' {
			textEnd--
		}
		lineText := source[lineStart:textEnd]
		if len(strings.TrimSpace(lineText)) > 0 {
			indentEnd := lineStart
			for indentEnd < textEnd && (source[indentEnd] == ' ' || source[indentEnd] == '\t') {
				indentEnd++
			}
			indent := source[lineStart:indentEnd]
			hasTabs := strings.ContainsRune(indent, '\t')
			hasSpaces := strings.ContainsRune(indent, ' ')
			mixed := hasTabs && hasSpaces
			style := byte(0)
			if hasTabs {
				style = '\t'
			} else if hasSpaces {
				style = ' '
			}
			if style != 0 && indentationStyle != 0 && style != indentationStyle {
				mixed = true
			}
			if style != 0 && indentationStyle == 0 {
				indentationStyle = style
			}
			if mixed {
				diagnostics = append(diagnostics, Diagnostic{
					Message:  "mixed indentation; use one indentation style consistently",
					Span:     Span{Start: lineStart, End: indentEnd},
					Code:     "cicode.style.mixed-indentation",
					Severity: DiagnosticWarning,
				})
			}
			if options.MaxLineLength > 0 && utf8.RuneCountInString(lineText) > options.MaxLineLength {
				byteOffset := lineStart
				for count := 0; count < options.MaxLineLength; count++ {
					_, size := utf8.DecodeRuneInString(source[byteOffset:lineEnd])
					byteOffset += size
				}
				diagnostics = append(diagnostics, Diagnostic{
					Message:  fmt.Sprintf("line exceeds configured maximum length of %d", options.MaxLineLength),
					Span:     Span{Start: byteOffset, End: textEnd},
					Code:     "cicode.style.line-length",
					Severity: DiagnosticWarning,
				})
			}
		}
		if !hasNewline {
			break
		}
		lineStart = lineEnd + 1
	}
	return diagnostics
}

func callArgumentTypes(tokens []token, openIndex int) ([][]token, bool) {
	arguments := make([][]token, 0)
	current := make([]token, 0)
	depth := 1
	for index := openIndex + 1; index < len(tokens); index++ {
		item := tokens[index]
		if item.kind != tokenString {
			switch item.text {
			case "(", "[", "{":
				depth++
			case ")", "]", "}":
				if item.text == ")" && depth == 1 {
					if len(current) > 0 {
						arguments = append(arguments, current)
					}
					return arguments, true
				}
				depth--
			case ",":
				if depth == 1 {
					if len(current) == 0 {
						return nil, false
					}
					arguments = append(arguments, current)
					current = make([]token, 0)
					continue
				}
			}
		}
		if index > openIndex {
			current = append(current, item)
		}
	}
	return nil, false
}

func appendCallTypeDiagnostics(diagnostics *[]Diagnostic, document Document, arguments [][]token, parameterTypes []string, functionName string) {
	functionTypes := make(map[string][]string)
	for _, function := range document.Functions {
		if function.Type != "" {
			functionTypes[toUpperASCII(function.Name)] = append(functionTypes[toUpperASCII(function.Name)], toUpperASCII(function.Type))
		}
	}
	for index, argument := range arguments {
		if index >= len(parameterTypes) {
			break
		}
		rightType, known := inferExpressionType(argument, document, functionTypes)
		if !known || !assignmentTypeMismatch(toUpperASCII(parameterTypes[index]), rightType) {
			continue
		}
		span := Span{}
		if len(argument) > 0 {
			span = argument[0].span
		}
		*diagnostics = append(*diagnostics, Diagnostic{
			Message:  "argument " + fmt.Sprintf("%d", index+1) + " to " + functionName + " has incompatible " + rightType + " type for " + toUpperASCII(parameterTypes[index]),
			Span:     span,
			Code:     "cicode.type.argument",
			Severity: DiagnosticWarning,
		})
	}
}

func callArgumentCount(tokens []token, openIndex int) (int, bool) {
	delimiters := make([]string, 0)
	commas := 0
	hasArgument := false
	for index := openIndex; index < len(tokens); index++ {
		item := tokens[index]
		if item.kind != tokenString {
			switch item.text {
			case "(", "[", "{":
				delimiters = append(delimiters, item.text)
			case ")", "]", "}":
				if len(delimiters) == 0 || matchingDelimiter(delimiters[len(delimiters)-1]) != item.text {
					return 0, false
				}
				delimiters = delimiters[:len(delimiters)-1]
				if len(delimiters) == 0 {
					if !hasArgument {
						if commas > 0 {
							return 0, false
						}
						return 0, true
					}
					return commas + 1, true
				}
			case ",":
				if len(delimiters) == 1 {
					if !hasArgument {
						return 0, false
					}
					commas++
					hasArgument = false
					continue
				}
			}
		}
		if index > openIndex {
			hasArgument = true
		}
	}
	return 0, false
}

func validateControlExpression(tokens []token, start int, terminator string, diagnostics *[]Diagnostic) {
	depth := 0
	end := -1
	for index := start + 1; index < len(tokens); index++ {
		item := tokens[index]
		switch item.text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			if depth > 0 {
				depth--
			}
		default:
			if depth == 0 && item.ident && strings.EqualFold(item.text, terminator) {
				end = index
			}
		}
		if end >= 0 {
			break
		}
	}
	if end < 0 {
		return
	}
	condition := tokens[start+1 : end]
	if valid, span := validExpression(condition); !valid {
		if span.Start == 0 && span.End == 0 {
			span = tokens[end].span
		}
		*diagnostics = append(*diagnostics, Diagnostic{
			Message: "invalid " + strings.ToLower(tokens[start].text) + " condition",
			Span:    span,
		})
	}
}

func matchingDelimiter(opening string) string {
	switch opening {
	case "(":
		return ")"
	case "[":
		return "]"
	case "{":
		return "}"
	default:
		return ""
	}
}

func isExplicitEndWord(word string) bool {
	switch word {
	case "IF", "WHILE", "FOR", "CASE", "SELECT", "FUNCTION":
		return true
	default:
		return false
	}
}

func nearestBlock(blocks []syntaxBlock, kind string) int {
	for index, block := range slices.Backward(blocks) {
		if block.kind == kind {
			return index
		}
	}
	return -1
}

func validateHeaderKeyword(blocks *[]syntaxBlock, keyword string, item syntaxToken, diagnostics *[]Diagnostic) {
	blocks_ := *blocks
	kinds := []string{}
	switch keyword {
	case "THEN":
		kinds = []string{"IF"}
	case "DO":
		kinds = []string{"WHILE", "FOR"}
	case "TO":
		kinds = []string{"FOR"}
	}
	for index := len(blocks_) - 1; index >= 0; index-- {
		for _, kind := range kinds {
			if blocks_[index].kind != kind || blocks_[index].headerReady || index != len(blocks_)-1 {
				continue
			}
			if keyword == "DO" && kind == "FOR" && !blocks_[index].hasTo {
				*diagnostics = append(*diagnostics, Diagnostic{Message: "FOR is missing TO before DO", Span: item.span})
				return
			}
			if keyword == "TO" {
				blocks_[index].hasTo = true
			} else {
				blocks_[index].headerReady = true
			}
			return
		}
	}
	if keyword == "THEN" || keyword == "DO" {
		*diagnostics = append(*diagnostics, Diagnostic{Message: "unexpected " + keyword, Span: item.span})
	}
}

func closeSyntaxBlock(blocks *[]syntaxBlock, closer string, item syntaxToken, diagnostics *[]Diagnostic) {
	blocks_ := *blocks
	if len(blocks_) == 0 {
		*diagnostics = append(*diagnostics, Diagnostic{
			Message: "unmatched " + closer,
			Span:    item.span,
		})
		return
	}

	expected := ""
	switch closer {
	case "ENDIF":
		expected = "IF"
	case "ENDWHILE":
		expected = "WHILE"
	case "ENDFOR":
		expected = "FOR"
	case "ENDCASE":
		expected = "CASE"
	case "ENDSELECT":
		expected = "SELECT"
	case "ENDFUNCTION":
		expected = "FUNCTION"
	case "UNTIL":
		expected = "REPEAT"
	}
	if expected == "" {
		if message := missingBlockHeader(blocks_[len(blocks_)-1]); message != "" {
			*diagnostics = append(*diagnostics, Diagnostic{Message: message, Span: item.span})
		}
		*blocks = blocks_[:len(blocks_)-1]
		return
	}
	if blocks_[len(blocks_)-1].kind != expected {
		*diagnostics = append(*diagnostics, Diagnostic{
			Message: closer + " does not match " + blocks_[len(blocks_)-1].kind + " block",
			Span:    item.span,
		})
		return
	}
	if message := missingBlockHeader(blocks_[len(blocks_)-1]); message != "" {
		*diagnostics = append(*diagnostics, Diagnostic{Message: message, Span: item.span})
	}
	*blocks = blocks_[:len(blocks_)-1]
}

func missingBlockHeader(block syntaxBlock) string {
	switch block.kind {
	case "IF":
		if !block.headerReady {
			return "IF is missing THEN"
		}
	case "WHILE":
		if !block.headerReady {
			return "WHILE is missing DO"
		}
	case "FOR":
		if !block.hasTo {
			return "FOR is missing TO"
		}
		if !block.headerReady {
			return "FOR is missing DO"
		}
	case "SELECT":
		if !block.hasCase {
			return "SELECT is missing CASE"
		}
	}
	return ""
}
