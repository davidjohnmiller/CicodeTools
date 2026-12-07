package lsp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/davidjohnmiller/CicodeTools/internal/cicode"

	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

var projectLabelFields = []testDBFField{
	{name: "NAME", size: 64},
	{name: "EXPR", size: 96},
	{name: "COMMENT", size: 80},
}

func writeProjectLabels(t *testing.T, project string, records [][]string, deleted ...bool) string {
	t.Helper()
	path := filepath.Join(project, "labels.DBF")
	writeTestDBF(t, path, projectLabelFields, records, deleted...)
	return path
}

func TestProjectLabelsProvideScopedAssistance(t *testing.T) {
	collection := t.TempDir()
	mainProject, libraryProject, nestedProject, otherProject := writeProjectFixture(t, collection)
	writeProjectLabels(t, mainProject, [][]string{
		{"MainLabel", "1", "Main project label"},
		{"Invalid-Label", "1", ""},
		{"DeletedLabel", "1", ""},
	}, false, false, true)
	writeProjectLabels(t, libraryProject, [][]string{
		{"LibraryLabel", "THEME_SEGreen", "Library theme"},
		{"SharedLabel", "1", ""},
	})
	writeProjectLabels(t, nestedProject, [][]string{{"SharedLabel", "2", ""}})
	writeProjectLabels(t, otherProject, [][]string{{"UnrelatedLabel", "3", ""}})

	source := filepath.Join(mainProject, "LabelUse.ci")
	sourceText := "FUNCTION LabelUse()\nLibraryLabel = LibraryLabel;\nSharedLabel = 2;\nEND"
	if err := os.WriteFile(source, []byte(sourceText), 0o600); err != nil {
		t.Fatal(err)
	}
	completionSource := filepath.Join(mainProject, "LabelCompletion.ci")
	if err := os.WriteFile(completionSource, []byte("FUNCTION LabelCompletion()\nLib\nEND"), 0o600); err != nil {
		t.Fatal(err)
	}

	rootURI := pathToURI(collection)
	server := NewServer()
	if _, err := server.initialize(nil, &protocol.InitializeParams{RootURI: &rootURI}); err != nil {
		t.Fatal(err)
	}
	sourceURI := pathToURI(source)
	visibleLabels := server.projectLabels(sourceURI)
	visibleNames := make(map[string]int)
	for _, label := range visibleLabels {
		visibleNames[label.name]++
	}
	for _, name := range []string{"MainLabel", "LibraryLabel", "SharedLabel"} {
		if visibleNames[name] == 0 {
			t.Errorf("current project or included label %q was not indexed: %#v", name, visibleNames)
		}
	}
	for _, name := range []string{"Invalid-Label", "DeletedLabel"} {
		if visibleNames[name] != 0 {
			t.Errorf("invalid or deleted label %q was indexed", name)
		}
	}
	if visibleNames["UnrelatedLabel"] == 0 {
		t.Error("label from the same project collection was not indexed")
	}
	if matches := server.projectLabelMatches("librarylabel", sourceURI); len(matches) != 1 {
		t.Fatalf("case-insensitive project label lookup returned %#v", matches)
	}

	completion, err := completionAt(server, pathToURI(completionSource), "Lib")
	if err != nil {
		t.Fatal(err)
	}
	item := completionItem(completion, "LibraryLabel")
	if item == nil || item.Detail == nil ||
		!strings.Contains(*item.Detail, "THEME_SEGreen") ||
		!strings.Contains(*item.Detail, "Library theme") {
		t.Fatalf("included label completion lacks expression metadata: %#v", item)
	}

	offset := strings.Index(sourceText, "LibraryLabel")
	line, character := cicode.PositionAt(sourceText, offset)
	hover, err := server.hover(nil, &protocol.HoverParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: sourceURI},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if hover == nil {
		t.Fatal("expected hover for an included project label")
	}
	hoverText := hover.Contents.(protocol.MarkupContent).Value
	for _, expected := range []string{"LibraryLabel", "THEME_SEGreen", "Library theme", "Library"} {
		if !strings.Contains(hoverText, expected) {
			t.Errorf("project label hover missing %q: %s", expected, hoverText)
		}
	}

	definition, err := server.definition(nil, &protocol.DefinitionParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: sourceURI},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if definition != nil {
		t.Fatalf("DBF-backed label unexpectedly provided a definition: %#v", definition)
	}

	references, err := server.references(nil, &protocol.ReferenceParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: sourceURI},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
		Context:      protocol.ReferenceContext{IncludeDeclaration: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(references) != 2 {
		t.Fatalf("got %d references for LibraryLabel, want both project usages: %#v", len(references), references)
	}

	_, err = server.rename(nil, &protocol.RenameParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: sourceURI},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
		NewName:      "RenamedLibraryLabel",
	})
	if err == nil || !strings.Contains(err.Error(), "DBF-backed") {
		t.Fatalf("DBF-backed label rename was not rejected explicitly: %v", err)
	}

	workspaceSymbols, err := server.workspaceSymbols(nil, &protocol.WorkspaceSymbolParams{Query: "LibraryLabel"})
	if err != nil {
		t.Fatal(err)
	}
	labelURI := protocol.DocumentUri(pathToURI(filepath.Join(libraryProject, "labels.DBF")))
	if len(workspaceSymbols) != 1 || workspaceSymbols[0].Name != "LibraryLabel" ||
		workspaceSymbols[0].Kind != protocol.SymbolKindConstant ||
		workspaceSymbols[0].Location.URI != labelURI ||
		workspaceSymbols[0].ContainerName == nil || *workspaceSymbols[0].ContainerName != "Library" {
		t.Fatalf("unexpected workspace symbol for DBF label: %#v", workspaceSymbols)
	}

	sharedOffset := strings.Index(sourceText, "SharedLabel")
	line, character = cicode.PositionAt(sourceText, sharedOffset)
	sharedHover, err := server.hover(nil, &protocol.HoverParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: sourceURI},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if sharedHover != nil {
		t.Fatalf("ambiguous DBF label hover selected an arbitrary record: %#v", sharedHover)
	}
	sharedReferences, err := server.references(nil, &protocol.ReferenceParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: sourceURI},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
		Context:      protocol.ReferenceContext{IncludeDeclaration: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(sharedReferences) != 0 {
		t.Fatalf("ambiguous DBF label references selected an arbitrary record: %#v", sharedReferences)
	}
}

