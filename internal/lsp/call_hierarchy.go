package lsp

import (
	"sort"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/davidjohnmiller/CicodeTools/internal/cicode"

	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

func (s *Server) prepareCallHierarchy(_ *glsp.Context, params *protocol.CallHierarchyPrepareParams) ([]protocol.CallHierarchyItem, error) {
	doc := s.document(params.TextDocument.URI)
	if doc == nil {
		return nil, nil
	}

	offset := offsetAt(doc.text, params.Position)
	if symbol := functionSymbolAt(doc, offset); symbol != nil {
		if item, ok := s.callHierarchyItem(doc, symbol.Name, symbol.Span); ok {
			return []protocol.CallHierarchyItem{item}, nil
		}
		return nil, nil
	}

	for _, ref := range doc.parsed.References {
		if spanContains(ref.Span, offset) {
			resolved := s.resolve(ref.Name, ref.Scope, doc.uri)
			if len(resolved) == 1 {
				target := resolved[0]
				if s.callHierarchyFunctionAccessible(target, doc) {
					if item, ok := s.callHierarchyItem(target.document, target.symbol.Name, target.symbol.Span); ok {
						return []protocol.CallHierarchyItem{item}, nil
					}
				}
			}
			return nil, nil
		}
	}

	return nil, nil
}

func (s *Server) callHierarchyIncomingCalls(_ *glsp.Context, params *protocol.CallHierarchyIncomingCallsParams) ([]protocol.CallHierarchyIncomingCall, error) {
	targetName := params.Item.Name
	if targetName == "" {
		return nil, nil
	}

	docs := s.projectDocuments(params.Item.URI)
	sort.Slice(docs, func(i, j int) bool { return docs[i].uri < docs[j].uri })

	byCaller := make(map[string]*protocol.CallHierarchyIncomingCall)
	for _, doc := range docs {
		for _, ref := range doc.parsed.References {
			if !strings.EqualFold(ref.Name, targetName) {
				continue
			}
			callerName := ref.Scope
			if callerName == "" {
				continue
			}
			resolved := s.resolve(ref.Name, ref.Scope, doc.uri)
			if len(resolved) != 1 {
				continue
			}
			target := resolved[0]
			if !strings.EqualFold(target.symbol.Name, targetName) ||
				target.uri != params.Item.URI ||
				!s.callHierarchyFunctionAccessible(target, doc) {
				continue
			}
			caller := functionSymbolInDocument(doc, callerName)
			if caller == nil {
				continue
			}
			key := strings.ToLower(callerName) + "\x00" + doc.uri
			call, ok := byCaller[key]
			if !ok {
				item, ok := s.callHierarchyItem(doc, caller.Name, caller.Span)
				if !ok {
					continue
				}
				call = &protocol.CallHierarchyIncomingCall{
					From: item,
				}
				byCaller[key] = call
			}
			call.FromRanges = append(call.FromRanges, callHierarchySpanRange(doc.text, ref.Span))
		}
	}

	result := make([]protocol.CallHierarchyIncomingCall, 0, len(byCaller))
	for _, call := range byCaller {
		result = append(result, *call)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].From.URI == result[j].From.URI {
			return result[i].From.Name < result[j].From.Name
		}
		return result[i].From.URI < result[j].From.URI
	})
	return result, nil
}

func (s *Server) callHierarchyOutgoingCalls(_ *glsp.Context, params *protocol.CallHierarchyOutgoingCallsParams) ([]protocol.CallHierarchyOutgoingCall, error) {
	callerName := params.Item.Name
	if callerName == "" {
		return nil, nil
	}

	callerDoc := s.document(params.Item.URI)
	if callerDoc == nil {
		resolved := s.resolve(callerName, "", params.Item.URI)
		if len(resolved) == 1 {
			callerDoc = resolved[0].document
		}
	}
	if callerDoc == nil {
		return nil, nil
	}

	byTarget := make(map[string]*protocol.CallHierarchyOutgoingCall)
	for _, ref := range callerDoc.parsed.References {
		if !strings.EqualFold(ref.Scope, callerName) {
			continue
		}
		resolved := s.resolve(ref.Name, ref.Scope, callerDoc.uri)
		if len(resolved) != 1 {
			continue
		}
		targetLocation := resolved[0]
		target := &targetLocation.symbol
		if !s.callHierarchyFunctionAccessible(targetLocation, callerDoc) {
			continue
		}
		targetDoc := targetLocation.document
		if targetDoc == nil {
			continue
		}
		key := strings.ToLower(target.Name) + "\x00" + targetDoc.uri
		call, ok := byTarget[key]
		if !ok {
			item, ok := s.callHierarchyItem(targetDoc, target.Name, target.Span)
			if !ok {
				continue
			}
			call = &protocol.CallHierarchyOutgoingCall{To: item}
			byTarget[key] = call
		}
		call.FromRanges = append(call.FromRanges, callHierarchySpanRange(callerDoc.text, ref.Span))
	}

	result := make([]protocol.CallHierarchyOutgoingCall, 0, len(byTarget))
	for _, call := range byTarget {
		result = append(result, *call)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].To.URI == result[j].To.URI {
			return result[i].To.Name < result[j].To.Name
		}
		return result[i].To.URI < result[j].To.URI
	})
	return result, nil
}

