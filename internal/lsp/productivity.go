package lsp

import (
	"fmt"
	"sort"
	"strings"

	"cicodetools/internal/cicode"

	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

type foldBlock struct {
	kind string
	span cicode.Span
}

func (s *Server) codeLens(_ *glsp.Context, params *protocol.CodeLensParams) ([]protocol.CodeLens, error) {
	document := s.loadDocument(params.TextDocument.URI)
	if document == nil {
		return []protocol.CodeLens{}, nil
	}

	documents := s.projectDocuments(document.uri)
	functionCounts := make(map[string]int)
	for _, candidate := range documents {
		for _, function := range candidate.parsed.Functions {
			functionCounts[strings.ToUpper(function.Name)]++
		}
	}

	lenses := make([]protocol.CodeLens, 0, len(document.parsed.Functions))
	for _, function := range document.parsed.Functions {
		key := strings.ToUpper(function.Name)
		if functionCounts[key] != 1 {
			continue
		}
		var locations []protocol.Location
		for _, candidate := range documents {
			for _, reference := range candidate.parsed.References {
				if !strings.EqualFold(reference.Name, function.Name) ||
					!isFunctionCall(candidate.text, reference.Span) ||
					isShadowedFunctionCall(candidate, reference.Name, reference.Scope) {
					continue
				}
				locations = append(locations, location(candidate.uri, reference.Span, candidate.text))
			}
		}
		line, character := cicode.PositionAt(document.text, function.Span.Start)
		count := len(locations)
		title := fmt.Sprintf("%d reference", count)
		if count != 1 {
			title += "s"
		}
		position := protocol.Position{
			Line:      protocol.UInteger(line),
			Character: protocol.UInteger(character),
		}
		command := protocol.Command{
			Title:     title,
			Command:   "editor.action.showReferences",
			Arguments: []any{protocol.DocumentUri(document.uri), position, locations},
		}
		lenses = append(lenses, protocol.CodeLens{
			Range:   spanRange(document.text, function.Span),
			Command: &command,
		})
	}
	return lenses, nil
}

func isFunctionCall(source string, span cicode.Span) bool {
	if span.End < 0 || span.End > len(source) {
		return false
	}
	for index := span.End; index < len(source); index++ {
		switch source[index] {
		case ' ', '\t', '\r', '\n':
			continue
		case '(':
			return true
		default:
			return false
		}
	}
	return false
}

func isShadowedFunctionCall(document *sourceDocument, name, scope string) bool {
	for _, symbol := range document.parsed.Symbols {
		if symbol.Kind != cicode.Variable || !strings.EqualFold(symbol.Name, name) {
			continue
		}
		if symbol.Scope == "" || scope != "" && strings.EqualFold(symbol.Scope, scope) {
			return true
		}
	}
	return false
}

func (s *Server) foldingRanges(_ *glsp.Context, params *protocol.FoldingRangeParams) ([]protocol.FoldingRange, error) {
	document := s.loadDocument(params.TextDocument.URI)
	if document == nil {
		return []protocol.FoldingRange{}, nil
	}
	return documentFoldingRanges(document.text), nil
}

func documentFoldingRanges(source string) []protocol.FoldingRange {
	tokens := cicode.LexicalTokens(source)
	ranges := make([]protocol.FoldingRange, 0)
	blocks := make([]foldBlock, 0)
	for index := 0; index < len(tokens); index++ {
		item := tokens[index]
		if item.Kind != cicode.LexicalIdentifier {
			continue
		}
		word := strings.ToUpper(item.Text)
		switch word {
		case "FUNCTION", "IF", "WHILE", "FOR", "REPEAT", "BEGIN", "SELECT":
			blocks = append(blocks, foldBlock{kind: word, span: item.Span})
		case "CASE":
			if !hasFoldBlock(blocks, "SELECT") {
				blocks = append(blocks, foldBlock{kind: word, span: item.Span})
			}
		case "END", "ENDIF", "ENDWHILE", "ENDFOR", "ENDCASE", "ENDSELECT", "ENDFUNCTION", "UNTIL":
			closer := word
			nextIndex := index + 1
			for nextIndex < len(tokens) && tokens[nextIndex].Kind == cicode.LexicalComment &&
				sameSourceLine(source, item.Span.End, tokens[nextIndex].Span.Start) {
				nextIndex++
			}
			if word == "END" && nextIndex < len(tokens) && tokens[nextIndex].Kind == cicode.LexicalIdentifier &&
				sameSourceLine(source, item.Span.End, tokens[nextIndex].Span.Start) &&
				isExplicitFoldEnd(strings.ToUpper(tokens[nextIndex].Text)) {
				closer += strings.ToUpper(tokens[nextIndex].Text)
				index = nextIndex
			}
			expected := foldCloserKind(closer)
			if len(blocks) == 0 || expected != "" && blocks[len(blocks)-1].kind != expected {
				continue
			}
			opening := blocks[len(blocks)-1]
			blocks = blocks[:len(blocks)-1]
			startLine, _ := cicode.PositionAt(source, opening.span.Start)
			endLine, _ := cicode.PositionAt(source, item.Span.Start)
			if endLine > startLine {
				ranges = append(ranges, protocol.FoldingRange{
					StartLine: protocol.UInteger(startLine),
					EndLine:   protocol.UInteger(endLine),
				})
			}
		}
	}
	ranges = append(ranges, commentFoldingRanges(source, tokens)...)
	sort.Slice(ranges, func(i, j int) bool {
		if ranges[i].StartLine == ranges[j].StartLine {
			return ranges[i].EndLine > ranges[j].EndLine
		}
		return ranges[i].StartLine < ranges[j].StartLine
	})
	return ranges
}

func commentFoldingRanges(source string, tokens []cicode.LexicalToken) []protocol.FoldingRange {
	var ranges []protocol.FoldingRange
	var groupStart, groupEnd int
	flush := func() {
		if groupEnd <= groupStart {
			return
		}
		startLine, _ := cicode.PositionAt(source, groupStart)
		endLine, _ := cicode.PositionAt(source, groupEnd)
		if endLine > startLine {
			ranges = append(ranges, protocol.FoldingRange{
				StartLine: protocol.UInteger(startLine),
				EndLine:   protocol.UInteger(endLine),
				Kind:      stringPointer(string(protocol.FoldingRangeKindComment)),
			})
		}
	}
	for _, item := range tokens {
		if item.Kind != cicode.LexicalComment {
			continue
		}
		if groupEnd > 0 && isAdjacentCommentBlock(source[groupEnd:item.Span.Start]) {
			groupEnd = item.Span.End
			continue
		}
		flush()
		groupStart, groupEnd = item.Span.Start, item.Span.End
	}
	flush()
	return ranges
}

func isAdjacentCommentBlock(gap string) bool {
	if strings.TrimSpace(gap) != "" {
		return false
	}
	lineBreaks := strings.Count(gap, "\n") + strings.Count(strings.ReplaceAll(gap, "\n", ""), "\r")
	return lineBreaks <= 1
}

func hasFoldBlock(blocks []foldBlock, kind string) bool {
	for _, block := range blocks {
		if block.kind == kind {
			return true
		}
	}
	return false
}

func foldCloserKind(closer string) string {
	switch closer {
	case "END":
		return ""
	case "ENDIF":
		return "IF"
	case "ENDWHILE":
		return "WHILE"
	case "ENDFOR":
		return "FOR"
	case "ENDCASE":
		return "CASE"
	case "ENDSELECT":
		return "SELECT"
	case "ENDFUNCTION":
		return "FUNCTION"
	case "UNTIL":
		return "REPEAT"
	default:
		if after, ok := strings.CutPrefix(closer, "END"); ok {
			return after
		}
		return ""
	}
}

func isExplicitFoldEnd(word string) bool {
	switch word {
	case "IF", "WHILE", "FOR", "CASE", "SELECT", "FUNCTION":
		return true
	default:
		return false
	}
}

func sameSourceLine(source string, start, end int) bool {
	if start < 0 || end < start || end > len(source) {
		return false
	}
	return !strings.ContainsAny(source[start:end], "\r\n")
}

func (s *Server) executeCommand(_ *glsp.Context, params *protocol.ExecuteCommandParams) (any, error) {
	switch params.Command {
	case "cicode.getFunctionDoc":
		return s.functionDocumentation(params.Arguments)
	case "cicode.getFunctionHelp":
		if len(params.Arguments) != 1 {
			return nil, fmt.Errorf("cicode.getFunctionHelp expects a function name")
		}
		name, ok := params.Arguments[0].(string)
		if !ok {
			return nil, fmt.Errorf("cicode.getFunctionHelp expects a string function name")
		}
		page := standardFunctionPage(name)
		if page == "" {
			return nil, nil
		}
		return "https://docs.aveva.com/bundle/plant-scada/page/" + page + ".html", nil
	default:
		return nil, fmt.Errorf("unsupported Cicode command %q", params.Command)
	}
}

func standardFunctionPage(name string) string {
	key := strings.ToUpper(name)
	if function, ok := cicodeFunctionDetailsByName[key]; ok && function.Page != "" {
		return function.Page
	}
	for _, category := range cicodeFunctionCatalog {
		for _, function := range category.Functions {
			if strings.EqualFold(function.Name, name) {
				return function.Page
			}
		}
	}
	return ""
}

type functionDocumentation struct {
	Name       string   `json:"name"`
	Parameters []string `json:"parameters"`
	Line       int      `json:"line"`
	Indent     string   `json:"indent"`
}

func (s *Server) functionDocumentation(arguments []any) (*functionDocumentation, error) {
	if len(arguments) != 1 {
		return nil, fmt.Errorf("cicode.getFunctionDoc expects a document position")
	}
	position, ok := arguments[0].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("cicode.getFunctionDoc expects an object position")
	}
	uri, ok := position["uri"].(string)
	if !ok {
		return nil, fmt.Errorf("cicode.getFunctionDoc position is missing a URI")
	}
	line, lineOK := numericArgument(position["line"])
	character, characterOK := numericArgument(position["character"])
	if !lineOK || !characterOK || line < 0 || character < 0 {
		return nil, fmt.Errorf("cicode.getFunctionDoc position has invalid line or character")
	}
	document := s.loadDocument(uri)
	if document == nil {
		return nil, fmt.Errorf("Cicode document is unavailable: %s", uri)
	}
	offset := cicode.OffsetAt(document.text, line, character)
	var function *cicode.FunctionDeclaration
	for index := range document.parsed.Functions {
		candidate := &document.parsed.Functions[index]
		if candidate.Span.Start <= offset && offset <= candidate.Span.End {
			function = candidate
			break
		}
	}
	if function == nil {
		return nil, nil
	}
	if !function.Complete || len(function.ParameterLabels) != function.Parameters {
		return nil, nil
	}
	lineNumber, _ := cicode.PositionAt(document.text, function.Span.Start)
	lineStart := function.Span.Start
	for lineStart > 0 && document.text[lineStart-1] != '\n' && document.text[lineStart-1] != '\r' {
		lineStart--
	}
	indentEnd := lineStart
	for indentEnd < function.Span.Start && (document.text[indentEnd] == ' ' || document.text[indentEnd] == '\t') {
		indentEnd++
	}
	indent := document.text[lineStart:indentEnd]
	names := make([]string, 0, len(function.ParameterLabels))
	for _, label := range function.ParameterLabels {
		fields := strings.Fields(label)
		if len(fields) == 0 {
			continue
		}
		name := fields[len(fields)-1]
		if cicode.IsValidIdentifier(name) {
			names = append(names, name)
		}
	}
	return &functionDocumentation{
		Name:       function.Name,
		Parameters: names,
		Line:       lineNumber,
		Indent:     indent,
	}, nil
}

func numericArgument(value any) (int, bool) {
	switch number := value.(type) {
	case float64:
		return int(number), number == float64(int(number))
	case int:
		return number, true
	default:
		return 0, false
	}
}

//go:fix inline
func stringPointer(value string) *string {
	return new(value)
}
