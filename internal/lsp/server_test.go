package lsp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/davidjohnmiller/CicodeTools/internal/cicode"

	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

func TestDocumentOpenPublishesAndCloseClearsSyntaxDiagnostics(t *testing.T) {
	type notification struct {
		method string
		params any
	}
	notifications := make([]notification, 0, 2)
	ctx := &glsp.Context{Notify: func(method string, params any) {
		notifications = append(notifications, notification{method: method, params: params})
	}}
	server := NewServer()
	uri := "file:///workspace/Main.ci"
	source := "FUNCTION Main()\nIF ready THEN"
	if err := server.didOpen(ctx, &protocol.DidOpenTextDocumentParams{
		TextDocument: protocol.TextDocumentItem{URI: uri, LanguageID: "cicode", Version: 4, Text: source},
	}); err != nil {
		t.Fatal(err)
	}
	if len(notifications) != 1 || notifications[0].method != protocol.ServerTextDocumentPublishDiagnostics {
		t.Fatalf("unexpected open notification: %#v", notifications)
	}
	published := notifications[0].params.(protocol.PublishDiagnosticsParams)
	if published.Version == nil || *published.Version != 4 || len(published.Diagnostics) != 2 {
		t.Fatalf("unexpected diagnostics payload: %#v", published)
	}
	if published.Diagnostics[0].Source == nil || *published.Diagnostics[0].Source != "cicode-lsp" {
		t.Fatalf("unexpected diagnostic source: %#v", published.Diagnostics[0])
	}

	if err := server.didClose(ctx, &protocol.DidCloseTextDocumentParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
	}); err != nil {
		t.Fatal(err)
	}
	if len(notifications) != 2 {
		t.Fatalf("got %d notifications after close, want 2 total", len(notifications))
	}
	cleared := notifications[1].params.(protocol.PublishDiagnosticsParams)
	if len(cleared.Diagnostics) != 0 {
		t.Fatalf("close did not clear diagnostics: %#v", cleared.Diagnostics)
	}
}

func TestWorkspaceDiagnosticsCoverIndexedFilesAndTrackProjectSignatures(t *testing.T) {
	root := t.TempDir()
	libraryPath := filepath.Join(root, "Library.ci")
	callerPath := filepath.Join(root, "Caller.ci")
	if err := os.WriteFile(libraryPath, []byte("FUNCTION Update(INT value)\nEND"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(callerPath, []byte("FUNCTION Main()\nUpdate();\nEND"), 0o600); err != nil {
		t.Fatal(err)
	}

	type published struct {
		uri         protocol.DocumentUri
		diagnostics []protocol.Diagnostic
		version     *protocol.UInteger
	}
	var notifications []published
	ctx := &glsp.Context{Notify: func(method string, params any) {
		if method != protocol.ServerTextDocumentPublishDiagnostics {
			return
		}
		result := params.(protocol.PublishDiagnosticsParams)
		notifications = append(notifications, published{
			uri: result.URI, diagnostics: result.Diagnostics, version: result.Version,
		})
	}}
	server := NewServer()
	rootURI := pathToURI(root)
	if _, err := server.initialize(nil, &protocol.InitializeParams{RootURI: &rootURI}); err != nil {
		t.Fatal(err)
	}
	if err := server.initialized(ctx, &protocol.InitializedParams{}); err != nil {
		t.Fatal(err)
	}
	libraryURI, callerURI := protocol.DocumentUri(pathToURI(libraryPath)), protocol.DocumentUri(pathToURI(callerPath))
	lastDiagnostics := func(uri protocol.DocumentUri) published {
		t.Helper()
		for _, notification := range slices.Backward(notifications) {
			if notification.uri == uri {
				return notification
			}
		}
		t.Fatalf("no diagnostics were published for %s", uri)
		return published{}
	}
	callerDiagnostics := lastDiagnostics(callerURI)
	if len(callerDiagnostics.diagnostics) != 1 ||
		!strings.Contains(callerDiagnostics.diagnostics[0].Message, "accepts 1") {
		t.Fatalf("initial workspace diagnostics missed the cross-file call: %#v", callerDiagnostics)
	}

	if err := server.didOpen(ctx, &protocol.DidOpenTextDocumentParams{
		TextDocument: protocol.TextDocumentItem{
			URI: callerURI, Version: 3, Text: "FUNCTION Main()\nUpdate(1);\nEND",
		},
	}); err != nil {
		t.Fatal(err)
	}
	if got := lastDiagnostics(callerURI); len(got.diagnostics) != 0 || got.version == nil || *got.version != 3 {
		t.Fatalf("open-buffer diagnostics were not authoritative/versioned: %#v", got)
	}

	if err := server.didOpen(ctx, &protocol.DidOpenTextDocumentParams{
		TextDocument: protocol.TextDocumentItem{
			URI: libraryURI, Version: 2, Text: "FUNCTION Update(INT value, INT extra)\nEND",
		},
	}); err != nil {
		t.Fatal(err)
	}
	callerDiagnostics = lastDiagnostics(callerURI)
	if len(callerDiagnostics.diagnostics) != 1 ||
		!strings.Contains(callerDiagnostics.diagnostics[0].Message, "accepts 2") ||
		callerDiagnostics.version == nil || *callerDiagnostics.version != 3 {
		t.Fatalf("signature edit did not refresh versioned caller diagnostics: %#v", callerDiagnostics)
	}

	if err := server.didClose(ctx, &protocol.DidCloseTextDocumentParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: callerURI},
	}); err != nil {
		t.Fatal(err)
	}
	if got := lastDiagnostics(callerURI); len(got.diagnostics) != 1 || got.version != nil {
		t.Fatalf("closing the caller did not restore indexed disk diagnostics: %#v", got)
	}

	createdPath := filepath.Join(root, "Created.ci")
	if err := os.WriteFile(createdPath, []byte("FUNCTION Created()\nUpdate();\nEND"), 0o600); err != nil {
		t.Fatal(err)
	}
	createdURI := protocol.DocumentUri(pathToURI(createdPath))
	if err := server.didChangeWatchedFiles(ctx, &protocol.DidChangeWatchedFilesParams{
		Changes: []protocol.FileEvent{{URI: createdURI, Type: protocol.FileChangeTypeCreated}},
	}); err != nil {
		t.Fatal(err)
	}
	if got := lastDiagnostics(createdURI); len(got.diagnostics) != 1 ||
		!strings.Contains(got.diagnostics[0].Message, "accepts 2") {
		t.Fatalf("created file did not receive workspace diagnostics: %#v", got)
	}

	if err := os.Remove(createdPath); err != nil {
		t.Fatal(err)
	}
	if err := server.didChangeWatchedFiles(ctx, &protocol.DidChangeWatchedFilesParams{
		Changes: []protocol.FileEvent{{URI: createdURI, Type: protocol.FileChangeTypeDeleted}},
	}); err != nil {
		t.Fatal(err)
	}
	if got := lastDiagnostics(createdURI); len(got.diagnostics) != 0 {
		t.Fatalf("deleted file diagnostics were not cleared: %#v", got)
	}

	if err := os.Remove(libraryPath); err != nil {
		t.Fatal(err)
	}
	if err := server.didChangeWatchedFiles(ctx, &protocol.DidChangeWatchedFilesParams{
		Changes: []protocol.FileEvent{{URI: libraryURI, Type: protocol.FileChangeTypeDeleted}},
	}); err != nil {
		t.Fatal(err)
	}
	if got := lastDiagnostics(callerURI); len(got.diagnostics) != 1 {
		t.Fatalf("deleting an open declaration file discarded its buffer too early: %#v", got)
	}
	if err := server.didClose(ctx, &protocol.DidCloseTextDocumentParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: libraryURI},
	}); err != nil {
		t.Fatal(err)
	}
	if got := lastDiagnostics(callerURI); len(got.diagnostics) != 0 {
		t.Fatalf("closing a deleted declaration file left stale cross-file diagnostics: %#v", got)
	}
}

