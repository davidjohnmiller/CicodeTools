package lsp

import (
	"path/filepath"
	"strings"
	"testing"

	"cicodetools/internal/cicode"

	protocol "github.com/tliron/glsp/protocol_3_16"
)

func TestPrepareCallHierarchyFindsFunctionDeclaration(t *testing.T) {
	source := "FUNCTION Main()\n\tHelper()\nEND FUNCTION\n\nFUNCTION Helper()\nEND FUNCTION\n"
	doc := &sourceDocument{
		uri:    "file:///Main.ci",
		path:   "C:\\Main.ci",
		text:   source,
		parsed: cicode.Parse(source),
	}
	server := NewServer()
	server.documents[doc.uri] = doc

	helperOffset := -1
	for index := range doc.parsed.Symbols {
		if doc.parsed.Symbols[index].Name == "Helper" {
			helperOffset = doc.parsed.Symbols[index].Span.Start
			break
		}
	}
	if helperOffset < 0 {
		t.Fatal("parsed Helper symbol was not found")
	}
	position := positionAt(source, helperOffset)
	items, err := server.prepareCallHierarchy(nil, &protocol.CallHierarchyPrepareParams{
		TextDocumentPositionParams: protocol.TextDocumentPositionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: protocol.DocumentUri(doc.uri)},
			Position:     position,
		},
	})
	if err != nil {
		t.Fatalf("prepareCallHierarchy returned error: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("got %d items, want 1", len(items))
	}
	if items[0].Name != "Helper" {
		t.Fatalf("item name = %q, want Helper", items[0].Name)
	}
	if items[0].URI != protocol.DocumentUri(doc.uri) {
		t.Fatalf("item URI = %q, want %q", items[0].URI, doc.uri)
	}
}

func TestCallHierarchyOutgoingAndIncomingCalls(t *testing.T) {
	mainSource := "FUNCTION Main()\n\tHelper()\nEND FUNCTION\n"
	helperSource := "FUNCTION Helper()\nEND FUNCTION\n"
	mainDoc := &sourceDocument{
		uri: "file:///Main.ci", path: "C:\\Main.ci", text: mainSource,
		parsed: cicode.Parse(mainSource),
	}
	helperDoc := &sourceDocument{
		uri: "file:///Helper.ci", path: "C:\\Helper.ci", text: helperSource,
		parsed: cicode.Parse(helperSource),
	}
	server := NewServer()
	server.documents[mainDoc.uri] = mainDoc
	server.documents[helperDoc.uri] = helperDoc

	mainSymbol := functionSymbolInDocument(mainDoc, "Main")
	mainItem, ok := server.callHierarchyItem(mainDoc, mainSymbol.Name, mainSymbol.Span)
	if !ok {
		t.Fatal("failed to build Main call hierarchy item")
	}
	outgoing, err := server.callHierarchyOutgoingCalls(nil, &protocol.CallHierarchyOutgoingCallsParams{Item: mainItem})
	if err != nil {
		t.Fatalf("callHierarchyOutgoingCalls returned error: %v", err)
	}
	if len(outgoing) != 1 {
		t.Fatalf("got %d outgoing calls, want 1", len(outgoing))
	}
	if outgoing[0].To.Name != "Helper" {
		t.Fatalf("outgoing target = %q, want Helper", outgoing[0].To.Name)
	}
	if len(outgoing[0].FromRanges) != 1 {
		t.Fatalf("got %d outgoing ranges, want 1", len(outgoing[0].FromRanges))
	}

	helperSymbol := functionSymbolInDocument(helperDoc, "Helper")
	helperItem, ok := server.callHierarchyItem(helperDoc, helperSymbol.Name, helperSymbol.Span)
	if !ok {
		t.Fatal("failed to build Helper call hierarchy item")
	}
	incoming, err := server.callHierarchyIncomingCalls(nil, &protocol.CallHierarchyIncomingCallsParams{Item: helperItem})
	if err != nil {
		t.Fatalf("callHierarchyIncomingCalls returned error: %v", err)
	}
	if len(incoming) != 1 {
		t.Fatalf("got %d incoming calls, want 1", len(incoming))
	}
	if incoming[0].From.Name != "Main" {
		t.Fatalf("incoming caller = %q, want Main", incoming[0].From.Name)
	}
	if len(incoming[0].FromRanges) != 1 {
		t.Fatalf("got %d incoming ranges, want 1", len(incoming[0].FromRanges))
	}
}

