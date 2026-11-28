package lsp

import (
	"fmt"
	"sort"
	"strings"

	"github.com/davidjohnmiller/CicodeTools/internal/cicode"

	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

func (s *Server) rename(_ *glsp.Context, params *protocol.RenameParams) (*protocol.WorkspaceEdit, error) {
	if !cicode.IsValidIdentifier(params.NewName) {
		return nil, fmt.Errorf("%q is not a valid, non-reserved Cicode identifier", params.NewName)
	}
	document := s.loadDocument(params.TextDocument.URI)
	if document == nil {
		return nil, fmt.Errorf("cannot rename a symbol in an unavailable document")
	}
	offset := cicode.OffsetAt(document.text, int(params.Position.Line), int(params.Position.Character))
	name, scope, declaration := identifierAt(document, offset)
	if name == "" {
		return nil, fmt.Errorf("no Cicode symbol at the requested position")
	}
	if declaration == nil && s.projectDBFMatchCount(name, document.uri) > 0 {
		return nil, fmt.Errorf("cannot rename DBF-backed project metadata symbol %q", name)
	}
	if declaration != nil {
		scope = declaration.symbol.Scope
	}
	resolved := s.resolve(name, scope, document.uri)
	if len(resolved) != 1 {
		return nil, fmt.Errorf("cannot rename %q because it is unresolved or ambiguous", name)
	}
	target := resolved[0]
	if s.renameCollides(target, params.NewName) {
		return nil, fmt.Errorf("cannot rename %q to %q because that name is already declared", name, params.NewName)
	}

	type editLocation struct {
		uri  string
		text string
		span cicode.Span
	}
	locations := make([]editLocation, 0)
	for _, candidate := range s.projectDocuments(document.uri) {
		for _, symbol := range candidate.parsed.Symbols {
			if !strings.EqualFold(symbol.Name, target.symbol.Name) || !strings.EqualFold(symbol.Scope, target.symbol.Scope) {
				continue
			}
			if target.symbol.Scope != "" && candidate.uri != target.uri {
				continue
			}
			locations = append(locations, editLocation{uri: candidate.uri, text: candidate.text, span: symbol.Span})
		}
		for _, reference := range candidate.parsed.References {
			if !strings.EqualFold(reference.Name, target.symbol.Name) {
				continue
			}
			if target.symbol.Scope != "" {
				if candidate.uri != target.uri || !strings.EqualFold(reference.Scope, target.symbol.Scope) {
					continue
				}
			} else if reference.Scope != "" && hasLocal(candidate, reference.Name, reference.Scope) {
				continue
			}
			locations = append(locations, editLocation{uri: candidate.uri, text: candidate.text, span: reference.Span})
		}
	}

	sort.Slice(locations, func(i, j int) bool {
		if locations[i].uri == locations[j].uri {
			return locations[i].span.Start > locations[j].span.Start
		}
		return locations[i].uri < locations[j].uri
	})
	changes := make(map[protocol.DocumentUri][]protocol.TextEdit)
	for _, location := range locations {
		uri := protocol.DocumentUri(location.uri)
		changes[uri] = append(changes[uri], protocol.TextEdit{
			Range:   spanRange(location.text, location.span),
			NewText: params.NewName,
		})
	}
	return &protocol.WorkspaceEdit{Changes: changes}, nil
}

func (s *Server) renameCollides(target symbolLocation, newName string) bool {
	for _, document := range s.projectDocuments(target.uri) {
		for _, symbol := range document.parsed.Symbols {
			if symbol.Span == target.symbol.Span && document.uri == target.uri {
				continue
			}
			if !strings.EqualFold(symbol.Name, newName) {
				continue
			}
			if target.symbol.Scope == "" {
				if symbol.Scope == "" {
					return true
				}
				continue
			}
			if symbol.Scope == "" || document.uri == target.uri && strings.EqualFold(symbol.Scope, target.symbol.Scope) {
				return true
			}
		}
	}
	return false
}

func (s *Server) codeActions(_ *glsp.Context, params *protocol.CodeActionParams) (any, error) {
	document := s.loadDocument(params.TextDocument.URI)
	if document == nil {
		return []protocol.CodeAction{}, nil
	}
	if len(params.Context.Only) > 0 && !includesQuickFix(params.Context.Only) {
		return []protocol.CodeAction{}, nil
	}

	actions := make([]protocol.CodeAction, 0)
	diagnostics := s.diagnosticsForDocument(document)
	seen := make(map[string]struct{})
	for _, reported := range params.Context.Diagnostics {
		start := cicode.OffsetAt(document.text, int(reported.Range.Start.Line), int(reported.Range.Start.Character))
		end := cicode.OffsetAt(document.text, int(reported.Range.End.Line), int(reported.Range.End.Character))
		if start > end {
			continue
		}
		span := cicode.Span{Start: start, End: end}
		var current *cicode.Diagnostic
		for _, diagnostic := range diagnostics {
			codeMatches := reported.Code == nil || reported.Code.Value == nil ||
				reported.Code.Value == diagnostic.Code
			if codeMatches && diagnostic.Span == span && diagnostic.Message == reported.Message {
				current = &diagnostic
				break
			}
		}
		if current == nil {
			continue
		}
		title, editSpan, newText, ok := diagnosticQuickFix(document.text, diagnostics, *current)
		if !ok {
			continue
		}
		key := fmt.Sprintf("%s:%d:%d", current.Code, current.Span.Start, current.Span.End)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		kind := protocol.CodeActionKindQuickFix
		preferred := true
		actions = append(actions, protocol.CodeAction{
			Title:       title,
			Kind:        &kind,
			Diagnostics: []protocol.Diagnostic{protocolDiagnostic(document.text, *current)},
			IsPreferred: &preferred,
			Edit: &protocol.WorkspaceEdit{Changes: map[protocol.DocumentUri][]protocol.TextEdit{
				params.TextDocument.URI: {{Range: spanRange(document.text, editSpan), NewText: newText}},
			}},
		})
	}
	return actions, nil
}

func diagnosticQuickFix(text string, diagnostics []cicode.Diagnostic, diagnostic cicode.Diagnostic) (string, cicode.Span, string, bool) {
	switch diagnostic.Code {
	case "cicode.syntax.unmatched-closing-delimiter":
		if diagnostic.Span.End-diagnostic.Span.Start != 1 ||
			diagnostic.Span.Start < 0 || diagnostic.Span.End > len(text) ||
			!strings.Contains(")]}", text[diagnostic.Span.Start:diagnostic.Span.End]) {
			return "", cicode.Span{}, "", false
		}
		delimiter := text[diagnostic.Span.Start:diagnostic.Span.End]
		return "Remove unmatched closing delimiter `" + delimiter + "`", diagnostic.Span, "", true
	case "cicode.syntax.unclosed-delimiter":
		if diagnostic.Span.End-diagnostic.Span.Start != 1 ||
			diagnostic.Span.Start < 0 || diagnostic.Span.End > len(text) {
			return "", cicode.Span{}, "", false
		}
		opening := text[diagnostic.Span.Start:diagnostic.Span.End]
		closing := map[string]string{"(": ")", "[": "]", "{": "}"}[opening]
		if closing == "" {
			return "", cicode.Span{}, "", false
		}
		if strings.TrimSpace(text[diagnostic.Span.End:]) != "" {
			return "", cicode.Span{}, "", false
		}
		unclosedCount := 0
		for _, candidate := range diagnostics {
			if candidate.Code == "cicode.syntax.unclosed-delimiter" {
				unclosedCount++
			}
			if candidate.Code == "cicode.syntax.unmatched-closing-delimiter" ||
				strings.HasPrefix(candidate.Message, "mismatched closing delimiter") {
				return "", cicode.Span{}, "", false
			}
		}
		if unclosedCount != 1 {
			return "", cicode.Span{}, "", false
		}
		fixed := text + closing
		for _, candidate := range cicode.Validate(fixed) {
			if candidate.Code == "cicode.syntax.unclosed-delimiter" ||
				candidate.Code == "cicode.syntax.unmatched-closing-delimiter" ||
				strings.HasPrefix(candidate.Message, "mismatched closing delimiter") {
				return "", cicode.Span{}, "", false
			}
		}
		end := len(text)
		return "Insert matching closing delimiter `" + closing + "`", cicode.Span{Start: end, End: end}, closing, true
	case "cicode.call.obsolete-built-in":
		if diagnostic.Span.Start < 0 || diagnostic.Span.End > len(text) || diagnostic.Span.Start >= diagnostic.Span.End {
			return "", cicode.Span{}, "", false
		}
		oldName := text[diagnostic.Span.Start:diagnostic.Span.End]
		replacement, ok := ObsoleteStandardFunctionReplacement(oldName)
		if !ok {
			return "", cicode.Span{}, "", false
		}
		return "Replace obsolete function with `" + replacement + "`", diagnostic.Span, replacement, true
	default:
		return "", cicode.Span{}, "", false
	}
}

func includesQuickFix(kinds []protocol.CodeActionKind) bool {
	for _, kind := range kinds {
		if kind == protocol.CodeActionKindQuickFix || strings.HasPrefix(string(protocol.CodeActionKindQuickFix), string(kind)+".") {
			return true
		}
	}
	return false
}
