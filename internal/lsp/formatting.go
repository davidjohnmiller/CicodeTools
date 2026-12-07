package lsp

import (
	"fmt"
	"unicode/utf8"

	"github.com/davidjohnmiller/CicodeTools/internal/cicode"

	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

func (s *Server) formatting(_ *glsp.Context, params *protocol.DocumentFormattingParams) ([]protocol.TextEdit, error) {
	document := s.loadDocument(params.TextDocument.URI)
	if document == nil {
		return nil, fmt.Errorf("cannot format an unavailable Cicode document")
	}
	formatted := cicode.Format(document.text)
	if formatted == document.text {
		return []protocol.TextEdit{}, nil
	}
	return []protocol.TextEdit{minimalFormattingEdit(document.text, formatted)}, nil
}

func minimalFormattingEdit(source, formatted string) protocol.TextEdit {
	prefix := 0
	for prefix < len(source) && prefix < len(formatted) && source[prefix] == formatted[prefix] {
		prefix++
	}
	for prefix > 0 && (!utf8.ValidString(source[:prefix]) || !utf8.ValidString(formatted[:prefix])) {
		prefix--
	}

	suffix := 0
	for suffix < len(source)-prefix && suffix < len(formatted)-prefix &&
		source[len(source)-suffix-1] == formatted[len(formatted)-suffix-1] {
		suffix++
	}
	for suffix > 0 {
		sourceStart := len(source) - suffix
		formattedStart := len(formatted) - suffix
		if sourceStart >= prefix && formattedStart >= prefix &&
			(sourceStart == len(source) || utf8.RuneStart(source[sourceStart])) &&
			(formattedStart == len(formatted) || utf8.RuneStart(formatted[formattedStart])) {
			break
		}
		suffix--
	}

	startLine, startCharacter := cicode.PositionAt(source, prefix)
	endLine, endCharacter := cicode.PositionAt(source, len(source)-suffix)
	return protocol.TextEdit{
		Range: protocol.Range{
			Start: protocol.Position{Line: protocol.UInteger(startLine), Character: protocol.UInteger(startCharacter)},
			End:   protocol.Position{Line: protocol.UInteger(endLine), Character: protocol.UInteger(endCharacter)},
		},
		NewText: formatted[prefix : len(formatted)-suffix],
	}
}
