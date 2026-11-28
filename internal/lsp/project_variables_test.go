package lsp

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/davidjohnmiller/CicodeTools/internal/cicode"

	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

var projectVariableFields = []testDBFField{
	{name: "NAME", size: 48},
	{name: "TYPE", size: 24},
	{name: "UNIT", size: 24},
	{name: "ADDR", size: 48},
	{name: "FORMAT", size: 16},
	{name: "COMMENT", size: 80},
}

func writeProjectVariables(t *testing.T, project string, records [][]string, deleted ...bool) string {
	t.Helper()
	path := filepath.Join(project, "variable.DBF")
	writeTestDBF(t, path, projectVariableFields, records, deleted...)
	return path
}

func TestProjectVariablesProvideScopedAssistance(t *testing.T) {
	collection := t.TempDir()
	mainProject, libraryProject, nestedProject, otherProject := writeProjectFixture(t, collection)
	writeProjectVariables(t, mainProject, [][]string{
		{"MainTag", "INT", "", "M1", "", "Main project variable"},
		{"", "INT", "", "", "", ""},
		{"Invalid-Name", "INT", "", "", "", ""},
		{"FUNCTION", "INT", "", "", "", ""},
		{"DeletedTag", "INT", "", "", "", ""},
	}, false, false, false, false, true)
	writeProjectVariables(t, libraryProject, [][]string{
		{"LibraryTag", "REAL", "L/s", "D100", "0.0", "Library flow"},
		{"SharedTag", "INT", "", "I1", "", ""},
	})
	writeProjectVariables(t, nestedProject, [][]string{
		{"NestedTag", "BOOL", "", "D20", "", "Nested project variable"},
		{"SharedTag", "STRING", "", "S1", "", ""},
	})
	writeProjectVariables(t, otherProject, [][]string{
		{"UnrelatedTag", "INT", "", "I99", "", ""},
	})

	mainSource := filepath.Join(mainProject, "VariableUse.ci")
	librarySource := filepath.Join(libraryProject, "VariableUse.ci")
	completionSource := filepath.Join(mainProject, "VariableCompletion.ci")
	for path, source := range map[string]string{
		mainSource:       "FUNCTION VariableUse()\nLibraryTag = 1;\nSharedTag = 2;\nEND",
		librarySource:    "FUNCTION LibraryUse()\nLibraryTag = 3;\nEND",
		completionSource: "FUNCTION VariableCompletion()\nLib\nSha\nUnr\nEND",
	} {
		if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	rootURI := pathToURI(collection)
	server := NewServer()
	if _, err := server.initialize(nil, &protocol.InitializeParams{RootURI: &rootURI}); err != nil {
		t.Fatal(err)
	}
	mainURI := pathToURI(mainSource)
	visible := server.projectVariables(mainURI)
	visibleNames := make(map[string]int)
	for _, variable := range visible {
		visibleNames[variable.name]++
	}
	for _, name := range []string{"MainTag", "LibraryTag", "NestedTag", "SharedTag"} {
		if visibleNames[name] == 0 {
			t.Errorf("current project or included variable %q was not indexed: %#v", name, visibleNames)
		}
	}
	for _, name := range []string{"UnrelatedTag", "DeletedTag", "Invalid-Name", "FUNCTION", ""} {
		if visibleNames[name] != 0 {
			t.Errorf("invalid, deleted, or unrelated variable %q was indexed", name)
		}
	}
	if matches := server.projectVariableMatches("librarytag", mainURI); len(matches) != 1 {
		t.Fatalf("case-insensitive project variable lookup returned %#v", matches)
	}

	completionURI := pathToURI(completionSource)
	completion, err := completionAt(server, completionURI, "Lib")
	if err != nil {
		t.Fatal(err)
	}
	if item := completionItem(completion, "LibraryTag"); item == nil ||
		item.Detail == nil || !strings.Contains(*item.Detail, "REAL") ||
		!strings.Contains(*item.Detail, "D100") || !strings.Contains(*item.Detail, "L/s") {
		t.Fatalf("included variable completion lacks project metadata: %#v", item)
	}
	sharedCompletion, err := completionAt(server, completionURI, "Sha")
	if err != nil {
		t.Fatal(err)
	}
	if item := completionItem(sharedCompletion, "SharedTag"); item == nil || item.Detail == nil ||
		!strings.Contains(*item.Detail, "ambiguous") {
		t.Fatalf("duplicate variable completion did not indicate ambiguity: %#v", item)
	}
	unrelatedCompletion, err := completionAt(server, completionURI, "Unr")
	if err != nil {
		t.Fatal(err)
	}
	if item := completionItem(unrelatedCompletion, "UnrelatedTag"); item != nil {
		t.Fatalf("completion leaked a variable from an unrelated project: %#v", item)
	}
	if item := completionItem(completion, "DeletedTag"); item != nil {
		t.Fatalf("completion included a deleted DBF record: %#v", item)
	}

	mainText, err := os.ReadFile(mainSource)
	if err != nil {
		t.Fatal(err)
	}
	offset := strings.Index(string(mainText), "LibraryTag")
	line, character := cicode.PositionAt(string(mainText), offset)
	hover, err := server.hover(nil, &protocol.HoverParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: mainURI},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if hover == nil {
		t.Fatal("expected hover for an included project variable")
	}
	hoverText := hover.Contents.(protocol.MarkupContent).Value
	for _, expected := range []string{"LibraryTag", "REAL", "D100", "L/s", "Library flow", "Library"} {
		if !strings.Contains(hoverText, expected) {
			t.Errorf("project variable hover missing %q: %s", expected, hoverText)
		}
	}

	definitionValue, err := server.definition(nil, &protocol.DefinitionParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: mainURI},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if definitionValue != nil {
		t.Fatalf("DBF-backed variable unexpectedly provided a definition: %#v", definitionValue)
	}
	_, err = server.rename(nil, &protocol.RenameParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: mainURI},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
		NewName:      "RenamedLibraryTag",
	})
	if err == nil || !strings.Contains(err.Error(), "DBF-backed") {
		t.Fatalf("DBF-backed variable rename was not rejected explicitly: %v", err)
	}

	references, err := server.references(nil, &protocol.ReferenceParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: mainURI},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
		Context:      protocol.ReferenceContext{IncludeDeclaration: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(references) != 2 {
		t.Fatalf("got %d references for LibraryTag, want both project usages: %#v", len(references), references)
	}

	sharedOffset := strings.Index(string(mainText), "SharedTag")
	line, character = cicode.PositionAt(string(mainText), sharedOffset)
	sharedHover, err := server.hover(nil, &protocol.HoverParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: mainURI},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if sharedHover != nil {
		t.Fatalf("ambiguous DBF variable hover selected an arbitrary record: %#v", sharedHover)
	}
	sharedReferences, err := server.references(nil, &protocol.ReferenceParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: mainURI},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
		Context:      protocol.ReferenceContext{IncludeDeclaration: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(sharedReferences) != 0 {
		t.Fatalf("ambiguous DBF variable references selected an arbitrary record: %#v", sharedReferences)
	}

	workspaceSymbols, err := server.workspaceSymbols(nil, &protocol.WorkspaceSymbolParams{Query: "LibraryTag"})
	if err != nil {
		t.Fatal(err)
	}
	variableURI := protocol.DocumentUri(pathToURI(filepath.Join(libraryProject, "variable.DBF")))
	if len(workspaceSymbols) != 1 || workspaceSymbols[0].Name != "LibraryTag" ||
		workspaceSymbols[0].Kind != protocol.SymbolKindVariable ||
		workspaceSymbols[0].Location.URI != variableURI ||
		workspaceSymbols[0].ContainerName == nil || *workspaceSymbols[0].ContainerName != "Library" {
		t.Fatalf("unexpected workspace symbol for DBF variable: %#v", workspaceSymbols)
	}
	unrelatedSymbols, err := server.workspaceSymbols(nil, &protocol.WorkspaceSymbolParams{Query: "UnrelatedTag"})
	if err != nil {
		t.Fatal(err)
	}
	if len(unrelatedSymbols) != 1 {
		t.Fatalf("workspace-wide search omitted unrelated project's variable: %#v", unrelatedSymbols)
	}
}

func TestVariableDBFRefreshAndMalformedTableReporting(t *testing.T) {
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
	variablePath := filepath.Join(mainProject, "variable.DBF")
	writeProjectVariables(t, mainProject, [][]string{{"CreatedTag", "INT", "", "I1", "", ""}})
	if err := server.didChangeWatchedFiles(ctx, &protocol.DidChangeWatchedFilesParams{
		Changes: []protocol.FileEvent{{
			URI: protocol.DocumentUri(pathToURI(variablePath)), Type: protocol.FileChangeTypeCreated,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if len(server.projectVariableMatches("CreatedTag", currentURI)) != 1 {
		t.Fatal("created variable.DBF was not indexed")
	}

	writeProjectVariables(t, mainProject, [][]string{{"ChangedTag", "REAL", "", "R1", "", ""}})
	if err := server.didChangeWatchedFiles(ctx, &protocol.DidChangeWatchedFilesParams{
		Changes: []protocol.FileEvent{{
			URI: protocol.DocumentUri(pathToURI(variablePath)), Type: protocol.FileChangeTypeChanged,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if len(server.projectVariableMatches("CreatedTag", currentURI)) != 0 ||
		len(server.projectVariableMatches("ChangedTag", currentURI)) != 1 {
		t.Fatal("changed variable.DBF did not replace the indexed variables")
	}

	if err := os.Remove(variablePath); err != nil {
		t.Fatal(err)
	}
	if err := server.didChangeWatchedFiles(ctx, &protocol.DidChangeWatchedFilesParams{
		Changes: []protocol.FileEvent{{
			URI: protocol.DocumentUri(pathToURI(variablePath)), Type: protocol.FileChangeTypeDeleted,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if len(server.projectVariableMatches("ChangedTag", currentURI)) != 0 {
		t.Fatal("deleted variable.DBF remained indexed")
	}

	if err := os.WriteFile(variablePath, []byte("not a DBF"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := server.didChangeWatchedFiles(ctx, &protocol.DidChangeWatchedFilesParams{
		Changes: []protocol.FileEvent{{
			URI: protocol.DocumentUri(pathToURI(variablePath)), Type: protocol.FileChangeTypeCreated,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(warningMessages, "\n"), "variable.DBF") {
		t.Fatalf("malformed variable.DBF was not reported: %#v", warningMessages)
	}
}

func TestLocvarDBFProvidesVariableAssistanceAndRefresh(t *testing.T) {
	collection := t.TempDir()
	mainProject, _, _, _ := writeProjectFixture(t, collection)
	locvarPath := filepath.Join(mainProject, "locvar.DBF")
	writeTestDBF(t, locvarPath, projectVariableFields, [][]string{
		{"MemoryTag", "INT", "", "", "", "Runtime memory tag"},
	})
	mainSource := filepath.Join(mainProject, "MemoryTagUse.ci")
	sourceText := "FUNCTION MemoryTagUse()\nMemoryTag = MemoryTag;\nEND"
	if err := os.WriteFile(mainSource, []byte(sourceText), 0o600); err != nil {
		t.Fatal(err)
	}
	completionSource := filepath.Join(mainProject, "MemoryTagCompletion.ci")
	if err := os.WriteFile(completionSource, []byte("FUNCTION MemoryTagCompletion()\nMem\nEND"), 0o600); err != nil {
		t.Fatal(err)
	}

	rootURI := pathToURI(collection)
	server := NewServer()
	if _, err := server.initialize(nil, &protocol.InitializeParams{RootURI: &rootURI}); err != nil {
		t.Fatal(err)
	}
	mainURI := pathToURI(mainSource)
	matches := server.projectVariableMatches("MemoryTag", mainURI)
	if len(matches) != 1 || matches[0].tablePath != locvarPath {
		t.Fatalf("locvar.DBF tag was not indexed: %#v", matches)
	}

	completion, err := completionAt(server, pathToURI(completionSource), "Mem")
	if err != nil {
		t.Fatal(err)
	}
	if item := completionItem(completion, "MemoryTag"); item == nil || item.Detail == nil ||
		!strings.Contains(*item.Detail, "INT") {
		t.Fatalf("locvar.DBF tag was not offered in completion: %#v", item)
	}

	offset := strings.Index(sourceText, "MemoryTag =")
	line, character := cicode.PositionAt(sourceText, offset)
	hover, err := server.hover(nil, &protocol.HoverParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: mainURI},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if hover == nil || !strings.Contains(hover.Contents.(protocol.MarkupContent).Value, "Runtime memory tag") {
		t.Fatalf("locvar.DBF tag hover is missing its comment: %#v", hover)
	}

	references, err := server.references(nil, &protocol.ReferenceParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: mainURI},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
		Context:      protocol.ReferenceContext{IncludeDeclaration: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(references) != 2 {
		t.Fatalf("got %d references for MemoryTag, want both usages", len(references))
	}
	workspaceSymbols, err := server.workspaceSymbols(nil, &protocol.WorkspaceSymbolParams{Query: "MemoryTag"})
	if err != nil {
		t.Fatal(err)
	}
	var memoryTagSymbol *protocol.SymbolInformation
	for index := range workspaceSymbols {
		if workspaceSymbols[index].Name == "MemoryTag" {
			memoryTagSymbol = &workspaceSymbols[index]
			break
		}
	}
	if memoryTagSymbol == nil ||
		memoryTagSymbol.Location.URI != protocol.DocumentUri(pathToURI(locvarPath)) {
		t.Fatalf("locvar.DBF tag missing from workspace symbols: %#v", workspaceSymbols)
	}

	writeTestDBF(t, locvarPath, projectVariableFields, [][]string{
		{"ChangedMemoryTag", "REAL", "", "", "", ""},
	})
	if err := server.didChangeWatchedFiles(nil, &protocol.DidChangeWatchedFilesParams{
		Changes: []protocol.FileEvent{{
			URI: protocol.DocumentUri(pathToURI(locvarPath)), Type: protocol.FileChangeTypeChanged,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if len(server.projectVariableMatches("MemoryTag", mainURI)) != 0 ||
		len(server.projectVariableMatches("ChangedMemoryTag", mainURI)) != 1 {
		t.Fatal("changed locvar.DBF did not refresh indexed variables")
	}
}

func TestEquipmentItemsAndTagExtensionsResolveFromProjectMetadata(t *testing.T) {
	collection := t.TempDir()
	mainProject, _, _, _ := writeProjectFixture(t, collection)
	variablePath := filepath.Join(mainProject, "variable.DBF")
	variableFields := []testDBFField{
		{name: "NAME", size: 48},
		{name: "TYPE", size: 24},
		{name: "COMMENT", size: 80},
		{name: "EQUIP", size: 96},
		{name: "ITEM", size: 32},
	}
	writeTestDBF(t, variablePath, variableFields, [][]string{
		{"ItemTag", "REAL", "Equipment process value", "Plant.Area", "PV"},
		{"Tag", "BOOL", "A standalone tag", "", ""},
	})
	equipmentPath := filepath.Join(mainProject, "equip.DBF")
	writeTestDBF(t, equipmentPath, []testDBFField{
		{name: "NAME", size: 96},
		{name: "TYPE", size: 32},
		{name: "COMMENT", size: 80},
	}, [][]string{
		{"Plant", "Site", "Root equipment"},
		{"Plant.Area", "Area", "Production area"},
	})
	source := filepath.Join(mainProject, "EquipmentUse.ci")
	sourceText := "FUNCTION EquipmentUse()\nPlant.Area.PV = Plant.Area.PV;\nTag.vt = Tag;\nEND"
	if err := os.WriteFile(source, []byte(sourceText), 0o600); err != nil {
		t.Fatal(err)
	}
	completionSource := filepath.Join(mainProject, "EquipmentCompletion.ci")
	if err := os.WriteFile(completionSource, []byte("FUNCTION EquipmentCompletion()\nPlant.Area.P\nEND"), 0o600); err != nil {
		t.Fatal(err)
	}

	rootURI := pathToURI(collection)
	server := NewServer()
	if _, err := server.initialize(nil, &protocol.InitializeParams{RootURI: &rootURI}); err != nil {
		t.Fatal(err)
	}
	sourceURI := pathToURI(source)
	completion, err := completionAt(server, pathToURI(completionSource), "Area.P")
	if err != nil {
		t.Fatal(err)
	}
	if item := completionItem(completion, "PV"); item == nil ||
		item.Detail == nil || !strings.Contains(*item.Detail, "ItemTag") {
		t.Fatalf("equipment item was not offered in dotted completion: %#v", item)
	}
	if len(completion.Items) != 1 {
		t.Fatalf("dotted completion included non-equipment candidates: %#v", completion.Items)
	}
	rootCompletion, err := completionAt(server, pathToURI(completionSource), "Plant")
	if err != nil {
		t.Fatal(err)
	}
	if item := completionItem(rootCompletion, "Plant"); item == nil ||
		item.Detail == nil || !strings.Contains(*item.Detail, "equipment") {
		t.Fatalf("equipment root was not offered in completion: %#v", item)
	}

	itemOffset := strings.Index(sourceText, "Plant.Area.PV")
	line, character := cicode.PositionAt(sourceText, itemOffset+len("Plant.Area.P"))
	hover, err := server.hover(nil, &protocol.HoverParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: sourceURI},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if hover == nil {
		t.Fatal("expected hover for equipment item")
	}
	hoverText := hover.Contents.(protocol.MarkupContent).Value
	for _, expected := range []string{"Plant.Area.PV", "ItemTag", "Equipment process value"} {
		if !strings.Contains(hoverText, expected) {
			t.Errorf("equipment item hover missing %q: %s", expected, hoverText)
		}
	}

	definition, err := server.definition(nil, &protocol.DefinitionParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: sourceURI},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := definition.(protocol.Location).URI; got != protocol.DocumentUri(pathToURI(variablePath)) {
		t.Fatalf("equipment item definition points to %s, want variable DBF %s", got, variablePath)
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
		t.Fatalf("got %d references for dotted equipment item, want two: %#v", len(references), references)
	}

	extensionOffset := strings.Index(sourceText, "Tag.vt") + len("Tag.")
	line, character = cicode.PositionAt(sourceText, extensionOffset)
	extensionHover, err := server.hover(nil, &protocol.HoverParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: sourceURI},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if extensionHover == nil {
		t.Fatal("expected hover for tag element extension")
	}
	extensionText := extensionHover.Contents.(protocol.MarkupContent).Value
	for _, expected := range []string{"project variable `Tag`", ".vt", "value timestamp"} {
		if !strings.Contains(strings.ToLower(extensionText), strings.ToLower(expected)) {
			t.Errorf("tag extension hover missing %q: %s", expected, extensionText)
		}
	}

	extensionDefinition, err := server.definition(nil, &protocol.DefinitionParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: sourceURI},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if extensionDefinition != nil {
		t.Fatalf("DBF-backed tag unexpectedly provided a source definition: %#v", extensionDefinition)
	}
	extensionReferences, err := server.references(nil, &protocol.ReferenceParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: sourceURI},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
		Context:      protocol.ReferenceContext{IncludeDeclaration: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(extensionReferences) != 2 {
		t.Fatalf("tag extension did not resolve to both base tag references: %#v", extensionReferences)
	}
}

func TestHasProjectSymbolRecognizesDBFSymbolsInProjectScope(t *testing.T) {
	collection := t.TempDir()
	mainProject := filepath.Join(collection, "MainProject")
	if err := os.MkdirAll(mainProject, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestDBF(t, filepath.Join(collection, "MASTER.DBF"), []testDBFField{
		{name: "NAME", size: 32},
		{name: "PATH", size: 64},
	}, [][]string{{"MainProject", "MainProject"}})
	variableFields := []testDBFField{
		{name: "NAME", size: 48},
		{name: "TYPE", size: 24},
		{name: "EQUIP", size: 96},
		{name: "ITEM", size: 32},
	}
	writeTestDBF(t, filepath.Join(mainProject, "variable.DBF"), variableFields, [][]string{
		{"ProjectTag", "REAL", "Plant.Area", "PV"},
	})
	writeTestDBF(t, filepath.Join(mainProject, "equip.DBF"), []testDBFField{
		{name: "NAME", size: 96},
		{name: "TYPE", size: 32},
	}, [][]string{{"Plant.Area", "Area"}})
	writeProjectLabels(t, mainProject, [][]string{{"ProjectLabel", "1", ""}})
	source := filepath.Join(mainProject, "Symbols.ci")
	if err := os.WriteFile(source, []byte("FUNCTION Symbols()\nEND"), 0o600); err != nil {
		t.Fatal(err)
	}

	server := NewServer()
	if err := server.IndexWorkspace(collection); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ProjectTag", "ProjectLabel", "Plant", "Area", "PV"} {
		if !server.HasProjectSymbol(name, source) {
			t.Errorf("DBF symbol %q was not recognized", name)
		}
	}
	for _, name := range []string{"UnrelatedTag", "Missing"} {
		if server.HasProjectSymbol(name, source) {
			t.Errorf("unknown symbol %q was recognized", name)
		}
	}
}

func TestAlarmPropertiesResolveFromProjectAlarmDBFs(t *testing.T) {
	collection := t.TempDir()
	mainProject := filepath.Join(collection, "MainProject")
	if err := os.MkdirAll(mainProject, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestDBF(t, filepath.Join(collection, "MASTER.DBF"), []testDBFField{
		{name: "NAME", size: 32}, {name: "PATH", size: 64},
	}, [][]string{{"MainProject", mainProject}})
	alarmTables := map[string]string{
		"advalm.DBF":  "AdvancedAlarm",
		"anaalm.DBF":  "AnalogAlarm",
		"digalm.DBF":  "DigitalAlarm",
		"hresalm.DBF": "HighResAlarm",
		"dbptalm.DBF": "DoublePointAlarm",
		"hardalm.DBF": "HardwareAlarm",
	}
	for table, tag := range alarmTables {
		writeTestDBF(t, filepath.Join(mainProject, table), []testDBFField{
			{name: "TAG", size: 48},
		}, [][]string{{tag}, {"Invalid-Alarm"}, {"DeletedAlarm"}}, false, false, true)
	}

	source := filepath.Join(mainProject, "AlarmUse.ci")
	sourceText := "FUNCTION AlarmUse()\nAnalogAlarm.High;\nAnalogAlarm.High;\nAnalogAlarm.L;\nAnalogAlarm.LL;\nEND"
	if err := os.WriteFile(source, []byte(sourceText), 0o600); err != nil {
		t.Fatal(err)
	}

	server := NewServer()
	if err := server.IndexWorkspace(collection); err != nil {
		t.Fatal(err)
	}
	uri := pathToURI(source)
	for table, tag := range alarmTables {
		if !server.HasProjectSymbol(tag, source) {
			t.Errorf("alarm tag %q from %s was not indexed", tag, table)
		}
		if matches := server.projectAlarmMatches(strings.ToLower(tag), uri); len(matches) != 1 {
			t.Errorf("case-insensitive alarm lookup for %q returned %#v", tag, matches)
		}
	}
	for _, name := range []string{"Invalid-Alarm", "DeletedAlarm"} {
		if server.HasProjectSymbol(name, source) {
			t.Errorf("invalid or deleted alarm tag %q was indexed", name)
		}
	}
	for _, property := range []string{"High", "L", "LL"} {
		if !isTagExtension(property) || !isAlarmPropertyExtension(property) {
			t.Errorf("alarm property extension %q was not recognized", property)
		}

		extensionOffset := strings.Index(sourceText, "AnalogAlarm."+property) + len("AnalogAlarm.")
		line, character := cicode.PositionAt(sourceText, extensionOffset)
		hover, err := server.hover(nil, &protocol.HoverParams{
			TextDocument: protocol.TextDocumentIdentifier{URI: uri},
			Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
		})
		if err != nil {
			t.Fatal(err)
		}
		if hover == nil {
			t.Fatalf("expected hover for alarm property .%s", property)
		}
		hoverText := hover.Contents.(protocol.MarkupContent).Value
		for _, expected := range []string{"project alarm `AnalogAlarm`", "MainProject", "Alarm property `." + property + "`"} {
			if !strings.Contains(strings.ToLower(hoverText), strings.ToLower(expected)) {
				t.Errorf("alarm property hover missing %q: %s", expected, hoverText)
			}
		}
	}

	extensionOffset := strings.Index(sourceText, "AnalogAlarm.High") + len("AnalogAlarm.")
	line, character := cicode.PositionAt(sourceText, extensionOffset)
	definition, err := server.definition(nil, &protocol.DefinitionParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
	})
	if err != nil {
		t.Fatal(err)
	}
	location, ok := definition.(protocol.Location)
	if !ok {
		t.Fatalf("alarm property definition returned %T, want a DBF location", definition)
	}
	if got, want := location.URI, protocol.DocumentUri(pathToURI(filepath.Join(mainProject, "anaalm.DBF"))); got != want {
		t.Fatalf("alarm property definition points to %s, want %s", got, want)
	}

	references, err := server.references(nil, &protocol.ReferenceParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
		Context:      protocol.ReferenceContext{IncludeDeclaration: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(references) != 2 {
		t.Fatalf("got %d references for AnalogAlarm.High, want both property usages: %#v", len(references), references)
	}
}

func completionAt(server *Server, uri, prefix string) (protocol.CompletionList, error) {
	document := server.getDocument(uri)
	if document == nil {
		return protocol.CompletionList{}, os.ErrNotExist
	}
	start := strings.Index(document.text, prefix)
	if start < 0 {
		return protocol.CompletionList{}, errors.New("completion prefix is absent from the document")
	}
	offset := start + len(prefix)
	line, character := cicode.PositionAt(document.text, offset)
	value, err := server.completion(nil, &protocol.CompletionParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
	})
	if err != nil {
		return protocol.CompletionList{}, err
	}
	return value.(protocol.CompletionList), nil
}

func completionItem(result protocol.CompletionList, name string) *protocol.CompletionItem {
	for index := range result.Items {
		if result.Items[index].Label == name {
			return &result.Items[index]
		}
	}
	return nil
}
