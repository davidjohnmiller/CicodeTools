package lsp

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/davidjohnmiller/CicodeTools/internal/cicode"

	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

type testDBFField struct {
	name string
	size byte
}

func writeTestDBF(t *testing.T, path string, fields []testDBFField, records [][]string, deleted ...bool) {
	t.Helper()
	headerLength := 32 + len(fields)*32 + 1
	recordLength := 1
	for _, field := range fields {
		recordLength += int(field.size)
	}
	data := make([]byte, headerLength+len(records)*recordLength+1)
	binary.LittleEndian.PutUint32(data[4:8], uint32(len(records)))
	binary.LittleEndian.PutUint16(data[8:10], uint16(headerLength))
	binary.LittleEndian.PutUint16(data[10:12], uint16(recordLength))
	for index, field := range fields {
		offset := 32 + index*32
		copy(data[offset:offset+11], field.name)
		data[offset+11] = 'C'
		data[offset+16] = field.size
	}
	data[headerLength-1] = 0x0d
	for rowIndex, values := range records {
		recordOffset := headerLength + rowIndex*recordLength
		if rowIndex < len(deleted) && deleted[rowIndex] {
			data[recordOffset] = '*'
		} else {
			data[recordOffset] = ' '
		}
		fieldOffset := recordOffset + 1
		for fieldIndex, field := range fields {
			for index := 0; index < int(field.size); index++ {
				data[fieldOffset+index] = ' '
			}
			if fieldIndex < len(values) {
				copy(data[fieldOffset:fieldOffset+int(field.size)], values[fieldIndex])
			}
			fieldOffset += int(field.size)
		}
	}
	data[len(data)-1] = 0x1a
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeProjectFixture(t *testing.T, collection string) (string, string, string, string) {
	t.Helper()
	mainProject := filepath.Join(collection, "MainProject")
	libraryProject := filepath.Join(collection, "Library")
	nestedProject := filepath.Join(collection, "Nested")
	otherProject := filepath.Join(collection, "Other")
	for _, directory := range []string{mainProject, libraryProject, nestedProject, otherProject} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeTestDBF(t, filepath.Join(collection, "MASTER.DBF"), []testDBFField{
		{name: "NAME", size: 64}, {name: "PATH", size: 240},
	}, [][]string{
		{"MainProject", mainProject},
		{"Library", libraryProject},
		{"Nested", nestedProject},
		{"Other", otherProject},
		{"Deleted", filepath.Join(collection, "Deleted")},
	}, false, false, false, false, true)
	writeTestDBF(t, filepath.Join(mainProject, "include.DBF"), []testDBFField{
		{name: "NAME", size: 64}, {name: "COMMENT", size: 48},
	}, [][]string{{"lIbRaRy", ""}})
	writeTestDBF(t, filepath.Join(libraryProject, "INCLUDE.DBF"), []testDBFField{
		{name: "NAME", size: 64},
	}, [][]string{{"Nested", ""}})
	writeTestDBF(t, filepath.Join(nestedProject, "include.DBF"), []testDBFField{
		{name: "NAME", size: 64},
	}, [][]string{{"MainProject", ""}, {"Deleted", ""}, {"MissingProject", ""}})
	writeTestDBF(t, filepath.Join(otherProject, "include.DBF"), []testDBFField{
		{name: "NAME", size: 64},
	}, nil)
	sources := map[string]string{
		filepath.Join(mainProject, "Main.ci"):   "FUNCTION Main()\nLibraryFunction();\nNestedFunction();\nOtherFunction();\nEND",
		filepath.Join(libraryProject, "Lib.ci"): "FUNCTION LibraryFunction()\nEND",
		filepath.Join(nestedProject, "Nest.ci"): "FUNCTION NestedFunction(INT value)\nEND",
		filepath.Join(otherProject, "Other.ci"): "FUNCTION LibraryFunction()\nEND\nFUNCTION OtherFunction(INT value)\nEND",
	}
	for path, source := range sources {
		if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return mainProject, libraryProject, nestedProject, otherProject
}

func TestProjectIncludesScopeSymbolsAndDiagnosticsAcrossNestedProjects(t *testing.T) {
	collection := t.TempDir()
	mainProject, libraryProject, nestedProject, otherProject := writeProjectFixture(t, collection)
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

	mainURI := pathToURI(filepath.Join(mainProject, "Main.ci"))
	libraryURI := pathToURI(filepath.Join(libraryProject, "Lib.ci"))
	nestedURI := pathToURI(filepath.Join(nestedProject, "Nest.ci"))
	otherURI := pathToURI(filepath.Join(otherProject, "Other.ci"))
	mainDocuments := server.projectDocuments(mainURI)
	if got := len(mainDocuments); got != 3 {
		names := make([]string, 0, len(mainDocuments))
		for _, document := range mainDocuments {
			names = append(names, filepath.Base(filepath.Dir(document.path)))
		}
		projectNames := make([]string, 0, len(server.projectsByPath))
		for _, project := range server.projectsByPath {
			projectNames = append(projectNames, project.name+":"+strings.Join(project.includes, ","))
		}
		t.Fatalf("main project sees %d documents, want its own and two included projects; docs=%v projects=%v", got, names, projectNames)
	}
	if resolved := server.resolve("LibraryFunction", "", mainURI); len(resolved) != 1 || resolved[0].uri != libraryURI {
		t.Fatalf("included function did not resolve uniquely: %#v", resolved)
	}
	if resolved := server.resolve("NestedFunction", "", mainURI); len(resolved) != 1 || resolved[0].uri != nestedURI {
		t.Fatalf("nested include function did not resolve: %#v", resolved)
	}
	if resolved := server.resolve("OtherFunction", "", mainURI); len(resolved) != 0 {
		t.Fatalf("unrelated project function leaked into resolution: %#v", resolved)
	}
	diagnostics := server.diagnosticsForDocument(server.getDocument(mainURI))
	if len(diagnostics) != 1 || !strings.Contains(diagnostics[0].Message, "NestedFunction") {
		t.Fatalf("cross-project diagnostics were not scoped to included projects: %#v", diagnostics)
	}
	if server.getDocument(otherURI) == nil {
		t.Fatal("workspace-wide indexing unexpectedly omitted the unrelated project")
	}
	warnings := strings.Join(warningMessages, "\n")
	if len(warningMessages) == 0 ||
		!strings.Contains(warnings, "cycle") ||
		!strings.Contains(warnings, "MissingProject") ||
		!strings.Contains(warnings, `unknown project "Deleted"`) {
		t.Fatalf("include cycle and unresolved project were not reported: %#v", warningMessages)
	}

	source := server.getDocument(mainURI).text
	offset := strings.Index(source, "LibraryFunction")
	line, character := cicode.PositionAt(source, offset)
	value, err := server.definition(nil, &protocol.DefinitionParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: mainURI},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
	})
	if err != nil {
		t.Fatal(err)
	}
	definition := value.(protocol.Location)
	if definition.URI != libraryURI {
		t.Fatalf("definition resolved to %s, want included project %s", definition.URI, libraryURI)
	}

	references, err := server.references(nil, &protocol.ReferenceParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: libraryURI},
		Position:     protocol.Position{Line: 0, Character: 14},
		Context:      protocol.ReferenceContext{IncludeDeclaration: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(references) != 2 {
		t.Fatalf("references included unrelated declarations or missed project references: %#v", references)
	}

	offset = strings.Index(source, "NestedFunction(") + len("NestedFunction(")
	line, character = cicode.PositionAt(source, offset)
	signature, err := server.signatureHelp(nil, &protocol.SignatureHelpParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: mainURI},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if signature == nil || len(signature.Signatures) != 1 || signature.Signatures[0].Label != "FUNCTION NestedFunction(INT value)" {
		t.Fatalf("signature help did not resolve the nested included project: %#v", signature)
	}

	completionSource := "FUNCTION Main()\nOther\nEND"
	completionURI := pathToURI(filepath.Join(mainProject, "Completion.ci"))
	server.setDocument(completionURI, completionSource, 1, true)
	offset = strings.Index(completionSource, "Other") + len("Other")
	line, character = cicode.PositionAt(completionSource, offset)
	value, err = server.completion(nil, &protocol.CompletionParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: completionURI},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range value.(protocol.CompletionList).Items {
		if item.Label == "OtherFunction" {
			t.Fatalf("completion leaked an unrelated project function: %#v", item)
		}
	}

	edit, err := server.rename(nil, &protocol.RenameParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: libraryURI},
		Position:     protocol.Position{Line: 0, Character: 14},
		NewName:      "RenamedLibraryFunction",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := edit.Changes[otherURI]; ok {
		t.Fatalf("rename modified an unrelated project: %#v", edit.Changes)
	}

	if err := server.didOpen(nil, &protocol.DidOpenTextDocumentParams{
		TextDocument: protocol.TextDocumentItem{
			URI: mainURI, Version: 1, Text: "FUNCTION Main()\nFUNCTION Unsaved()\nEND",
		},
	}); err != nil {
		t.Fatal(err)
	}
	lateProject := filepath.Join(collection, "LateProject")
	if err := os.MkdirAll(lateProject, 0o700); err != nil {
		t.Fatal(err)
	}
	latePath := filepath.Join(lateProject, "Late.ci")
	if err := os.WriteFile(latePath, []byte("FUNCTION LateFunction()\nEND"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeTestDBF(t, filepath.Join(collection, "MASTER.DBF"), []testDBFField{
		{name: "NAME", size: 64}, {name: "PATH", size: 240},
	}, [][]string{
		{"MainProject", mainProject},
		{"Library", libraryProject},
		{"Nested", nestedProject},
		{"Other", otherProject},
		{"LateProject", lateProject},
		{"Deleted", filepath.Join(collection, "Deleted")},
	}, false, false, false, false, false, true)
	writeTestDBF(t, filepath.Join(mainProject, "include.DBF"), []testDBFField{
		{name: "NAME", size: 64},
	}, [][]string{{"LateProject", ""}})
	if err := server.didChangeWatchedFiles(nil, &protocol.DidChangeWatchedFilesParams{
		Changes: []protocol.FileEvent{
			{URI: protocol.DocumentUri(pathToURI(filepath.Join(collection, "MASTER.DBF"))), Type: protocol.FileChangeTypeChanged},
			{URI: protocol.DocumentUri(pathToURI(filepath.Join(mainProject, "include.DBF"))), Type: protocol.FileChangeTypeChanged},
			{URI: protocol.DocumentUri(pathToURI(latePath)), Type: protocol.FileChangeTypeCreated},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if document := server.getDocument(mainURI); document == nil || !document.open || !strings.Contains(document.text, "Unsaved") {
		t.Fatalf("metadata refresh lost the open document buffer: %#v", document)
	}
	lateURI := pathToURI(latePath)
	if resolved := server.resolve("LateFunction", "", mainURI); len(resolved) != 1 || resolved[0].uri != lateURI {
		projectNames := make([]string, 0, len(server.projectsByPath))
		for _, project := range server.projectsByPath {
			projectNames = append(projectNames, project.name+":"+strings.Join(project.includes, ","))
		}
		t.Fatalf("updated include metadata was not applied: resolved=%#v projects=%v docs=%#v", resolved, projectNames, server.allDocuments())
	}
	if resolved := server.resolve("OtherFunction", "", mainURI); len(resolved) != 0 {
		t.Fatalf("unrelated project became visible after metadata refresh: %#v", resolved)
	}
	if resolved := server.resolve("NestedFunction", "", mainURI); len(resolved) != 0 {
		t.Fatalf("removed include remained visible after metadata refresh: %#v", resolved)
	}
}

func TestProjectRootDiscoversMasterInParent(t *testing.T) {
	collection := t.TempDir()
	mainProject, libraryProject, _, _ := writeProjectFixture(t, collection)
	rootURI := pathToURI(mainProject)
	server := NewServer()
	if _, err := server.initialize(nil, &protocol.InitializeParams{RootURI: &rootURI}); err != nil {
		t.Fatal(err)
	}
	mainURI := pathToURI(filepath.Join(mainProject, "Main.ci"))
	libraryURI := pathToURI(filepath.Join(libraryProject, "Lib.ci"))
	if resolved := server.resolve("LibraryFunction", "", mainURI); len(resolved) != 1 || resolved[0].uri != libraryURI {
		t.Fatalf("project-root workspace did not index its included sibling: result=%#v projects=%#v docs=%#v", resolved, server.projectsByPath, server.allDocuments())
	}
}

func TestRemovingProjectIncludeClearsDiagnosticsForDeindexedFiles(t *testing.T) {
	collection := t.TempDir()
	mainProject, libraryProject, _, _ := writeProjectFixture(t, collection)
	var publications []protocol.PublishDiagnosticsParams
	ctx := &glsp.Context{Notify: func(method string, params any) {
		if method == protocol.ServerTextDocumentPublishDiagnostics {
			publications = append(publications, params.(protocol.PublishDiagnosticsParams))
		}
	}}
	server := NewServer()
	rootURI := pathToURI(mainProject)
	if _, err := server.initialize(nil, &protocol.InitializeParams{RootURI: &rootURI}); err != nil {
		t.Fatal(err)
	}
	if err := server.initialized(ctx, &protocol.InitializedParams{}); err != nil {
		t.Fatal(err)
	}
	before := len(publications)
	libraryURI := pathToURI(filepath.Join(libraryProject, "Lib.ci"))
	if err := server.didOpen(nil, &protocol.DidOpenTextDocumentParams{
		TextDocument: protocol.TextDocumentItem{
			URI: libraryURI, Version: 2, Text: "FUNCTION OpenLibraryBuffer()\nEND",
		},
	}); err != nil {
		t.Fatal(err)
	}
	writeTestDBF(t, filepath.Join(mainProject, "include.DBF"), []testDBFField{
		{name: "NAME", size: 64},
	}, nil)
	if err := server.didChangeWatchedFiles(ctx, &protocol.DidChangeWatchedFilesParams{
		Changes: []protocol.FileEvent{{
			URI:  protocol.DocumentUri(pathToURI(filepath.Join(mainProject, "include.DBF"))),
			Type: protocol.FileChangeTypeChanged,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if document := server.getDocument(libraryURI); document == nil || !document.open ||
		!strings.Contains(document.text, "OpenLibraryBuffer") {
		t.Fatalf("metadata refresh discarded a still-open buffer: %#v", document)
	}
	if err := server.didClose(ctx, &protocol.DidCloseTextDocumentParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: libraryURI},
	}); err != nil {
		t.Fatal(err)
	}
	if document := server.getDocument(libraryURI); document != nil {
		t.Fatalf("de-indexed closed project file remained in the workspace: %#v", document)
	}
	libraryDocumentURI := protocol.DocumentUri(libraryURI)
	for _, publication := range publications[before:] {
		if publication.URI == libraryDocumentURI {
			if len(publication.Diagnostics) != 0 {
				t.Fatalf("de-indexed project diagnostics were not cleared: %#v", publication)
			}
			return
		}
	}
	t.Fatal("removing an include did not clear diagnostics for its de-indexed project files")
}

func TestSystemIncludeProjectIsImplicitlyVisible(t *testing.T) {
	collection := t.TempDir()
	mainProject := filepath.Join(collection, "MainProject")
	includeProject := filepath.Join(collection, "Include")
	for _, directory := range []string{mainProject, includeProject} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeTestDBF(t, filepath.Join(collection, "MASTER.DBF"), []testDBFField{
		{name: "NAME", size: 64}, {name: "PATH", size: 240},
	}, [][]string{{"MainProject", mainProject}, {"Include", includeProject}})
	writeTestDBF(t, filepath.Join(mainProject, "include.DBF"), []testDBFField{
		{name: "NAME", size: 64},
	}, nil)
	writeTestDBF(t, filepath.Join(includeProject, "include.DBF"), []testDBFField{
		{name: "NAME", size: 64},
	}, nil)
	mainSource := filepath.Join(mainProject, "Main.ci")
	includeSource := filepath.Join(includeProject, "tag.ci")
	if err := os.WriteFile(mainSource, []byte("FUNCTION Main()\nAssResolve();\nEND"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(includeSource, []byte("FUNCTION AssResolve()\nEND"), 0o600); err != nil {
		t.Fatal(err)
	}

	rootURI := pathToURI(mainProject)
	server := NewServer()
	if _, err := server.initialize(nil, &protocol.InitializeParams{RootURI: &rootURI}); err != nil {
		t.Fatal(err)
	}
	mainURI := pathToURI(mainSource)
	includeURI := pathToURI(includeSource)
	if resolved := server.resolve("AssResolve", "", mainURI); len(resolved) != 1 || resolved[0].uri != includeURI {
		t.Fatalf("system Include project was not implicitly resolved: %#v", resolved)
	}
	var includeIndexed bool
	for _, document := range server.projectDocuments(mainURI) {
		if document.uri == includeURI {
			includeIndexed = true
			break
		}
	}
	if !includeIndexed {
		t.Fatal("implicit Include project document was not visible to project navigation")
	}

	source := server.getDocument(mainURI).text
	offset := strings.Index(source, "AssResolve")
	line, character := cicode.PositionAt(source, offset)
	value, err := server.definition(nil, &protocol.DefinitionParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: mainURI},
		Position:     protocol.Position{Line: protocol.UInteger(line), Character: protocol.UInteger(character)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if definition := value.(protocol.Location); definition.URI != includeURI {
		t.Fatalf("AssResolve definition resolved to %s, want %s", definition.URI, includeURI)
	}
}

func TestSampleProjectIncludesResolveFromMasterDBF(t *testing.T) {
	samplesRoot, err := filepath.Abs(filepath.Join("..", "..", "samples"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(samplesRoot, "MASTER.DBF")); os.IsNotExist(err) {
		t.Skip("sample corpus is not included in this checkout")
	}
	rootURI := pathToURI(samplesRoot)
	server := NewServer()
	if _, err := server.initialize(nil, &protocol.InitializeParams{RootURI: &rootURI}); err != nil {
		t.Fatal(err)
	}
	currentURI := pathToURI(filepath.Join(samplesRoot, "Example", "Activex.ci"))
	projectNames := make(map[string]struct{})
	for _, document := range server.projectDocuments(currentURI) {
		projectNames[filepath.Base(filepath.Dir(document.path))] = struct{}{}
	}
	for _, want := range []string{"Example", "SxW_Style_Include", "Library_Equipment"} {
		if _, ok := projectNames[want]; !ok {
			t.Errorf("sample project include %q was not indexed; projects=%v", want, projectNames)
		}
	}
	if variables := server.projectVariableMatches("Agitator_Cmd", currentURI); len(variables) != 1 {
		t.Errorf("sample variable.DBF entry was not indexed from the Example project: %#v", variables)
	}
	rawMilkURI := pathToURI(filepath.Join(samplesRoot, "Example", "rawmilk.ci"))
	if alarms := server.projectAlarmMatches("Raw_FullMilk", rawMilkURI); len(alarms) != 1 {
		t.Errorf("sample anaalm.DBF alarm tag used with .High/.L/.LL was not indexed: %#v", alarms)
	}
	securityURI := pathToURI(filepath.Join(samplesRoot, "Example", "Security.ci"))
	if variables := server.projectVariableMatches("securitymseg1user1", securityURI); len(variables) != 1 {
		t.Errorf("sample locvar.DBF entry was not indexed from the Example project: %#v", variables)
	}
	controlsURI := pathToURI(filepath.Join(samplesRoot, "SA_Controls", "SA_Controls.ci"))
	if labels := server.projectLabelMatches("_THEME_Default", controlsURI); len(labels) != 1 ||
		labels[0].expression != "THEME_Blue" {
		t.Errorf("sample label expression was not indexed from ExampleSA for SA_Controls: %#v", labels)
	}
	buttonURI := pathToURI(filepath.Join(samplesRoot, "SA_Controls", "Button.ci"))
	if resolved := server.resolve("AssResolve", "", buttonURI); len(resolved) != 1 ||
		filepath.Base(resolved[0].uri) != "tag.ci" {
		t.Errorf("sample system Include function was not resolved for SA_Controls: %#v", resolved)
	}
	energyURI := pathToURI(filepath.Join(samplesRoot, "Example", "EnergyManagement.ci"))
	if equipment, items := server.projectEquipmentMatches("Building.External.Light1.On", energyURI); len(equipment)+len(items) != 1 ||
		len(items) != 1 || items[0].name != "BLD_EXT_L1_ON" {
		t.Errorf("sample equipment item was not indexed from variable.DBF: equipment=%#v items=%#v", equipment, items)
	}
}

func TestMalformedProjectDBFIsReported(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "MASTER.DBF"), []byte("not a DBF"), 0o600); err != nil {
		t.Fatal(err)
	}
	rootURI := pathToURI(root)
	var logged bool
	ctx := &glsp.Context{Notify: func(method string, params any) {
		if method == protocol.ServerWindowLogMessage &&
			strings.Contains(params.(protocol.LogMessageParams).Message, "project metadata resolution") {
			logged = true
		}
	}}
	if _, err := NewServer().initialize(ctx, &protocol.InitializeParams{RootURI: &rootURI}); err != nil {
		t.Fatal(err)
	}
	if !logged {
		t.Fatal("malformed project DBF was not reported")
	}
}

func TestMalformedIncludeDBFIsReported(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "Project")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestDBF(t, filepath.Join(root, "MASTER.DBF"), []testDBFField{
		{name: "NAME", size: 64}, {name: "PATH", size: 240},
	}, [][]string{{"Project", project}})
	if err := os.WriteFile(filepath.Join(project, "include.DBF"), []byte("not a DBF"), 0o600); err != nil {
		t.Fatal(err)
	}
	rootURI := pathToURI(root)
	var logged bool
	ctx := &glsp.Context{Notify: func(method string, params any) {
		if method == protocol.ServerWindowLogMessage &&
			strings.Contains(params.(protocol.LogMessageParams).Message, "include.DBF") {
			logged = true
		}
	}}
	if _, err := NewServer().initialize(ctx, &protocol.InitializeParams{RootURI: &rootURI}); err != nil {
		t.Fatal(err)
	}
	if !logged {
		t.Fatal("malformed include DBF was not reported")
	}
}
