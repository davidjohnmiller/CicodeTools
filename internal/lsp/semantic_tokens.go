package lsp

import (
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/davidjohnmiller/CicodeTools/internal/cicode"

	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

var semanticTokenTypes = []string{"comment", "string", "keyword", "type", "function", "variable"}

type semanticToken struct {
	line      int
	character int
	length    int
	kind      int
}

func (s *Server) semanticTokensFull(_ *glsp.Context, params *protocol.SemanticTokensParams) (*protocol.SemanticTokens, error) {
	document := s.loadDocument(params.TextDocument.URI)
	if document == nil {
		return &protocol.SemanticTokens{Data: []protocol.UInteger{}}, nil
	}

	symbols := make(map[cicode.Span]cicode.Symbol, len(document.parsed.Symbols))
	for _, symbol := range document.parsed.Symbols {
		symbols[symbol.Span] = symbol
	}
	references := make(map[cicode.Span]cicode.Reference, len(document.parsed.References))
	for _, reference := range document.parsed.References {
		references[reference.Span] = reference
	}

	tokens := make([]semanticToken, 0)
	for _, item := range cicode.LexicalTokens(document.text) {
		switch item.Kind {
		case cicode.LexicalComment:
			tokens = appendTokenLines(tokens, document.text, item.Span, 0)
		case cicode.LexicalString:
			tokens = appendTokenLines(tokens, document.text, item.Span, 1)
		case cicode.LexicalIdentifier:
			if kind, ok := s.semanticIdentifierKind(document, item.Text, item.Span, symbols, references); ok {
				tokens = appendTokenLines(tokens, document.text, item.Span, kind)
			}
		}
	}
	sort.Slice(tokens, func(i, j int) bool {
		if tokens[i].line == tokens[j].line {
			return tokens[i].character < tokens[j].character
		}
		return tokens[i].line < tokens[j].line
	})

	data := make([]protocol.UInteger, 0, len(tokens)*5)
	lastLine, lastCharacter := 0, 0
	for _, item := range tokens {
		deltaLine := item.line - lastLine
		deltaCharacter := item.character
		if deltaLine == 0 {
			deltaCharacter -= lastCharacter
		}
		data = append(data,
			protocol.UInteger(deltaLine),
			protocol.UInteger(deltaCharacter),
			protocol.UInteger(item.length),
			protocol.UInteger(item.kind),
			0,
		)
		lastLine, lastCharacter = item.line, item.character
	}
	return &protocol.SemanticTokens{Data: data}, nil
}

func (s *Server) semanticIdentifierKind(
	document *sourceDocument,
	name string,
	span cicode.Span,
	symbols map[cicode.Span]cicode.Symbol,
	references map[cicode.Span]cicode.Reference,
) (int, bool) {
	if cicode.IsTypeName(name) {
		return 3, true
	}
	if cicode.IsKeyword(name) {
		return 2, true
	}
	if symbol, ok := symbols[span]; ok {
		if symbol.Kind == cicode.Function {
			return 4, true
		}
		return 5, true
	}
	if segments, _, _, ok := cicode.DottedIdentifierAt(document.text, span.Start); ok && len(segments) > 1 {
		base := strings.Join(segments, ".")
		if isTagExtension(segments[len(segments)-1]) {
			base = strings.Join(segments[:len(segments)-1], ".")
			if strings.EqualFold(name, segments[len(segments)-1]) {
				return 5, true
			}
		}
		equipment, variables := s.projectEquipmentMatches(base, document.uri)
		var alarms []projectAlarm
		if isAlarmPropertyExtension(segments[len(segments)-1]) {
			alarms = s.projectAlarmMatches(base, document.uri)
		}
		if len(equipment)+len(variables)+len(alarms) == 1 {
			return 5, true
		}
		if len(s.projectVariableMatches(name, document.uri)) == 1 ||
			len(s.projectLabelMatches(name, document.uri)) == 1 {
			return 5, true
		}
	}
	reference, ok := references[span]
	if !ok {
		return 0, false
	}
	if resolved := s.resolve(reference.Name, reference.Scope, document.uri); len(resolved) == 1 {
		if resolved[0].symbol.Kind == cicode.Function {
			return 4, true
		}
		return 5, true
	}
	if _, ok := cicodeFunctionNames[strings.ToUpper(name)]; ok {
		return 4, true
	}
	return 0, false
}

func appendTokenLines(tokens []semanticToken, source string, span cicode.Span, kind int) []semanticToken {
	start := span.Start
	for index := span.Start; index <= span.End; index++ {
		if index != span.End && source[index] != '\n' {
			continue
		}
		end := index
		if index < span.End && end > start && source[end-1] == '\r' {
			end--
		}
		if end > start {
			line, character := cicode.PositionAt(source, start)
			length := utf16Len(source[start:end])
			if length > 0 {
				tokens = append(tokens, semanticToken{line: line, character: character, length: length, kind: kind})
			}
		}
		start = index + 1
	}
	return tokens
}

func utf16Len(s string) int {
	units := 0
	for i := 0; i < len(s); {
		if s[i] < utf8.RuneSelf {
			units++
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r >= 0x10000 {
			units += 2
		} else {
			units++
		}
		i += size
	}
	return units
}