func TestLabelsDBFRefreshAndMalformedTableReporting(t *testing.T) {
	collection := t.TempDir()
	mainProject, _, _, _ := writeProjectFixture(t, collection)
	rootURI := pathToURI(collection)
	var warningMessages []string
	ctx := &glsp.Context{Notify: func(method string, params any) {
		if method == protocol.ServerWindowLogMessage {
			warningMessages = append(warningMessages, params.(protocol.LogMessageParams).Message)
		}
	}}
	server := NewServer()
	if _, err := server.initialize(ctx, &protocol.InitializeParams{RootURI: &rootURI}); err != nil {
		t.Fatal(err)
	}
	currentURI := pathToURI(filepath.Join(mainProject, "Main.ci"))
	labelPath := writeProjectLabels(t, mainProject, [][]string{{"CreatedLabel", "1", ""}})
	if err := server.didChangeWatchedFiles(ctx, &protocol.DidChangeWatchedFilesParams{
		Changes: []protocol.FileEvent{{
			URI: protocol.DocumentUri(pathToURI(labelPath)), Type: protocol.FileChangeTypeCreated,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if len(server.projectLabelMatches("CreatedLabel", currentURI)) != 1 {
		t.Fatal("created labels.DBF was not indexed")
	}

	writeProjectLabels(t, mainProject, [][]string{{"ChangedLabel", "2", ""}})
	if err := server.didChangeWatchedFiles(ctx, &protocol.DidChangeWatchedFilesParams{
		Changes: []protocol.FileEvent{{
			URI: protocol.DocumentUri(pathToURI(labelPath)), Type: protocol.FileChangeTypeChanged,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if len(server.projectLabelMatches("CreatedLabel", currentURI)) != 0 ||
		len(server.projectLabelMatches("ChangedLabel", currentURI)) != 1 {
		t.Fatal("changed labels.DBF did not replace the indexed labels")
	}

	if err := os.Remove(labelPath); err != nil {
		t.Fatal(err)
	}
	if err := server.didChangeWatchedFiles(ctx, &protocol.DidChangeWatchedFilesParams{
		Changes: []protocol.FileEvent{{
			URI: protocol.DocumentUri(pathToURI(labelPath)), Type: protocol.FileChangeTypeDeleted,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if len(server.projectLabelMatches("ChangedLabel", currentURI)) != 0 {
		t.Fatal("deleted labels.DBF remained indexed")
	}

	if err := os.WriteFile(labelPath, []byte("not a DBF"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := server.didChangeWatchedFiles(ctx, &protocol.DidChangeWatchedFilesParams{
		Changes: []protocol.FileEvent{{
			URI: protocol.DocumentUri(pathToURI(labelPath)), Type: protocol.FileChangeTypeCreated,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(warningMessages, "\n"), "labels.DBF") {
		t.Fatalf("malformed labels.DBF was not reported: %#v", warningMessages)
	}
}