func (s *Server) document(uri protocol.DocumentUri) *sourceDocument {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if doc := s.documents[string(uri)]; doc != nil {
		return doc
	}
	if path, ok := uriToPath(string(uri)); ok {
		key := workspacePathKey(path)
		for _, doc := range s.documents {
			if workspacePathKey(doc.path) == key {
				return doc
			}
		}
	}
	return nil
}

func (s *Server) callHierarchyItem(doc *sourceDocument, name string, span cicode.Span) (protocol.CallHierarchyItem, bool) {
	rng := callHierarchySpanRange(doc.text, span)
	return protocol.CallHierarchyItem{
		Name:           name,
		Kind:           protocol.SymbolKindFunction,
		URI:            protocol.DocumentUri(doc.uri),
		Range:          rng,
		SelectionRange: rng,
	}, true
}

func (s *Server) callHierarchyFunctionAccessible(target symbolLocation, caller *sourceDocument) bool {
	if target.document == nil || caller == nil {
		return false
	}
	for _, declaration := range target.document.parsed.Functions {
		if strings.EqualFold(declaration.Name, target.symbol.Name) && declaration.Private &&
			target.document.uri != caller.uri {
			return false
		}
	}
	return true
}

func functionSymbolAt(doc *sourceDocument, offset int) *cicode.Symbol {
	for index := range doc.parsed.Symbols {
		symbol := &doc.parsed.Symbols[index]
		if symbol.Kind == cicode.Function && spanContains(symbol.Span, offset) {
			return symbol
		}
	}
	return nil
}

func functionSymbolInDocument(doc *sourceDocument, name string) *cicode.Symbol {
	for index := range doc.parsed.Symbols {
		symbol := &doc.parsed.Symbols[index]
		if symbol.Kind == cicode.Function && strings.EqualFold(symbol.Name, name) {
			return symbol
		}
	}
	return nil
}

func spanContains(span cicode.Span, offset int) bool {
	return offset >= span.Start && offset <= span.End
}

func offsetAt(text string, position protocol.Position) int {
	if position.Line == 0 {
		// Handled below; character counts are UTF-16 code units.
	}

	line := uint32(0)
	byteOffset := 0
	for byteOffset < len(text) && line < position.Line {
		if text[byteOffset] == '\n' {
			line++
		}
		byteOffset++
	}

	character := uint32(0)
	for byteOffset < len(text) && text[byteOffset] != '\n' && text[byteOffset] != '\r' && character < position.Character {
		r, size := utf8.DecodeRuneInString(text[byteOffset:])
		character += uint32(utf16.RuneLen(r))
		byteOffset += size
	}
	return byteOffset
}

func callHierarchySpanRange(text string, span cicode.Span) protocol.Range {
	return protocol.Range{
		Start: positionAt(text, span.Start),
		End:   positionAt(text, span.End),
	}
}

func positionAt(text string, offset int) protocol.Position {
	if offset < 0 {
		offset = 0
	}
	if offset > len(text) {
		offset = len(text)
	}

	line := uint32(0)
	character := uint32(0)
	for index := 0; index < offset; {
		r, size := utf8.DecodeRuneInString(text[index:])
		index += size
		if r == '\n' {
			line++
			character = 0
		} else if r != '\r' {
			character += uint32(utf16.RuneLen(r))
		}
	}
	return protocol.Position{Line: line, Character: character}
}
