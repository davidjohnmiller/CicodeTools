package cicode

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Span struct {
	Start int
	End   int
}

type SymbolKind uint8

const (
	Function SymbolKind = iota + 1
	Variable
)

type Symbol struct {
	Name  string
	Kind  SymbolKind
	Span  Span
	Scope string
	Type  string
}

type Reference struct {
	Name  string
	Span  Span
	Scope string
}

type DottedIdentifier struct {
	Segments     []string
	SegmentSpans []Span
	Span         Span
}

type FunctionDeclaration struct {
	Name               string
	Span               Span
	Type               string
	Parameters         int
	RequiredParameters int
	ParameterLabels    []string
	ParameterTypes     []string
	HasParameterList   bool
	Complete           bool
	Private            bool
}

type Document struct {
	Symbols    []Symbol
	References []Reference
	Functions  []FunctionDeclaration
}

// Types are Cicode type names recognized in declarations and completion.
var Types = []string{
	"BOOL", "INT", "LONG", "OBJECT", "QUALITY", "REAL", "STRING",
	"TIME", "TIMESTAMP", "UINT", "ULONG", "WORD",
}

var typeNames = indexedWords(Types)

var modifiers = indexedWords([]string{"PRIVATE", "PUBLIC", "GLOBAL", "MODULE"})

var nonReferences = indexedWords([]string{
	"AND", "BEGIN", "BITAND", "BITOR", "BITXOR", "BREAK", "CASE", "CONTINUE", "DO", "ELSE", "ELSIF",
	"END", "ENDCASE", "ENDFOR", "ENDFUNCTION", "ENDIF", "ENDSELECT",
	"ENDWHILE", "FOR", "FUNCTION", "GLOBAL", "GOTO", "IF", "IS", "MOD", "MODULE",
	"NOT", "OR", "PRIVATE", "PUBLIC", "REPEAT", "RETURN", "SELECT",
	"THEN", "TO", "UNTIL", "WHILE",
})

func toUpperASCII(s string) string {
	hasLower := false
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b >= 'a' && b <= 'z' {
			hasLower = true
			break
		}
	}
	if !hasLower {
		return s
	}
	return strings.ToUpper(s)
}

// Parse extracts navigation-relevant declarations and identifier references.
// It intentionally tolerates incomplete source and does not validate syntax.
func Parse(source string) Document {
	allTokens, _ := lex(source)
	return parseTokens(source, codeTokens(allTokens), allTokens)
}

func parseTokens(source string, tokens, allTokens []token) Document {
	document := Document{}
	signatureTokens := significantTokens(allTokens)
	declared := make(map[int]struct{})
	scopes := make([]string, len(tokens))
	currentScope := ""
	blockDepth := 0

	for index := range tokens {
		item := tokens[index]
		if !item.ident {
			scopes[index] = currentScope
			continue
		}

		word := toUpperASCII(item.text)
		if nameIndex, ok := functionNameIndex(tokens, index); ok {
			name := tokens[nameIndex]
			document.Symbols = append(document.Symbols, Symbol{
				Name: name.text, Kind: Function, Span: name.span,
			})
			declaration := parseFunctionDeclaration(signatureTokens, name.span)
			declaration.Private = hasFunctionModifier(tokens, index, "PRIVATE")
			document.Functions = append(document.Functions, declaration)
			declared[nameIndex] = struct{}{}
			currentScope = name.text
			blockDepth = 0
			continue
		}
		scopes[index] = currentScope

		if isTypeName(word) {
			declareTypedVariables(source, tokens, index, currentScope, &document, declared)
		}

		currentScope, blockDepth = updateFunctionScope(scopeWordAt(source, tokens, index, -1), currentScope, blockDepth)
	}

	for index, item := range tokens {
		if !item.ident {
			continue
		}
		if _, isDeclaration := declared[index]; isDeclaration {
			continue
		}
		word := toUpperASCII(item.text)
		if _, isKeyword := nonReferences[word]; isKeyword {
			continue
		}
		if _, isType := typeNames[word]; isType {
			continue
		}
		document.References = append(document.References, Reference{
			Name: item.text, Span: item.span, Scope: scopes[index],
		})
	}

	return document
}

func hasFunctionModifier(tokens []token, functionIndex int, modifier string) bool {
	for index := functionIndex - 1; index >= 0; index-- {
		item := tokens[index]
		if !item.ident {
			if item.text == ";" {
				return false
			}
			continue
		}
		word := toUpperASCII(item.text)
		if word == modifier {
			return true
		}
		if word == "FUNCTION" || word == "END" || word == "ENDFUNCTION" ||
			word == "PRIVATE" || word == "PUBLIC" || word == "GLOBAL" || word == "MODULE" {
			return false
		}
		if isTypeName(word) {
			continue
		}
	}
	return false
}