func TestWorkspaceRemovalRefreshesDiagnosticsForRetainedOpenDocuments(t *testing.T) {
	root := t.TempDir()
	libraryPath := filepath.Join(root, "Library.ci")
	callerPath := filepath.Join(root, "Caller.ci")
	if err := os.WriteFile(libraryPath, []byte("FUNCTION ProjectCall(INT value)\nEND"), 0o600); err != nil {
		t.Fatal(err)
	}
	callerSource := "FUNCTION Main()\nProjectCall();\nEND"
	if err := os.WriteFile(callerPath, []byte(callerSource), 0o600); err != nil {
		t.Fatal(err)
	}

	type published struct {
		uri         protocol.DocumentUri
		diagnostics []protocol.Diagnostic
	}
	var notifications []published
	ctx := &glsp.Context{Notify: func(method string, params any) {
		if method != protocol.ServerTextDocumentPublishDiagnostics {
			return
		}
		result := params.(protocol.PublishDiagnosticsParams)
		notifications = append(notifications, published{uri: result.URI, diagnostics: result.Diagnostics})
	}}
	server := NewServer()
	rootURI := pathToURI(root)
	if _, err := server.initialize(nil, &protocol.InitializeParams{
		WorkspaceFolders: []protocol.WorkspaceFolder{{Name: "project", URI: rootURI}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := server.initialized(ctx, &protocol.InitializedParams{}); err != nil {
		t.Fatal(err)
	}
	callerURI := protocol.DocumentUri(pathToURI(callerPath))
	if err := server.didOpen(ctx, &protocol.DidOpenTextDocumentParams{
		TextDocument: protocol.TextDocumentItem{URI: callerURI, Version: 1, Text: callerSource},
	}); err != nil {
		t.Fatal(err)
	}
	if len(notifications[len(notifications)-1].diagnostics) != 1 {
		t.Fatal("expected a cross-file diagnostic before workspace removal")
	}

	if err := server.didChangeWorkspaceFolders(ctx, &protocol.DidChangeWorkspaceFoldersParams{
		Event: protocol.WorkspaceFoldersChangeEvent{
			Removed: []protocol.WorkspaceFolder{{Name: "project", URI: rootURI}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	for _, notification := range slices.Backward(notifications) {
		if notification.uri == callerURI {
			if len(notification.diagnostics) != 0 {
				t.Fatalf("workspace removal left stale cross-file diagnostics: %#v", notification)
			}
			return
		}
	}
	t.Fatal("workspace removal did not refresh the retained open document")
}

func TestDocumentChangesIgnoreOlderVersions(t *testing.T) {
	server := NewServer()
	uri := "file:///workspace/Main.ci"
	if err := server.didOpen(nil, &protocol.DidOpenTextDocumentParams{
		TextDocument: protocol.TextDocumentItem{URI: uri, Version: 3, Text: "FUNCTION Current()\nEND"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := server.didChange(nil, &protocol.DidChangeTextDocumentParams{
		TextDocument:   protocol.VersionedTextDocumentIdentifier{URI: uri, Version: 2},
		ContentChanges: []any{protocol.TextDocumentContentChangeEventWhole{Text: "FUNCTION Stale()\nEND"}},
	}); err != nil {
		t.Fatal(err)
	}
	if document := server.getDocument(uri); document == nil || document.version != 3 || !strings.Contains(document.text, "Current") {
		t.Fatalf("older document change replaced current content: %#v", document)
	}
}

func TestCallArityDiagnosticsPublishWarningSeverityAndStableCode(t *testing.T) {
	var published protocol.PublishDiagnosticsParams
	ctx := &glsp.Context{Notify: func(method string, params any) {
		if method == protocol.ServerTextDocumentPublishDiagnostics {
			published = params.(protocol.PublishDiagnosticsParams)
		}
	}}
	source := "FUNCTION Update(INT value)\nEND\nFUNCTION Main()\nUpdate();\nEND"
	err := NewServer().didOpen(ctx, &protocol.DidOpenTextDocumentParams{
		TextDocument: protocol.TextDocumentItem{
			URI: "file:///workspace/Main.ci", Version: 1, Text: source,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var diagnostic *protocol.Diagnostic
	for index := range published.Diagnostics {
		if published.Diagnostics[index].Code != nil &&
			published.Diagnostics[index].Code.Value == "cicode.call.argument-count" {
			diagnostic = &published.Diagnostics[index]
			break
		}
	}
	if diagnostic == nil {
		t.Fatalf("published diagnostics do not include call-arity warning: %#v", published.Diagnostics)
	}
	if diagnostic.Severity == nil || *diagnostic.Severity != protocol.DiagnosticSeverityWarning {
		t.Fatalf("call arity was not published as a warning: %#v", diagnostic)
	}
	if diagnostic.Code == nil || diagnostic.Code.Value != "cicode.call.argument-count" {
		t.Fatalf("call arity diagnostic lacks a stable code: %#v", diagnostic.Code)
	}
}

func TestFunctionDeclarationComparisonTracksPrivateModifier(t *testing.T) {
	private := cicode.Parse("PRIVATE FUNCTION Configure()\nEND").Functions
	public := cicode.Parse("FUNCTION Configure()\nEND").Functions
	if sameFunctionDeclarations(private, public) {
		t.Fatal("PRIVATE modifier changes were not detected for workspace diagnostic refresh")
	}
}

func TestCodeLensCountsProjectFunctionReferences(t *testing.T) {
	server := NewServer()
	declarationURI := "file:///workspace/Library.ci"
	callerURI := "file:///workspace/Main.ci"
	server.setDocument(declarationURI, "FUNCTION RunTask(INT value)\nEND\n", 1, true)
	server.setDocument(callerURI, "FUNCTION Main()\nRunTask(1);\nRunTask(2);\nEND\n", 1, true)
	lenses, err := server.codeLens(nil, &protocol.CodeLensParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: declarationURI},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(lenses) != 1 || lenses[0].Command == nil || lenses[0].Command.Title != "2 references" ||
		lenses[0].Command.Command != "editor.action.showReferences" {
		t.Fatalf("got %#v, want one two-reference CodeLens", lenses)
	}
	locations, ok := lenses[0].Command.Arguments[2].([]protocol.Location)
	if !ok || len(locations) != 2 {
		t.Fatalf("CodeLens carries incorrect reference locations: %#v", lenses[0].Command.Arguments)
	}
}

func TestFoldingRangesCoverCodeBlocksAndCommentGroups(t *testing.T) {
	source := `FUNCTION Main()
/*
 * Function details
 */
IF ready THEN
Run();
END
END`
	ranges := documentFoldingRanges(source)
	if len(ranges) != 3 {
		t.Fatalf("got %#v, want function, IF, and comment folding ranges", ranges)
	}
	var commentsFound, functionFound, ifFound bool
	for _, range_ := range ranges {
		if range_.Kind != nil && *range_.Kind == string(protocol.FoldingRangeKindComment) {
			commentsFound = true
			continue
		}
		if range_.StartLine == 0 && range_.EndLine == 7 {
			functionFound = true
		}
		if range_.StartLine == 4 && range_.EndLine == 6 {
			ifFound = true
		}
	}
	if !commentsFound || !functionFound || !ifFound {
		t.Fatalf("fold ranges missed expected blocks: %#v", ranges)
	}
}

func TestExecuteProductivityCommands(t *testing.T) {
	server := NewServer()
	uri := "file:///workspace/Main.ci"
	source := "  FUNCTION Configure(INT mode, STRING name = \"\")\nEND"
	server.setDocument(uri, source, 1, true)
	position := map[string]any{"uri": uri, "line": float64(0), "character": float64(14)}
	documentation, err := server.executeCommand(nil, &protocol.ExecuteCommandParams{
		Command:   "cicode.getFunctionDoc",
		Arguments: []any{position},
	})
	if err != nil {
		t.Fatal(err)
	}
	result, ok := documentation.(*functionDocumentation)
	if !ok || result.Name != "Configure" || strings.Join(result.Parameters, ",") != "mode,name" ||
		result.Line != 0 || result.Indent != "  " {
		t.Fatalf("unexpected generated-doc payload: %#v", documentation)
	}

	help, err := server.executeCommand(nil, &protocol.ExecuteCommandParams{
		Command: "cicode.getFunctionHelp", Arguments: []any{"UserCreate"},
	})
	if err != nil || help != "https://docs.aveva.com/bundle/plant-scada/page/1192347.html" {
		t.Fatalf("unexpected standard-function help: %v, %v", help, err)
	}
	if _, err := server.executeCommand(nil, &protocol.ExecuteCommandParams{Command: "invalid"}); err == nil {
		t.Fatal("unsupported execute command was accepted")
	}
}

func TestObsoleteBuiltInDiagnosticOffersMetadataReplacement(t *testing.T) {
	source := "FUNCTION Main()\nUserCreate();\nEND"
	uri := protocol.DocumentUri("file:///workspace/Main.ci")
	server := NewServer()
	var published protocol.PublishDiagnosticsParams
	ctx := &glsp.Context{Notify: func(method string, params any) {
		if method == protocol.ServerTextDocumentPublishDiagnostics {
			published = params.(protocol.PublishDiagnosticsParams)
		}
	}}
	if err := server.didOpen(ctx, &protocol.DidOpenTextDocumentParams{
		TextDocument: protocol.TextDocumentItem{URI: uri, Version: 1, Text: source},
	}); err != nil {
		t.Fatal(err)
	}
	if len(published.Diagnostics) != 1 ||
		published.Diagnostics[0].Code == nil ||
		published.Diagnostics[0].Code.Value != "cicode.call.obsolete-built-in" {
		t.Fatalf("did not publish obsolete-built-in diagnostic: %#v", published.Diagnostics)
	}
	actions, err := server.codeActions(nil, &protocol.CodeActionParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
		Range:        published.Diagnostics[0].Range,
		Context:      protocol.CodeActionContext{Diagnostics: published.Diagnostics},
	})
	if err != nil {
		t.Fatal(err)
	}
	quickFixes := actions.([]protocol.CodeAction)
	if len(quickFixes) != 1 || quickFixes[0].Edit == nil ||
		quickFixes[0].Edit.Changes[uri][0].NewText != "UserCreateByRole" {
		t.Fatalf("got %#v, want a metadata-backed replacement quick fix", actions)
	}
}

func TestNavigationAcrossDocuments(t *testing.T) {
	server := NewServer()
	declarationURI := "file:///workspace/Library.ci"
	callerURI := "file:///workspace/Main.ci"
	server.setDocument(declarationURI, "FUNCTION RunTask()\nEND", 1, true)
	server.setDocument(callerURI, "FUNCTION Main()\nrUnTaSk();\nEND", 1, true)

	symbols, err := server.documentSymbols(nil, &protocol.DocumentSymbolParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: declarationURI},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(symbols.([]protocol.DocumentSymbol)); got != 1 {
		t.Fatalf("got %d document symbols, want 1", got)
	}

	callOffset := len("FUNCTION Main()\n")
	line, character := cicode.PositionAt("FUNCTION Main()\nRunTask();\nEND", callOffset)
	definition, err := server.definition(nil, &protocol.DefinitionParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: callerURI},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
	})
	if err != nil {
		t.Fatal(err)
	}
	location, ok := definition.(protocol.Location)
	if !ok || location.URI != declarationURI {
		t.Fatalf("got definition %#v, want location in %s", definition, declarationURI)
	}

	references, err := server.references(nil, &protocol.ReferenceParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: declarationURI},
		Position:     location.Range.Start,
		Context:      protocol.ReferenceContext{IncludeDeclaration: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(references) != 2 {
		t.Fatalf("got %d references, want declaration and call: %#v", len(references), references)
	}
}

func TestLocalReferencesStayWithinFunction(t *testing.T) {
	server := NewServer()
	uri := "file:///workspace/Locals.ci"
	source := "FUNCTION One()\nINT value;\nvalue = 1;\nEND\nFUNCTION Two()\nINT value;\nvalue = 2;\nEND"
	server.setDocument(uri, source, 1, true)
	firstDeclaration := len("FUNCTION One()\nINT ")
	line, character := cicode.PositionAt(source, firstDeclaration)
	references, err := server.references(nil, &protocol.ReferenceParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
		Context:      protocol.ReferenceContext{IncludeDeclaration: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(references) != 2 {
		t.Fatalf("got %d references for local value, want 2: %#v", len(references), references)
	}
}

func TestRenameAcrossDocumentsUsesCaseInsensitiveGlobalResolution(t *testing.T) {
	server := NewServer()
	declarationURI := protocol.DocumentUri("file:///workspace/Library.ci")
	callerURI := protocol.DocumentUri("file:///workspace/Main.ci")
	shadowURI := protocol.DocumentUri("file:///workspace/Shadow.ci")
	server.setDocument(string(declarationURI), "FUNCTION RunTask()\nEND", 1, true)
	server.setDocument(string(callerURI), "FUNCTION Main()\nrUnTaSk();\nEND", 1, true)
	server.setDocument(string(shadowURI), "FUNCTION Shadow()\nINT RunTask;\nRunTask = 1;\nEND", 1, true)

	source := server.getDocument(string(callerURI)).text
	offset := strings.Index(source, "rUnTaSk")
	line, character := cicode.PositionAt(source, offset)
	edit, err := server.rename(nil, &protocol.RenameParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: callerURI},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
		NewName:      "ExecuteTask",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(edit.Changes) != 2 || len(edit.Changes[declarationURI]) != 1 || len(edit.Changes[callerURI]) != 1 {
		t.Fatalf("rename produced edits beyond the declaration and resolved call: %#v", edit.Changes)
	}
	if _, changed := edit.Changes[shadowURI]; changed {
		t.Fatalf("rename changed a same-spelled local symbol: %#v", edit.Changes[shadowURI])
	}
	if got := edit.Changes[callerURI][0].Range.Start; got != (protocol.Position{Line: 1, Character: 0}) {
		t.Fatalf("case-variant call edit starts at %#v", got)
	}
}

func TestRenameLocalStaysWithinItsFunction(t *testing.T) {
	server := NewServer()
	uri := protocol.DocumentUri("file:///workspace/Locals.ci")
	source := "FUNCTION First()\nINT value;\nvalue = 1;\nEND\nFUNCTION Second()\nINT value;\nvalue = 2;\nEND"
	server.setDocument(string(uri), source, 1, true)
	offset := strings.Index(source, "value;")
	line, character := cicode.PositionAt(source, offset)
	edit, err := server.rename(nil, &protocol.RenameParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
		NewName:      "renamedValue",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(edit.Changes) != 1 || len(edit.Changes[uri]) != 2 {
		t.Fatalf("local rename should affect only the declaration and use in First: %#v", edit.Changes)
	}
	for _, textEdit := range edit.Changes[uri] {
		if textEdit.Range.Start.Line >= 4 {
			t.Errorf("local rename edited another function at %#v", textEdit.Range)
		}
	}
}

func TestRenameRejectsAmbiguousInvalidAndCollidingTargets(t *testing.T) {
	tests := []struct {
		name       string
		documents  map[string]string
		targetURI  string
		targetText string
		newName    string
	}{
		{
			name: "ambiguous declaration",
			documents: map[string]string{
				"file:///workspace/One.ci": "FUNCTION RunTask()\nEND",
				"file:///workspace/Two.ci": "FUNCTION RunTask()\nEND",
			},
			targetURI:  "file:///workspace/One.ci",
			targetText: "FUNCTION RunTask",
			newName:    "ExecuteTask",
		},
		{
			name: "reserved identifier",
			documents: map[string]string{
				"file:///workspace/Main.ci": "FUNCTION RunTask()\nEND",
			},
			targetURI:  "file:///workspace/Main.ci",
			targetText: "RunTask",
			newName:    "IF",
		},
		{
			name: "invalid identifier",
			documents: map[string]string{
				"file:///workspace/Main.ci": "FUNCTION RunTask()\nEND",
			},
			targetURI:  "file:///workspace/Main.ci",
			targetText: "RunTask",
			newName:    "new-name",
		},
		{
			name: "unresolved reference",
			documents: map[string]string{
				"file:///workspace/Main.ci": "FUNCTION Main()\nMissing();\nEND",
			},
			targetURI:  "file:///workspace/Main.ci",
			targetText: "Missing",
			newName:    "Resolved",
		},
		{
			name: "existing global declaration",
			documents: map[string]string{
				"file:///workspace/Main.ci": "FUNCTION RunTask()\nEND\nFUNCTION ExecuteTask()\nEND",
			},
			targetURI:  "file:///workspace/Main.ci",
			targetText: "RunTask",
			newName:    "ExecuteTask",
		},
		{
			name: "local collides with global declaration",
			documents: map[string]string{
				"file:///workspace/Main.ci": "FUNCTION ExecuteTask()\nEND\nFUNCTION Main()\nINT value;\nvalue = 1;\nEND",
			},
			targetURI:  "file:///workspace/Main.ci",
			targetText: "value;",
			newName:    "ExecuteTask",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := NewServer()
			for uri, source := range test.documents {
				server.setDocument(uri, source, 1, true)
			}
			source := server.getDocument(test.targetURI).text
			offset := strings.Index(source, test.targetText) + len("FUNCTION ")
			if test.targetText != "FUNCTION RunTask" {
				offset = strings.Index(source, test.targetText)
			}
			line, character := cicode.PositionAt(source, offset)
			_, err := server.rename(nil, &protocol.RenameParams{
				TextDocument: protocol.TextDocumentIdentifier{URI: protocol.DocumentUri(test.targetURI)},
				Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
				NewName:      test.newName,
			})
			if err == nil {
				t.Fatal("rename succeeded for a rejected target")
			}
		})
	}
}

func TestInitializeAdvertisesRenameAndCodeActions(t *testing.T) {
	server := NewServer()
	result, err := server.initialize(nil, &protocol.InitializeParams{})
	if err != nil {
		t.Fatal(err)
	}
	capabilities := result.(protocol.InitializeResult).Capabilities
	if capabilities.RenameProvider == nil {
		t.Fatal("rename capability was not advertised")
	}
	codeActionOptions, ok := capabilities.CodeActionProvider.(*protocol.CodeActionOptions)
	if !ok || len(codeActionOptions.CodeActionKinds) != 1 ||
		codeActionOptions.CodeActionKinds[0] != protocol.CodeActionKindQuickFix {
		t.Fatalf("unexpected code-action capability: %#v", capabilities.CodeActionProvider)
	}
	handler := server.Handler()
	if handler.TextDocumentRename == nil || handler.TextDocumentCodeAction == nil {
		t.Fatal("advertised refactoring capability has no registered handler")
	}
	if capabilities.DocumentFormattingProvider != true || handler.TextDocumentFormatting == nil {
		t.Fatal("document formatting capability has no registered handler")
	}
	semanticOptions, ok := capabilities.SemanticTokensProvider.(*protocol.SemanticTokensOptions)
	if !ok || semanticOptions.Full != true ||
		strings.Join(semanticOptions.Legend.TokenTypes, ",") != strings.Join(semanticTokenTypes, ",") {
		t.Fatalf("unexpected semantic-token capability: %#v", capabilities.SemanticTokensProvider)
	}
	if handler.TextDocumentSemanticTokensFull == nil {
		t.Fatal("advertised semantic-token capability has no registered handler")
	}
	if capabilities.CodeLensProvider == nil || capabilities.FoldingRangeProvider != true ||
		capabilities.ExecuteCommandProvider == nil ||
		handler.TextDocumentCodeLens == nil || handler.TextDocumentFoldingRange == nil ||
		handler.WorkspaceExecuteCommand == nil {
		t.Fatal("productivity capabilities are incomplete")
	}
}

func TestCodeActionRemovesOnlyValidatedUnmatchedClosingDelimiter(t *testing.T) {
	source := "FUNCTION Main()\nCall(); )\nEND"
	uri := protocol.DocumentUri("file:///workspace/Main.ci")
	server := NewServer()
	var published protocol.PublishDiagnosticsParams
	ctx := &glsp.Context{Notify: func(method string, params any) {
		if method == protocol.ServerTextDocumentPublishDiagnostics {
			published = params.(protocol.PublishDiagnosticsParams)
		}
	}}
	if err := server.didOpen(ctx, &protocol.DidOpenTextDocumentParams{
		TextDocument: protocol.TextDocumentItem{URI: uri, Version: 1, Text: source},
	}); err != nil {
		t.Fatal(err)
	}
	if len(published.Diagnostics) != 1 || published.Diagnostics[0].Code == nil ||
		published.Diagnostics[0].Code.Value != "cicode.syntax.unmatched-closing-delimiter" {
		t.Fatalf("open did not publish the expected stable unmatched-delimiter diagnostic: %#v", published.Diagnostics)
	}
	actions, err := server.codeActions(nil, &protocol.CodeActionParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
		Range:        published.Diagnostics[0].Range,
		Context:      protocol.CodeActionContext{Diagnostics: published.Diagnostics},
	})
	if err != nil {
		t.Fatal(err)
	}
	quickFixes := actions.([]protocol.CodeAction)
	if len(quickFixes) != 1 || quickFixes[0].Edit == nil {
		t.Fatalf("got %#v, want one quick fix with an edit", actions)
	}
	edits := quickFixes[0].Edit.Changes[uri]
	if len(edits) != 1 || edits[0].NewText != "" {
		t.Fatalf("unexpected quick-fix edit: %#v", edits)
	}
	start := cicode.OffsetAt(source, int(edits[0].Range.Start.Line), int(edits[0].Range.Start.Character))
	end := cicode.OffsetAt(source, int(edits[0].Range.End.Line), int(edits[0].Range.End.Character))
	result := source[:start] + edits[0].NewText + source[end:]
	if result != "FUNCTION Main()\nCall(); \nEND" {
		t.Fatalf("quick fix produced %q", result)
	}
	if diagnostics := cicode.Validate(result); len(diagnostics) != 0 {
		t.Fatalf("quick-fix result still has diagnostics: %#v", diagnostics)
	}
}

func TestCodeActionClosesOnlyASoleTrailingUnclosedDelimiter(t *testing.T) {
	server := NewServer()
	uri := protocol.DocumentUri("file:///workspace/Incomplete.ci")
	source := "Call("
	var published protocol.PublishDiagnosticsParams
	ctx := &glsp.Context{Notify: func(method string, params any) {
		if method == protocol.ServerTextDocumentPublishDiagnostics {
			published = params.(protocol.PublishDiagnosticsParams)
		}
	}}
	if err := server.didOpen(ctx, &protocol.DidOpenTextDocumentParams{
		TextDocument: protocol.TextDocumentItem{URI: uri, Version: 1, Text: source},
	}); err != nil {
		t.Fatal(err)
	}
	if len(published.Diagnostics) != 1 || published.Diagnostics[0].Code == nil ||
		published.Diagnostics[0].Code.Value != "cicode.syntax.unclosed-delimiter" {
		t.Fatalf("unexpected unclosed-delimiter diagnostics: %#v", published.Diagnostics)
	}
	actions, err := server.codeActions(nil, &protocol.CodeActionParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
		Context:      protocol.CodeActionContext{Diagnostics: published.Diagnostics},
	})
	if err != nil {
		t.Fatal(err)
	}
	quickFixes := actions.([]protocol.CodeAction)
	if len(quickFixes) != 1 || quickFixes[0].Edit == nil ||
		quickFixes[0].Title != "Insert matching closing delimiter `)`" {
		t.Fatalf("got %#v, want one matching-delimiter fix", actions)
	}
	edit := quickFixes[0].Edit.Changes[uri][0]
	start := cicode.OffsetAt(source, int(edit.Range.Start.Line), int(edit.Range.Start.Character))
	end := cicode.OffsetAt(source, int(edit.Range.End.Line), int(edit.Range.End.Character))
	result := source[:start] + edit.NewText + source[end:]
	if result != "Call()" || len(cicode.Validate(result)) != 0 {
		t.Fatalf("fix produced invalid source %q", result)
	}
	staleDiagnostics := published.Diagnostics

	for _, unsafeSource := range []string{"Call([", "Call([)"} {
		server.setDocument(string(uri), unsafeSource, 2, true)
		diagnostics := cicode.Validate(unsafeSource)
		protocolDiagnostics := make([]protocol.Diagnostic, 0)
		for _, diagnostic := range diagnostics {
			protocolDiagnostics = append(protocolDiagnostics, protocolDiagnostic(unsafeSource, diagnostic))
		}
		actions, err := server.codeActions(nil, &protocol.CodeActionParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: uri},
			Context:      protocol.CodeActionContext{Diagnostics: protocolDiagnostics},
		})
		if err != nil {
			t.Fatal(err)
		}
		if got := actions.([]protocol.CodeAction); len(got) != 0 {
			t.Fatalf("offered a delimiter fix for unsafe source %q: %#v", unsafeSource, got)
		}
	}

	if err := server.didChange(ctx, &protocol.DidChangeTextDocumentParams{
		TextDocument:   protocol.VersionedTextDocumentIdentifier{URI: uri, Version: 3},
		ContentChanges: []any{protocol.TextDocumentContentChangeEventWhole{Text: "Call()"}},
	}); err != nil {
		t.Fatal(err)
	}
	actions, err = server.codeActions(nil, &protocol.CodeActionParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
		Context:      protocol.CodeActionContext{Diagnostics: staleDiagnostics},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := actions.([]protocol.CodeAction); len(got) != 0 {
		t.Fatalf("offered a fix for a stale diagnostic: %#v", got)
	}
}

func TestDocumentFormattingReturnsMinimalEquivalentLSPEdit(t *testing.T) {
	server := NewServer()
	uri := protocol.DocumentUri("file:///workspace/Format.ci")
	source := "FUNCTION Main()\r\nSTRING value=\"pump 🦄\";\r\nEND"
	server.setDocument(string(uri), source, 1, true)
	edits, err := server.formatting(nil, &protocol.DocumentFormattingParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
	})
	if err != nil {
		t.Fatal(err)
	}
	formatted := cicode.Format(source)
	if len(edits) != 1 {
		t.Fatalf("got %d edits, want one minimal edit", len(edits))
	}
	start := cicode.OffsetAt(source, int(edits[0].Range.Start.Line), int(edits[0].Range.Start.Character))
	end := cicode.OffsetAt(source, int(edits[0].Range.End.Line), int(edits[0].Range.End.Character))
	result := source[:start] + edits[0].NewText + source[end:]
	if result != formatted {
		t.Fatalf("formatting edit produced %q, want %q", result, formatted)
	}
	expectedStartLine, expectedStartCharacter := cicode.PositionAt(source, start)
	expectedEndLine, expectedEndCharacter := cicode.PositionAt(source, end)
	if int(edits[0].Range.Start.Line) != expectedStartLine ||
		int(edits[0].Range.Start.Character) != expectedStartCharacter ||
		int(edits[0].Range.End.Line) != expectedEndLine ||
		int(edits[0].Range.End.Character) != expectedEndCharacter {
		t.Fatalf("formatting edit has incorrect UTF-16 ranges: %#v", edits[0].Range)
	}

	server.setDocument(string(uri), formatted, 2, true)
	edits, err = server.formatting(nil, &protocol.DocumentFormattingParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(edits) != 0 {
		t.Fatalf("idempotent formatting returned edits: %#v", edits)
	}
}

func TestDocumentHighlightsStayWithinLocalScope(t *testing.T) {
	server := NewServer()
	uri := "file:///workspace/Locals.ci"
	source := "FUNCTION First()\nINT value;\nvalue = VALUE + 1;\nEND\nFUNCTION Second()\nINT value;\nvalue = 2;\nEND"
	server.setDocument(uri, source, 1, true)
	offset := strings.Index(source, "value;")
	line, character := cicode.PositionAt(source, offset)
	highlights, err := server.documentHighlights(nil, &protocol.DocumentHighlightParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(highlights) != 3 {
		t.Fatalf("got %d highlights, want declaration and two references: %#v", len(highlights), highlights)
	}
	wantStarts := []protocol.Position{{Line: 1, Character: 4}, {Line: 2, Character: 0}, {Line: 2, Character: 8}}
	for index, highlight := range highlights {
		if highlight.Range.Start != wantStarts[index] {
			t.Errorf("highlight %d starts at %#v, want %#v", index, highlight.Range.Start, wantStarts[index])
		}
		if highlight.Kind == nil || *highlight.Kind != protocol.DocumentHighlightKindText {
			t.Errorf("highlight %d has unexpected kind %#v", index, highlight.Kind)
		}
	}
}

func TestDocumentHighlightsResolveFunctionsAndIgnoreUnknownNames(t *testing.T) {
	server := NewServer()
	uri := "file:///workspace/Main.ci"
	source := "FUNCTION RunTask()\nEND\nFUNCTION Main()\nRunTask();\nmissing();\nEND"
	server.setDocument(uri, source, 1, true)
	for _, test := range []struct {
		needle string
		want   int
	}{
		{needle: "RunTask();", want: 2},
		{needle: "missing();", want: 0},
	} {
		offset := strings.Index(source, test.needle)
		line, character := cicode.PositionAt(source, offset)
		highlights, err := server.documentHighlights(nil, &protocol.DocumentHighlightParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: uri},
			Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(highlights) != test.want {
			t.Errorf("%s: got %d highlights, want %d: %#v", test.needle, len(highlights), test.want, highlights)
		}
	}
}

func TestURIConversionForWindowsPaths(t *testing.T) {
	uri := pathToURI(`C:\Projects\Plant\Main.ci`)
	path, ok := uriToPath(uri)
	if !ok || path != `C:\Projects\Plant\Main.ci` {
		t.Fatalf("round trip got (%q, %v), want Windows path", path, ok)
	}
}

func TestInitializeIndexesCicodeFiles(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "Indexed.ci")
	if err := os.WriteFile(path, []byte("FUNCTION Indexed()\nEND"), 0o600); err != nil {
		t.Fatal(err)
	}
	rootURI := pathToURI(root)
	server := NewServer()
	if _, err := server.initialize(nil, &protocol.InitializeParams{RootURI: &rootURI}); err != nil {
		t.Fatal(err)
	}

	symbols, err := server.documentSymbols(nil, &protocol.DocumentSymbolParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: pathToURI(path)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(symbols.([]protocol.DocumentSymbol)); got != 1 {
		t.Fatalf("got %d indexed symbols, want 1", got)
	}
}

func TestInitializeRegistersWorkspaceFileAndFolderChanges(t *testing.T) {
	root := t.TempDir()
	rootURI := pathToURI(root)
	var clientCapabilities protocol.ClientCapabilities
	if err := json.Unmarshal([]byte(`{"workspace":{"didChangeWatchedFiles":{"dynamicRegistration":true},"workspaceFolders":true}}`), &clientCapabilities); err != nil {
		t.Fatal(err)
	}
	if clientCapabilities.Workspace.DidChangeWatchedFiles.DynamicRegistration == nil ||
		!*clientCapabilities.Workspace.DidChangeWatchedFiles.DynamicRegistration ||
		clientCapabilities.Workspace.WorkspaceFolders == nil ||
		!*clientCapabilities.Workspace.WorkspaceFolders {
		t.Fatal("test client capabilities did not deserialize")
	}
	server := NewServer()
	result, err := server.initialize(nil, &protocol.InitializeParams{
		RootURI:      &rootURI,
		Capabilities: clientCapabilities,
	})
	if err != nil {
		t.Fatal(err)
	}
	capabilities := result.(protocol.InitializeResult).Capabilities
	if capabilities.Workspace == nil || capabilities.Workspace.WorkspaceFolders == nil ||
		capabilities.Workspace.WorkspaceFolders.ChangeNotifications == nil {
		t.Fatalf("workspace-folder changes were not advertised: %#v", capabilities.Workspace)
	}

	var called bool
	ctx := &glsp.Context{Call: func(method string, params any, _ any) {
		called = true
		if method != protocol.ServerClientRegisterCapability {
			t.Errorf("registered using method %q", method)
		}
		registration := params.(protocol.RegistrationParams).Registrations[0]
		if registration.Method != string(protocol.MethodWorkspaceDidChangeWatchedFiles) {
			t.Errorf("registered for method %q", registration.Method)
		}
		options := registration.RegisterOptions.(protocol.DidChangeWatchedFilesRegistrationOptions)
		if len(options.Watchers) != 1 || options.Watchers[0].GlobPattern != "**/*.{ci,CI,Ci,cI,DBF,DbF,DBf,Dbf,dBF,dBf,dbF,dbf}" {
			t.Errorf("unexpected Cicode file watchers: %#v", options.Watchers)
		}
	}}
	if err := server.initialized(ctx, &protocol.InitializedParams{}); err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("server did not register Cicode workspace file watchers")
	}
}

func TestWorkspaceWatchedFilesRefreshIndexAndPreserveOpenDocuments(t *testing.T) {
	root := t.TempDir()
	rootURI := pathToURI(root)
	server := NewServer()
	if _, err := server.initialize(nil, &protocol.InitializeParams{RootURI: &rootURI}); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(root, "Fresh.ci")
	uri := pathToURI(path)
	if err := os.WriteFile(path, []byte("FUNCTION FirstVersion()\nEND"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := server.didChangeWatchedFiles(nil, &protocol.DidChangeWatchedFilesParams{
		Changes: []protocol.FileEvent{{URI: uri, Type: protocol.FileChangeTypeCreated}},
	}); err != nil {
		t.Fatal(err)
	}
	if document := server.getDocument(uri); document == nil || !strings.Contains(document.text, "FirstVersion") {
		t.Fatalf("created file was not indexed: %#v", document)
	}

	if err := os.WriteFile(path, []byte("FUNCTION SecondVersion()\nEND"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := server.didChangeWatchedFiles(nil, &protocol.DidChangeWatchedFilesParams{
		Changes: []protocol.FileEvent{{URI: uri, Type: protocol.FileChangeTypeChanged}},
	}); err != nil {
		t.Fatal(err)
	}
	if document := server.getDocument(uri); document == nil || !strings.Contains(document.text, "SecondVersion") {
		t.Fatalf("changed file was not refreshed: %#v", document)
	}

	if err := server.didOpen(nil, &protocol.DidOpenTextDocumentParams{
		TextDocument: protocol.TextDocumentItem{URI: uri, Version: 1, Text: "FUNCTION UnsavedVersion()\nEND"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("FUNCTION ThirdVersion()\nEND"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := server.didChangeWatchedFiles(nil, &protocol.DidChangeWatchedFilesParams{
		Changes: []protocol.FileEvent{{URI: uri, Type: protocol.FileChangeTypeChanged}},
	}); err != nil {
		t.Fatal(err)
	}
	if document := server.getDocument(uri); document == nil || !strings.Contains(document.text, "UnsavedVersion") {
		t.Fatalf("disk refresh overwrote the open document: %#v", document)
	}
	if err := server.didClose(nil, &protocol.DidCloseTextDocumentParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
	}); err != nil {
		t.Fatal(err)
	}
	if document := server.getDocument(uri); document == nil || !strings.Contains(document.text, "ThirdVersion") {
		t.Fatalf("closing the document did not restore disk contents: %#v", document)
	}
	if err := server.didOpen(nil, &protocol.DidOpenTextDocumentParams{
		TextDocument: protocol.TextDocumentItem{URI: uri, Version: 2, Text: "FUNCTION ReopenedBuffer()\nEND"},
	}); err != nil {
		t.Fatal(err)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := server.didChangeWatchedFiles(nil, &protocol.DidChangeWatchedFilesParams{
		Changes: []protocol.FileEvent{{URI: uri, Type: protocol.FileChangeTypeDeleted}},
	}); err != nil {
		t.Fatal(err)
	}
	if document := server.getDocument(uri); document == nil || !document.open || !strings.Contains(document.text, "ReopenedBuffer") {
		t.Fatalf("deleting an open file removed its buffer: %#v", document)
	}
	if err := server.didClose(nil, &protocol.DidCloseTextDocumentParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
	}); err != nil {
		t.Fatal(err)
	}
	if document := server.getDocument(uri); document != nil {
		t.Fatalf("deleted closed file remained indexed: %#v", document)
	}
}

func TestWorkspaceFolderRemovalKeepsOverlappingRootAndOpenDocuments(t *testing.T) {
	root := t.TempDir()
	nested := filepath.Join(root, "Nested")
	if err := os.Mkdir(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(nested, "Library.ci")
	if err := os.WriteFile(path, []byte("FUNCTION Shared()\nEND"), 0o600); err != nil {
		t.Fatal(err)
	}
	rootURI := pathToURI(root)
	nestedURI := pathToURI(nested)
	server := NewServer()
	if _, err := server.initialize(nil, &protocol.InitializeParams{
		WorkspaceFolders: []protocol.WorkspaceFolder{
			{URI: rootURI, Name: "root"},
			{URI: nestedURI, Name: "nested"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	uri := pathToURI(path)
	if err := server.didChangeWorkspaceFolders(nil, &protocol.DidChangeWorkspaceFoldersParams{
		Event: protocol.WorkspaceFoldersChangeEvent{
			Removed: []protocol.WorkspaceFolder{{URI: nestedURI}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if server.getDocument(uri) == nil {
		t.Fatal("removing one overlapping root discarded a still-indexed file")
	}
	extraRoot := t.TempDir()
	extraPath := filepath.Join(extraRoot, "Added.ci")
	if err := os.WriteFile(extraPath, []byte("FUNCTION AddedFolderSymbol()\nEND"), 0o600); err != nil {
		t.Fatal(err)
	}
	extraURI := pathToURI(extraRoot)
	extraFileURI := pathToURI(extraPath)
	if err := server.didChangeWorkspaceFolders(nil, &protocol.DidChangeWorkspaceFoldersParams{
		Event: protocol.WorkspaceFoldersChangeEvent{
			Added: []protocol.WorkspaceFolder{{URI: extraURI, Name: "extra"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if server.getDocument(extraFileURI) == nil {
		t.Fatal("added workspace folder was not indexed")
	}
	if err := server.didChangeWorkspaceFolders(nil, &protocol.DidChangeWorkspaceFoldersParams{
		Event: protocol.WorkspaceFoldersChangeEvent{
			Removed: []protocol.WorkspaceFolder{{URI: extraURI, Name: "extra"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if server.getDocument(extraFileURI) != nil {
		t.Fatal("removed workspace folder remained indexed")
	}
	if err := server.didOpen(nil, &protocol.DidOpenTextDocumentParams{
		TextDocument: protocol.TextDocumentItem{URI: uri, Version: 1, Text: "FUNCTION OpenBuffer()\nEND"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := server.didChangeWorkspaceFolders(nil, &protocol.DidChangeWorkspaceFoldersParams{
		Event: protocol.WorkspaceFoldersChangeEvent{
			Removed: []protocol.WorkspaceFolder{{URI: rootURI}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if document := server.getDocument(uri); document == nil || !document.open {
		t.Fatalf("removing all roots discarded an open document: %#v", document)
	}
}

func TestWorkspaceIndexErrorsAreReported(t *testing.T) {
	root := filepath.Join(t.TempDir(), "missing")
	rootURI := pathToURI(root)
	var logged bool
	ctx := &glsp.Context{Notify: func(method string, params any) {
		if method == protocol.ServerWindowLogMessage {
			logged = true
			message := params.(protocol.LogMessageParams)
			if message.Type != protocol.MessageTypeWarning || !strings.Contains(message.Message, "workspace indexing") {
				t.Errorf("unexpected index warning: %#v", message)
			}
		}
	}}
	if _, err := NewServer().initialize(ctx, &protocol.InitializeParams{RootURI: &rootURI}); err != nil {
		t.Fatal(err)
	}
	if !logged {
		t.Fatal("workspace indexing error was silently ignored")
	}
}

func TestWorkspaceIndexSkipsExcludedDirectoriesAndHandlesLargeWorkspace(t *testing.T) {
	root := t.TempDir()
	for _, directory := range []string{"normal", ".hidden", "bin", "OBJ"} {
		path := filepath.Join(root, directory)
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "Symbol.ci"), []byte("FUNCTION "+directory+"Symbol()\nEND"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for index := range 300 {
		name := filepath.Join(root, "Generated"+strconv.Itoa(index)+".ci")
		source := "FUNCTION Function" + strconv.Itoa(index) + "()\nEND"
		if err := os.WriteFile(name, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	rootURI := pathToURI(root)
	server := NewServer()
	if _, err := server.initialize(nil, &protocol.InitializeParams{RootURI: &rootURI}); err != nil {
		t.Fatal(err)
	}
	if got, want := len(server.allDocuments()), 301; got != want {
		t.Fatalf("indexed %d documents, want %d (300 files plus normal directory)", got, want)
	}
	if server.getDocument(pathToURI(filepath.Join(root, ".hidden", "Symbol.ci"))) != nil ||
		server.getDocument(pathToURI(filepath.Join(root, "bin", "Symbol.ci"))) != nil ||
		server.getDocument(pathToURI(filepath.Join(root, "OBJ", "Symbol.ci"))) != nil {
		t.Fatal("indexing included an excluded directory")
	}
}

func TestDefinitionDoesNotChooseAmongDuplicateCaseInsensitiveSymbols(t *testing.T) {
	server := NewServer()
	server.setDocument("file:///workspace/One.ci", "FUNCTION RunTask()\nEND", 1, false)
	server.setDocument("file:///workspace/Two.ci", "FUNCTION RUNTASK()\nEND", 1, false)
	uri := "file:///workspace/Main.ci"
	source := "FUNCTION Main()\nRunTask();\nEND"
	server.setDocument(uri, source, 1, true)
	offset := strings.Index(source, "RunTask")
	line, character := cicode.PositionAt(source, offset)
	definition, err := server.definition(nil, &protocol.DefinitionParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if definition != nil {
		t.Fatalf("ambiguous symbol resolved to an arbitrary definition: %#v", definition)
	}
}

func TestWorkspaceSymbolsSearchIndexedGlobalSymbols(t *testing.T) {
	server := NewServer()
	libraryURI := "file:///workspace/Library.ci"
	mainURI := "file:///workspace/Main.ci"
	server.setDocument(libraryURI, "FUNCTION ReadTemperature()\nEND\nINT GlobalCounter;", 1, false)
	server.setDocument(mainURI, "FUNCTION Main()\nINT localValue;\nReadTemperature();\nEND", 1, true)

	filtered, err := server.workspaceSymbols(nil, &protocol.WorkspaceSymbolParams{Query: "tEmPeRaTuRe"})
	if err != nil {
		t.Fatal(err)
	}
	if len(filtered) != 1 || filtered[0].Name != "ReadTemperature" {
		t.Fatalf("unexpected filtered workspace symbols: %#v", filtered)
	}
	if filtered[0].Kind != protocol.SymbolKindFunction || filtered[0].Location.URI != libraryURI {
		t.Fatalf("unexpected function symbol metadata: %#v", filtered[0])
	}
	if filtered[0].Location.Range.Start != (protocol.Position{Line: 0, Character: 9}) {
		t.Fatalf("unexpected function location: %#v", filtered[0].Location)
	}

	all, err := server.workspaceSymbols(nil, &protocol.WorkspaceSymbolParams{})
	if err != nil {
		t.Fatal(err)
	}
	wantNames := []string{"ReadTemperature", "GlobalCounter", "Main"}
	if len(all) != len(wantNames) {
		t.Fatalf("got %d workspace symbols, want %d: %#v", len(all), len(wantNames), all)
	}
	for index, want := range wantNames {
		if all[index].Name != want {
			t.Errorf("workspace symbol %d is %q, want %q", index, all[index].Name, want)
		}
	}
}

func TestCompletionFiltersVisibleSymbolsAndReplacesIdentifier(t *testing.T) {
	server := NewServer()
	server.setDocument("file:///workspace/Library.ci", "FUNCTION ReadTemperature()\nEND", 1, false)
	uri := "file:///workspace/Main.ci"
	source := "FUNCTION Main()\nINT localValue;\nReaSuffix\nEND\nFUNCTION Other()\nINT remoteLocal;\nEND"
	server.setDocument(uri, source, 1, true)
	offset := len("FUNCTION Main()\nINT localValue;\n") + len("Rea")
	line, character := cicode.PositionAt(source, offset)
	value, err := server.completion(nil, &protocol.CompletionParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
	})
	if err != nil {
		t.Fatal(err)
	}
	result := value.(protocol.CompletionList)
	var readTemperature *protocol.CompletionItem
	for index := range result.Items {
		if result.Items[index].Label == "ReadTemperature" {
			readTemperature = &result.Items[index]
			break
		}
	}
	if readTemperature == nil {
		t.Fatalf("ReadTemperature missing from completion items: %#v", result.Items)
	}
	edit := readTemperature.TextEdit.(protocol.TextEdit)
	if edit.NewText != "ReadTemperature()" || edit.Range.Start.Character != 0 || edit.Range.End.Character != 9 {
		t.Fatalf("unexpected completion edit: %#v", edit)
	}
	if readTemperature.InsertTextFormat == nil || *readTemperature.InsertTextFormat != protocol.InsertTextFormatSnippet {
		t.Fatalf("project function with a complete signature did not use a snippet: %#v", readTemperature)
	}

	localOffset := len("FUNCTION Main()\n") + len("INT ") + len("local")
	line, character = cicode.PositionAt(source, localOffset)
	value, err = server.completion(nil, &protocol.CompletionParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
	})
	if err != nil {
		t.Fatal(err)
	}
	result = value.(protocol.CompletionList)
	if len(result.Items) != 1 || result.Items[0].Label != "localValue" {
		t.Fatalf("local completion leaked or was missing: %#v", result.Items)
	}
}

func TestCompletionRanksProjectSymbolsAndFiltersTypesByContext(t *testing.T) {
	server := NewServer()
	uri := "file:///workspace/Main.ci"
	server.setDocument("file:///workspace/Library.ci", "FUNCTION AccControl(INT value)\nEND", 1, false)
	server.setDocument(uri, "FUNCTION Main()\n\nEND", 1, true)
	value, err := server.completion(nil, &protocol.CompletionParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
		Position:     protocol.Position{Line: 1, Character: 0},
	})
	if err != nil {
		t.Fatal(err)
	}
	result := value.(protocol.CompletionList)
	var accControl *protocol.CompletionItem
	foundType := false
	for index := range result.Items {
		if result.Items[index].Label == "AccControl" {
			accControl = &result.Items[index]
		}
		if result.Items[index].Label == "INT" {
			foundType = true
		}
	}
	if accControl == nil || accControl.Detail == nil || *accControl.Detail != "Cicode function" {
		t.Fatalf("project function did not take precedence over standard-function duplicates: %#v", accControl)
	}
	if !foundType {
		t.Fatal("type completion missing at a declaration position")
	}

	expression := "FUNCTION Main()\nINT value;\nvalue = \nEND"
	server.setDocument(uri, expression, 2, true)
	value, err = server.completion(nil, &protocol.CompletionParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
		Position:     protocol.Position{Line: 2, Character: 8},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range value.(protocol.CompletionList).Items {
		if item.Label == "INT" {
			t.Fatal("type completion leaked into an expression context")
		}
	}
}

func TestCompletionDoesNotInsertDuplicateCallParentheses(t *testing.T) {
	server := NewServer()
	uri := "file:///workspace/Main.ci"
	source := "FUNCTION Main()\nReadTemp()\nEND\nFUNCTION ReadTemperature(INT value)\nEND"
	server.setDocument(uri, source, 1, true)
	offset := strings.Index(source, "ReadTemp") + len("ReadTemp")
	line, character := cicode.PositionAt(source, offset)
	value, err := server.completion(nil, &protocol.CompletionParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range value.(protocol.CompletionList).Items {
		if item.Label == "ReadTemperature" {
			edit := item.TextEdit.(protocol.TextEdit)
			if edit.NewText != item.Label {
				t.Fatalf("completion duplicated existing call parentheses: %#v", edit)
			}
			return
		}
	}
	t.Fatal("project function missing from completion")
}

func TestCompletionIsEmptyInsideComment(t *testing.T) {
	server := NewServer()
	uri := "file:///workspace/Main.ci"
	source := "FUNCTION Main()\n! FUN\nEND"
	server.setDocument(uri, source, 1, true)
	value, err := server.completion(nil, &protocol.CompletionParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
		Position:     protocol.Position{Line: 1, Character: 5},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(value.(protocol.CompletionList).Items); got != 0 {
		t.Fatalf("got %d suggestions in a comment, want none", got)
	}
}

func TestStandardFunctionCompletionIncludesOfficialReference(t *testing.T) {
	server := NewServer()
	uri := "file:///workspace/Main.ci"
	source := "FUNCTION Main()\nAccCon\nEND"
	server.setDocument(uri, source, 1, true)
	offset := len("FUNCTION Main()\nAccCon")
	line, character := cicode.PositionAt(source, offset)
	value, err := server.completion(nil, &protocol.CompletionParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
	})
	if err != nil {
		t.Fatal(err)
	}
	result := value.(protocol.CompletionList)
	if len(result.Items) != 1 || result.Items[0].Label != "AccControl" {
		t.Fatalf("unexpected standard-function completions: %#v", result.Items)
	}
	if result.Items[0].Detail == nil || *result.Items[0].Detail != "Cicode standard function: Accumulator Functions" {
		t.Fatalf("unexpected category detail: %#v", result.Items[0].Detail)
	}
	edit := result.Items[0].TextEdit.(protocol.TextEdit)
	if edit.NewText != "AccControl(${1:sName}, ${2:nMode}, ${3:sClusterName})" ||
		result.Items[0].InsertTextFormat == nil ||
		*result.Items[0].InsertTextFormat != protocol.InsertTextFormatSnippet {
		t.Fatalf("documented standard signature did not produce an argument snippet: %#v", result.Items[0])
	}
	documentation, ok := result.Items[0].Documentation.(protocol.MarkupContent)
	if !ok || !strings.Contains(documentation.Value, "/page/1026235.html") {
		t.Fatalf("unexpected function documentation: %#v", result.Items[0].Documentation)
	}
}

func TestStandardFunctionHoverIncludesSyntaxAndDocumentation(t *testing.T) {
	server := NewServer()
	uri := "file:///workspace/Main.ci"
	source := "FUNCTION Main()\nAccControl(\"MCC123\", 3);\nEND"
	server.setDocument(uri, source, 1, true)
	offset := len("FUNCTION Main()\nAccCon")
	line, character := cicode.PositionAt(source, offset)
	hover, err := server.hover(nil, &protocol.HoverParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if hover == nil {
		t.Fatal("expected standard-function hover")
	}
	content := hover.Contents.(protocol.MarkupContent).Value
	for _, expected := range []string{"LONG AccControl(sName, nMode [, sClusterName])", "Accumulator Functions", "Controls accumulators", "/page/1026235.html"} {
		if !strings.Contains(content, expected) {
			t.Fatalf("hover is missing %q: %s", expected, content)
		}
	}
}

func TestStandardFunctionSignatureHelpSelectsActiveArgument(t *testing.T) {
	server := NewServer()
	uri := "file:///workspace/Main.ci"
	source := "FUNCTION Main()\nAccControl(\"MCC123\", 3, \nEND"
	offset := len("FUNCTION Main()\nAccControl(\"MCC123\", 3, ")
	line, character := cicode.PositionAt(source, offset)
	server.setDocument(uri, source, 1, true)
	help, err := server.signatureHelp(nil, &protocol.SignatureHelpParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if help == nil || len(help.Signatures) != 1 {
		t.Fatalf("unexpected signature help: %#v", help)
	}
	signature := help.Signatures[0]
	if signature.Label != "LONG AccControl(sName, nMode [, sClusterName])" {
		t.Fatalf("unexpected signature label %q", signature.Label)
	}
	if len(signature.Parameters) != 3 || signature.Parameters[2].Label != "sClusterName" {
		t.Fatalf("unexpected signature parameters: %#v", signature.Parameters)
	}
	if help.ActiveParameter == nil || *help.ActiveParameter != 2 {
		t.Fatalf("got active parameter %#v, want 2", help.ActiveParameter)
	}
}

func TestProjectFunctionHoverAndSignatureHelp(t *testing.T) {
	server := NewServer()
	server.setDocument("file:///workspace/Library.ci", "INT FUNCTION Calculate(INT first, REAL second = 1.0)\nRETURN first;\nEND", 1, false)
	uri := "file:///workspace/Main.ci"
	source := "FUNCTION Main()\nCalculate(1, )\nEND"
	server.setDocument(uri, source, 1, true)
	offset := strings.Index(source, "Calculate")
	line, character := cicode.PositionAt(source, offset)
	hover, err := server.hover(nil, &protocol.HoverParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if hover == nil || !strings.Contains(hover.Contents.(protocol.MarkupContent).Value,
		"FUNCTION Calculate(INT first, [REAL second])") {
		t.Fatalf("project function hover lacked its parsed signature: %#v", hover)
	}

	offset = strings.Index(source, "Calculate(1, ") + len("Calculate(1, ")
	line, character = cicode.PositionAt(source, offset)
	help, err := server.signatureHelp(nil, &protocol.SignatureHelpParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if help == nil || len(help.Signatures) != 1 ||
		help.Signatures[0].Label != "FUNCTION Calculate(INT first, [REAL second])" ||
		len(help.Signatures[0].Parameters) != 2 || help.ActiveParameter == nil || *help.ActiveParameter != 1 {
		t.Fatalf("unexpected project function signature help: %#v", help)
	}
	if help.Signatures[0].Parameters[1].Label != "REAL second" {
		t.Fatalf("parameter information did not use parsed type/name: %#v", help.Signatures[0].Parameters)
	}
}

func TestSemanticTokensClassifySupportedCicodeAndSplitComments(t *testing.T) {
	server := NewServer()
	uri := protocol.DocumentUri("file:///workspace/Main.ci")
	source := "FUNCTION Main()\nSTRING message = \"IF value\";\nINT value;\nvalue = ReadValue(value); ! call FUNCTION\n/* multi\n line comment */\nEND"
	server.setDocument("file:///workspace/Library.ci", "INT FUNCTION ReadValue(INT input)\nRETURN input;\nEND", 1, false)
	server.setDocument(string(uri), source, 1, true)
	result, err := server.semanticTokensFull(nil, &protocol.SemanticTokensParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Data)%5 != 0 {
		t.Fatalf("semantic token data length %d is not a sequence of five-tuples", len(result.Data))
	}
	type position struct {
		line      int
		character int
	}
	kinds := make(map[position]int)
	line, character := 0, 0
	for index := 0; index < len(result.Data); index += 5 {
		deltaLine := int(result.Data[index])
		deltaCharacter := int(result.Data[index+1])
		if deltaLine > 0 {
			line += deltaLine
			character = deltaCharacter
		} else {
			character += deltaCharacter
		}
		kinds[position{line: line, character: character}] = int(result.Data[index+3])
	}
	want := []struct {
		text   string
		offset int
		kind   int
	}{
		{text: "FUNCTION", offset: strings.Index(source, "FUNCTION"), kind: 2},
		{text: "Main", offset: strings.Index(source, "Main"), kind: 4},
		{text: "STRING", offset: strings.Index(source, "STRING"), kind: 3},
		{text: "message", offset: strings.Index(source, "message"), kind: 5},
		{text: "INT", offset: strings.Index(source, "INT"), kind: 3},
		{text: "value", offset: strings.Index(source, "\nINT value;") + len("\nINT "), kind: 5},
		{text: "ReadValue", offset: strings.Index(source, "ReadValue"), kind: 4},
	}
	for _, expected := range want {
		line, character := cicode.PositionAt(source, expected.offset)
		if got := kinds[position{line: line, character: character}]; got != expected.kind {
			t.Errorf("%q at %d:%d has semantic kind %d, want %d", expected.text, line, character, got, expected.kind)
		}
	}
	stringOffset := strings.Index(source, "\"IF value\"")
	stringLine, stringCharacter := cicode.PositionAt(source, stringOffset)
	if got := kinds[position{line: stringLine, character: stringCharacter}]; got != 1 {
		t.Errorf("string literal has semantic kind %d, want string kind 1", got)
	}
	keywordInString := strings.Index(source, "IF value")
	keywordLine, keywordCharacter := cicode.PositionAt(source, keywordInString)
	if _, classified := kinds[position{line: keywordLine, character: keywordCharacter}]; classified {
		t.Error("string contents were classified as identifiers")
	}
	commentOffset := strings.Index(source, "! call FUNCTION")
	commentLine, commentCharacter := cicode.PositionAt(source, commentOffset)
	if got := kinds[position{line: commentLine, character: commentCharacter}]; got != 0 {
		t.Errorf("line comment has semantic kind %d, want comment kind 0", got)
	}
	keywordInComment := strings.Index(source, "! call FUNCTION") + len("! call ")
	keywordCommentLine, keywordCommentCharacter := cicode.PositionAt(source, keywordInComment)
	if _, classified := kinds[position{line: keywordCommentLine, character: keywordCommentCharacter}]; classified {
		t.Error("comment contents were classified as identifiers")
	}
	blockCommentOffset := strings.Index(source, " line comment */")
	blockLine, blockCharacter := cicode.PositionAt(source, blockCommentOffset)
	if got := kinds[position{line: blockLine, character: blockCharacter}]; got != 0 {
		t.Errorf("second line of block comment has semantic kind %d, want comment kind 0", got)
	}
}

func BenchmarkSampleWorkspaceIndex(b *testing.B) {
	root, err := filepath.Abs(filepath.Join("..", "..", "samples"))
	if err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		server := NewServer()
		if err := server.indexWorkspace(root); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSampleWorkspaceSymbolSearch(b *testing.B) {
	root, err := filepath.Abs(filepath.Join("..", "..", "samples"))
	if err != nil {
		b.Fatal(err)
	}
	server := NewServer()
	if err := server.indexWorkspace(root); err != nil {
		b.Fatal(err)
	}
	params := &protocol.WorkspaceSymbolParams{Query: "Pump"}
	b.ResetTimer()
	for b.Loop() {
		if _, err := server.workspaceSymbols(nil, params); err != nil {
			b.Fatal(err)
		}
	}
}