func TestCallHierarchyUsesProjectVisibility(t *testing.T) {
	collection := t.TempDir()
	mainProject, _, _, _ := writeProjectFixture(t, collection)
	rootURI := pathToURI(collection)
	server := NewServer()
	if _, err := server.initialize(nil, &protocol.InitializeParams{RootURI: &rootURI}); err != nil {
		t.Fatal(err)
	}

	mainURI := pathToURI(filepath.Join(mainProject, "Main.ci"))
	mainDoc := server.document(protocol.DocumentUri(mainURI))
	mainSymbol := functionSymbolInDocument(mainDoc, "Main")
	mainItem, ok := server.callHierarchyItem(mainDoc, mainSymbol.Name, mainSymbol.Span)
	if !ok {
		t.Fatal("failed to build Main call hierarchy item")
	}

	outgoing, err := server.callHierarchyOutgoingCalls(nil, &protocol.CallHierarchyOutgoingCallsParams{Item: mainItem})
	if err != nil {
		t.Fatalf("callHierarchyOutgoingCalls returned error: %v", err)
	}
	if len(outgoing) != 2 {
		t.Fatalf("got %d project-visible outgoing calls, want 2: %#v", len(outgoing), outgoing)
	}
	got := map[string]bool{}
	for _, call := range outgoing {
		got[strings.ToLower(call.To.Name)] = true
	}
	if !got["libraryfunction"] || !got["nestedfunction"] {
		t.Fatalf("outgoing calls = %#v, want LibraryFunction and NestedFunction", got)
	}

	libraryDoc := server.document(protocol.DocumentUri(pathToURI(filepath.Join(collection, "Library", "Lib.ci"))))
	librarySymbol := functionSymbolInDocument(libraryDoc, "LibraryFunction")
	libraryItem, ok := server.callHierarchyItem(libraryDoc, librarySymbol.Name, librarySymbol.Span)
	if !ok {
		t.Fatal("failed to build LibraryFunction call hierarchy item")
	}
	incoming, err := server.callHierarchyIncomingCalls(nil, &protocol.CallHierarchyIncomingCallsParams{Item: libraryItem})
	if err != nil {
		t.Fatalf("callHierarchyIncomingCalls returned error: %v", err)
	}
	if len(incoming) != 1 || incoming[0].From.Name != "Main" {
		t.Fatalf("got project-scoped incoming calls %#v, want Main", incoming)
	}
}

func TestCallHierarchyDoesNotCrossPrivateFunctionFile(t *testing.T) {
	sameSource := "PRIVATE FUNCTION Hidden()\nEND\nFUNCTION Main()\nHidden()\nEND"
	otherSource := "FUNCTION Other()\nHidden()\nEND"
	sameDoc := &sourceDocument{
		uri: "file:///Same.ci", path: "C:\\Same.ci", text: sameSource,
		parsed: cicode.Parse(sameSource),
	}
	otherDoc := &sourceDocument{
		uri: "file:///Other.ci", path: "C:\\Other.ci", text: otherSource,
		parsed: cicode.Parse(otherSource),
	}
	server := NewServer()
	server.documents[sameDoc.uri] = sameDoc
	server.documents[otherDoc.uri] = otherDoc

	hiddenSymbol := functionSymbolInDocument(sameDoc, "Hidden")
	hiddenItem, ok := server.callHierarchyItem(sameDoc, hiddenSymbol.Name, hiddenSymbol.Span)
	if !ok {
		t.Fatal("failed to build Hidden call hierarchy item")
	}
	incoming, err := server.callHierarchyIncomingCalls(nil, &protocol.CallHierarchyIncomingCallsParams{Item: hiddenItem})
	if err != nil {
		t.Fatalf("callHierarchyIncomingCalls returned error: %v", err)
	}
	if len(incoming) != 1 || incoming[0].From.Name != "Main" {
		t.Fatalf("PRIVATE incoming calls = %#v, want only same-file Main", incoming)
	}

	mainItem, ok := server.callHierarchyItem(sameDoc, "Main", functionSymbolInDocument(sameDoc, "Main").Span)
	if !ok {
		t.Fatal("failed to build Main call hierarchy item")
	}
	outgoing, err := server.callHierarchyOutgoingCalls(nil, &protocol.CallHierarchyOutgoingCallsParams{Item: mainItem})
	if err != nil {
		t.Fatalf("callHierarchyOutgoingCalls returned error: %v", err)
	}
	if len(outgoing) != 1 || outgoing[0].To.Name != "Hidden" {
		t.Fatalf("same-file PRIVATE outgoing calls = %#v, want Hidden", outgoing)
	}
}