func parseFunctionDeclaration(tokens []token, nameSpan Span) FunctionDeclaration {
	nameIndex := sort.Search(len(tokens), func(index int) bool {
		return tokens[index].span.Start >= nameSpan.Start
	})
	if nameIndex >= len(tokens) || tokens[nameIndex].span != nameSpan {
		return FunctionDeclaration{}
	}
	function := FunctionDeclaration{Name: tokens[nameIndex].text, Span: nameSpan}
	for index := nameIndex - 1; index >= 0; index-- {
		if isTypeName(toUpperASCII(tokens[index].text)) {
			function.Type = toUpperASCII(tokens[index].text)
			break
		}
		if tokens[index].text == ";" {
			break
		}
	}
	openIndex := nameIndex + 1
	if openIndex >= len(tokens) || tokens[openIndex].text != "(" {
		return function
	}
	function.HasParameterList = true
	depth := 0
	parameterStart := openIndex + 1
	required := 0
	for index := openIndex; index < len(tokens); index++ {
		switch tokens[index].text {
		case "(":
			depth++
		case ")":
			depth--
			if depth == 0 {
				if index > parameterStart || function.Parameters > 0 {
					if !appendFunctionParameter(tokens[parameterStart:index], &function, &required) {
						return function
					}
				}
				function.RequiredParameters = required
				function.Complete = true
				return function
			}
		case ",":
			if depth == 1 {
				if !appendFunctionParameter(tokens[parameterStart:index], &function, &required) {
					return function
				}
				parameterStart = index + 1
			}
		}
	}
	return function
}

func appendFunctionParameter(tokens []token, function *FunctionDeclaration, required *int) bool {
	if len(tokens) == 0 {
		return false
	}
	depth := 0
	optional := false
	hasName := false
	for _, item := range tokens {
		switch item.text {
		case "(", "[":
			depth++
		case ")", "]":
			if depth > 0 {
				depth--
			}
		case "=", ":=":
			if depth == 0 {
				optional = true
			}
		}
		if depth == 0 && !optional && item.ident && !isReservedName(strings.ToUpper(item.text)) {
			hasName = true
		}
	}
	if !hasName {
		return false
	}
	if optional {
		last := tokens[len(tokens)-1]
		if last.text == "=" || last.text == ":=" {
			return false
		}
	}
	if !optional {
		*required = *required + 1
	}
	function.Parameters++
	if label, ok := functionParameterLabel(tokens); ok && len(function.ParameterLabels) == function.Parameters-1 {
		function.ParameterLabels = append(function.ParameterLabels, label)
	} else {
		function.ParameterLabels = nil
	}
	if len(function.ParameterTypes) == function.Parameters-1 {
		if parameterType, ok := functionParameterType(tokens); ok {
			function.ParameterTypes = append(function.ParameterTypes, parameterType)
		} else {
			function.ParameterTypes = nil
		}
	}
	return true
}

func functionParameterType(tokens []token) (string, bool) {
	end := len(tokens)
	depth := 0
	for index, item := range tokens {
		switch item.text {
		case "(", "[":
			depth++
		case ")", "]":
			if depth > 0 {
				depth--
			}
		case "=", ":=":
			if depth == 0 {
				end = index
			}
		}
		if end != len(tokens) {
			break
		}
	}
	declaration := tokens[:end]
	if len(declaration) < 1 || !declaration[0].ident || !isTypeName(toUpperASCII(declaration[0].text)) {
		return "", false
	}
	return toUpperASCII(declaration[0].text), true
}

func functionParameterLabel(tokens []token) (string, bool) {
	end := len(tokens)
	depth := 0
	for index, item := range tokens {
		switch item.text {
		case "(", "[":
			depth++
		case ")", "]":
			if depth > 0 {
				depth--
			}
		case "=", ":=":
			if depth == 0 {
				end = index
			}
		}
		if end != len(tokens) {
			break
		}
	}
	declaration := tokens[:end]
	if len(declaration) < 2 || !declaration[0].ident || !isTypeName(strings.ToUpper(declaration[0].text)) {
		return "", false
	}
	last := declaration[len(declaration)-1]
	if !last.ident || isReservedName(strings.ToUpper(last.text)) {
		return "", false
	}
	for _, item := range declaration[1 : len(declaration)-1] {
		if item.text != "*" && !isNumber(item.text) {
			return "", false
		}
	}
	parts := make([]string, len(declaration))
	for index, item := range declaration {
		parts[index] = item.text
	}
	return strings.Join(parts, " "), true
}

func indexedWords(names []string) map[string]struct{} {
	words := make(map[string]struct{}, len(names))
	for _, name := range names {
		words[name] = struct{}{}
	}
	return words
}

func isTypeName(word string) bool {
	_, ok := typeNames[word]
	return ok
}

func isReservedName(word string) bool {
	if isTypeName(word) {
		return true
	}
	if _, ok := modifiers[word]; ok {
		return true
	}
	_, ok := nonReferences[word]
	return ok
}

func IsKeyword(name string) bool {
	_, ok := nonReferences[strings.ToUpper(name)]
	return ok && !IsTypeName(name)
}

func IsTypeName(name string) bool {
	_, ok := typeNames[strings.ToUpper(name)]
	return ok
}

// IsValidIdentifier reports whether name is one non-reserved Cicode identifier.
func IsValidIdentifier(name string) bool {
	tokens := scan(name)
	return len(tokens) == 1 && tokens[0].ident && tokens[0].span == (Span{Start: 0, End: len(name)}) &&
		!isReservedName(strings.ToUpper(name))
}

func functionNameIndex(tokens []token, index int) (int, bool) {
	if index >= len(tokens) || !tokens[index].ident || !strings.EqualFold(tokens[index].text, "FUNCTION") {
		return -1, false
	}
	nameIndex := index + 1
	if nameIndex < len(tokens) && tokens[nameIndex].ident {
		return nameIndex, true
	}
	return -1, false
}

func declareTypedVariables(source string, tokens []token, typeIndex int, currentScope string, document *Document, declared map[int]struct{}) {
	variableType := toUpperASCII(tokens[typeIndex].text)
	nameIndex := typeIndex + 1
	if nameIndex < len(tokens) && tokens[nameIndex].text == "*" {
		nameIndex++
		if nameIndex < len(tokens) && isNumber(tokens[nameIndex].text) {
			nameIndex++
		}
	}
	if nameIndex < len(tokens) && tokens[nameIndex].ident && strings.EqualFold(tokens[nameIndex].text, "FUNCTION") {
		return
	}
	for nameIndex < len(tokens) {
		item := tokens[nameIndex]
		if !item.ident || isReservedName(strings.ToUpper(item.text)) {
			return
		}
		document.Symbols = append(document.Symbols, Symbol{
			Name: item.text, Kind: Variable, Span: item.span, Scope: currentScope, Type: variableType,
		})
		declared[nameIndex] = struct{}{}
		nameIndex = skipInitializer(tokens, skipArrayBounds(tokens, nameIndex+1), source)
		if nameIndex < len(tokens) && tokens[nameIndex].text == "," {
			nameIndex++
			continue
		}
		return
	}
}

func skipArrayBounds(tokens []token, index int) int {
	for index < len(tokens) && tokens[index].text == "[" {
		depth := 0
		for index < len(tokens) {
			switch tokens[index].text {
			case "[":
				depth++
			case "]":
				depth--
			}
			index++
			if depth == 0 {
				break
			}
		}
	}
	return index
}

func skipInitializer(tokens []token, index int, source string) int {
	if index >= len(tokens) || tokens[index].text != "=" && tokens[index].text != ":=" {
		return index
	}
	index++
	depth := 0
	for index < len(tokens) {
		word := strings.ToUpper(tokens[index].text)
		_, isModifier := modifiers[word]
		if (isTypeName(word) || isModifier || word == "FUNCTION") &&
			strings.ContainsAny(source[tokens[index-1].span.End:tokens[index].span.Start], "\r\n") {
			return index
		}
		switch tokens[index].text {
		case "(", "[":
			depth++
		case ")", "]":
			if depth == 0 {
				return index
			}
			depth--
		case ",", ";":
			if depth == 0 {
				return index
			}
		}
		index++
	}
	return index
}

func updateFunctionScope(word, currentScope string, blockDepth int) (string, int) {
	if currentScope == "" {
		return "", blockDepth
	}
	switch word {
	case "IF", "WHILE", "FOR", "SELECT", "REPEAT", "BEGIN":
		return currentScope, blockDepth + 1
	case "ENDFUNCTION":
		return "", 0
	case "END":
		if blockDepth > 0 {
			return currentScope, blockDepth - 1
		}
		return "", 0
	case "ENDIF", "ENDWHILE", "ENDFOR", "ENDCASE", "ENDSELECT", "UNTIL":
		if blockDepth > 0 {
			return currentScope, blockDepth - 1
		}
	}
	return currentScope, blockDepth
}

func scopeWordAt(source string, tokens []token, index, limit int) string {
	word := toUpperASCII(tokens[index].text)
	if word == "END" && index+1 < len(tokens) && tokens[index+1].ident &&
		sameLineTokens(source, tokens[index], tokens[index+1]) &&
		toUpperASCII(tokens[index+1].text) == "SELECT" &&
		(limit < 0 || tokens[index+1].span.Start < limit) {
		return "ENDSELECT"
	}
	if word == "SELECT" && index > 0 && tokens[index-1].ident &&
		sameLineTokens(source, tokens[index-1], tokens[index]) &&
		toUpperASCII(tokens[index-1].text) == "END" &&
		(limit < 0 || tokens[index-1].span.Start < limit) {
		return ""
	}
	return word
}

func sameLineTokens(source string, left, right token) bool {
	gap := source[left.span.End:right.span.Start]
	return !strings.ContainsAny(gap, "\r\n")
}

func isNumber(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

func runeUTF16Units(r rune) int {
	if r >= 0x10000 {
		return 2
	}
	return 1
}

// PositionAt converts a UTF-8 byte offset to an LSP zero-based UTF-16 position.
func PositionAt(source string, offset int) (line, character int) {
	if offset < 0 {
		offset = 0
	}
	if offset > len(source) {
		offset = len(source)
	}
	for index := 0; index < offset; {
		b := source[index]
		if b < utf8.RuneSelf {
			if b == '\n' {
				line++
				character = 0
			} else if b == '\r' && index+1 < len(source) && source[index+1] == '\n' {
				index++
				continue
			} else {
				character++
			}
			index++
			continue
		}
		r, size := utf8.DecodeRuneInString(source[index:])
		if index+size > offset {
			break
		}
		character += runeUTF16Units(r)
		index += size
	}
	return line, character
}

// OffsetAt converts an LSP zero-based UTF-16 position to a UTF-8 byte offset.
func OffsetAt(source string, line, character int) int {
	if line < 0 {
		line = 0
	}
	if character < 0 {
		character = 0
	}
	currentLine := 0
	lineUnits := 0
	for index := 0; index < len(source); {
		b := source[index]
		if currentLine == line {
			if b < utf8.RuneSelf {
				if b == '\n' || lineUnits >= character {
					return index
				}
				lineUnits++
				index++
				continue
			}
			r, size := utf8.DecodeRuneInString(source[index:])
			if lineUnits >= character {
				return index
			}
			units := runeUTF16Units(r)
			if lineUnits+units > character {
				return index
			}
			lineUnits += units
			index += size
			continue
		}
		if b < utf8.RuneSelf {
			if b == '\n' {
				currentLine++
				lineUnits = 0
			}
			index++
			continue
		}
		_, size := utf8.DecodeRuneInString(source[index:])
		index += size
	}
	return len(source)
}

// CompletionPrefixAt returns the identifier prefix and full replacement span at offset.
func CompletionPrefixAt(source string, offset int) (string, Span, bool) {
	if offset < 0 {
		offset = 0
	}
	if offset > len(source) {
		offset = len(source)
	}
	if !isCodePosition(source, offset) {
		return "", Span{Start: offset, End: offset}, false
	}
	for _, item := range scan(source) {
		if item.ident && item.span.Start <= offset && offset <= item.span.End {
			return source[item.span.Start:offset], item.span, true
		}
	}
	return "", Span{Start: offset, End: offset}, true
}

// DottedIdentifierAt returns the dotted identifier chain containing offset.
func DottedIdentifierAt(source string, offset int) ([]string, int, Span, bool) {
	if offset < 0 || offset > len(source) || !isCodePosition(source, offset) {
		return nil, 0, Span{}, false
	}
	tokens := scan(source)
	for index, item := range tokens {
		if !item.ident || offset < item.span.Start || offset > item.span.End {
			continue
		}
		start, end := index, index
		for start >= 2 && tokens[start-1].text == "." && tokens[start-2].ident {
			start -= 2
		}
		for end+2 < len(tokens) && tokens[end+1].text == "." && tokens[end+2].ident {
			end += 2
		}
		segments := make([]string, 0, (end-start)/2+1)
		segmentIndex := (index - start) / 2
		for tokenIndex := start; tokenIndex <= end; tokenIndex += 2 {
			segments = append(segments, tokens[tokenIndex].text)
		}
		return segments, segmentIndex, Span{Start: tokens[start].span.Start, End: tokens[end].span.End}, true
	}
	return nil, 0, Span{}, false
}

// DottedIdentifiers returns dotted identifier chains found in source.
func DottedIdentifiers(source string) []DottedIdentifier {
	tokens := scan(source)
	var identifiers []DottedIdentifier
	for index, item := range tokens {
		if !item.ident || index > 0 && tokens[index-1].text == "." {
			continue
		}
		end := index
		for end+2 < len(tokens) && tokens[end+1].text == "." && tokens[end+2].ident {
			end += 2
		}
		if end == index {
			continue
		}
		segments := make([]string, 0, (end-index)/2+1)
		segmentSpans := make([]Span, 0, (end-index)/2+1)
		for tokenIndex := index; tokenIndex <= end; tokenIndex += 2 {
			segments = append(segments, tokens[tokenIndex].text)
			segmentSpans = append(segmentSpans, tokens[tokenIndex].span)
		}
		identifiers = append(identifiers, DottedIdentifier{
			Segments:     segments,
			SegmentSpans: segmentSpans,
			Span:         Span{Start: item.span.Start, End: tokens[end].span.End},
		})
	}
	return identifiers
}

// DottedPrefixAt returns the dotted expression before the current completion prefix.
func DottedPrefixAt(source string, offset int) (string, bool) {
	if offset < 0 || offset > len(source) || !isCodePosition(source, offset) {
		return "", false
	}
	prefix, _, valid := CompletionPrefixAt(source, offset)
	if !valid {
		return "", false
	}
	_, span, _ := CompletionPrefixAt(source, offset)
	if span.Start > 0 && prefix != "" {
		offset = span.Start
	}
	tokens := scan(source[:offset])
	if len(tokens) < 2 || tokens[len(tokens)-1].text != "." ||
		!tokens[len(tokens)-2].ident {
		return "", false
	}
	start := len(tokens) - 2
	for start >= 2 && tokens[start-1].text == "." && tokens[start-2].ident {
		start -= 2
	}
	parts := make([]string, 0, (len(tokens)-1-start)/2+1)
	for index := start; index < len(tokens)-1; index += 2 {
		if !tokens[index].ident {
			return "", false
		}
		parts = append(parts, tokens[index].text)
	}
	return strings.Join(parts, "."), len(parts) > 0
}

func isCodePosition(source string, offset int) bool {
	tokens, _ := lex(source)
	for _, item := range tokens {
		if item.kind != tokenString && item.kind != tokenComment {
			continue
		}
		if item.span.Start <= offset && offset < item.span.End {
			return false
		}
		if item.lineComment && offset == item.span.End {
			return false
		}
	}
	return true
}

// ScopeAt returns the function enclosing offset, or an empty string at file scope.
func ScopeAt(source string, offset int) string {
	tokens := scan(source)
	currentScope := ""
	blockDepth := 0
	for index := 0; index < len(tokens) && tokens[index].span.Start < offset; index++ {
		item := tokens[index]
		if !item.ident {
			continue
		}
		if nameIndex, ok := functionNameIndex(tokens, index); ok {
			currentScope = tokens[nameIndex].text
			blockDepth = 0
			index = nameIndex
			continue
		}
		currentScope, blockDepth = updateFunctionScope(scopeWordAt(source, tokens, index, offset), currentScope, blockDepth)
	}
	return currentScope
}

// CallContextAt returns the innermost function call and its zero-based argument index.
func CallContextAt(source string, offset int) (string, int) {
	if offset < 0 {
		offset = 0
	}
	if offset > len(source) {
		offset = len(source)
	}
	type callFrame struct {
		name     string
		argument int
	}
	frames := make([]callFrame, 0)
	tokens := scan(source)
	for index, item := range tokens {
		if item.span.Start >= offset {
			break
		}
		switch item.text {
		case "(":
			name := ""
			if index > 0 && tokens[index-1].ident && tokens[index-1].span.End <= item.span.Start {
				name = tokens[index-1].text
			}
			frames = append(frames, callFrame{name: name})
		case ")":
			if len(frames) > 0 {
				frames = frames[:len(frames)-1]
			}
		case ",":
			if len(frames) > 0 {
				frames[len(frames)-1].argument++
			}
		}
	}
	if len(frames) == 0 {
		return "", 0
	}
	frame := frames[len(frames)-1]
	return frame.name, frame.argument
}

func scan(source string) []token {
	tokens, _ := lex(source)
	return codeTokens(tokens)
}
