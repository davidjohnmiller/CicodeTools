package main

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/davidjohnmiller/CicodeTools/internal/cicode"
)

type testDBFColumn struct {
	name string
	size byte
}

func writeTestDBF(t *testing.T, path string, fields []testDBFColumn, records [][]string) {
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
		data[recordOffset] = ' '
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

func TestRunValidatesProjectCallsAcrossFiles(t *testing.T) {
	directory := t.TempDir()
	library := filepath.Join(directory, "Library.ci")
	caller := filepath.Join(directory, "Caller.ci")
	if err := os.WriteFile(library, []byte("FUNCTION Configure(INT mode)\nEND\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(caller, []byte("FUNCTION Main()\nConfigure();\nEND\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if status := run([]string{directory}, &stdout, &stderr); status == 0 {
		t.Fatal("run() returned success for a call with the wrong argument count")
	}
	if !strings.Contains(stdout.String(), "Caller.ci:2:1: warning: call to Configure has 0 arguments; function accepts 1") {
		t.Fatalf("missing location-aware cross-file diagnostic: %q", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("unexpected stderr: %q", stderr.String())
	}
}

func TestRunReportsExpandedActionableDiagnostics(t *testing.T) {
	directory := t.TempDir()
	library := filepath.Join(directory, "Library.ci")
	caller := filepath.Join(directory, "Caller.ci")
	if err := os.WriteFile(library, []byte("PRIVATE FUNCTION Hidden()\nEND\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	source := `FUNCTION Main()
INT unusedValue;
Hidden();
UserCreate();
END`
	if err := os.WriteFile(caller, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if status := run([]string{directory}, &stdout, &stderr); status == 0 {
		t.Fatal("run() returned success despite actionable diagnostics")
	}
	for _, want := range []string{
		"unused variable unusedValue",
		"call to Hidden is inaccessible because the function is PRIVATE",
		"call to obsolete built-in UserCreate",
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("missing diagnostic %q in %q", want, stdout.String())
		}
	}
	if stderr.Len() != 0 {
		t.Fatalf("unexpected stderr: %q", stderr.String())
	}
}

func TestRunOptionalProjectCallArgumentTypeCheck(t *testing.T) {
	directory := t.TempDir()
	library := filepath.Join(directory, "Library.ci")
	caller := filepath.Join(directory, "Caller.ci")
	if err := os.WriteFile(library, []byte("FUNCTION Configure(STRING name, INT count)\nEND\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(caller, []byte("FUNCTION Main()\nConfigure(42, \"four\");\nEND\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	status := runWithOptions([]string{directory}, &stdout, &stderr, cicode.ValidationOptions{TypeChecking: true})
	if status == 0 {
		t.Fatal("runWithOptions() returned success for incompatible call arguments")
	}
	if !strings.Contains(stdout.String(), "argument 1 to Configure has incompatible NUMBER type for STRING") ||
		!strings.Contains(stdout.String(), "argument 2 to Configure has incompatible STRING type for INT") {
		t.Fatalf("missing call argument type diagnostics: %q", stdout.String())
	}
}

func TestRunOptionalAssignmentTypeCheck(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Main.ci")
	source := "FUNCTION Main()\nSTRING text = 42;\nINT count = \"four\";\nEND\n"
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	status := runWithOptions([]string{path}, &stdout, &stderr, cicode.ValidationOptions{
		TypeChecking: true,
	})
	if status == 0 {
		t.Fatal("runWithOptions() returned success for incompatible assignments")
	}
	if !strings.Contains(stdout.String(), "cannot assign NUMBER expression to STRING variable text") ||
		!strings.Contains(stdout.String(), "cannot assign STRING expression to INT variable count") {
		t.Fatalf("missing assignment type diagnostics: %q", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("unexpected stderr: %q", stderr.String())
	}
}

func TestRunOptionalUndeclaredNameCheck(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Main.ci")
	source := "FUNCTION Main()\nINT localValue;\nlocalValue;\nMissingName;\nEND\n"
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	status := runWithOptions([]string{path}, &stdout, &stderr, cicode.ValidationOptions{
		UnusedVariables: true,
		UndeclaredNames: true,
	})
	if status == 0 {
		t.Fatal("runWithOptions() returned success for an undeclared identifier")
	}
	if !strings.Contains(stdout.String(), "undeclared identifier MissingName") {
		t.Fatalf("missing undeclared-name diagnostic: %q", stdout.String())
	}
	if strings.Contains(stdout.String(), "undeclared identifier localValue") {
		t.Fatalf("function-local variable was reported undeclared: %q", stdout.String())
	}
}

func TestRunEnablesOptionalStrictTypeAndStyleChecks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Main.ci")
	source := "FUNCTION Main()\nMYSTERY value;\nif ready then\nEND\nEND\n"
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	options := cicode.ValidationOptions{
		StrictTypes:     true,
		StyleChecks:     true,
		MaxLineLength:   120,
		MaxNestingDepth: 6,
		UnusedVariables: true,
	}
	if status := runWithOptions([]string{path}, &stdout, &stderr, options); status == 0 {
		t.Fatal("runWithOptions() returned success despite optional diagnostics")
	}
	for _, want := range []string{
		"unrecognized declaration type MYSTERY",
		"keyword should use uppercase spelling: if",
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("missing optional diagnostic %q in %q", want, stdout.String())
		}
	}
}

func TestRunChecksFilesAndSkipsExcludedDirectories(t *testing.T) {
	directory := t.TempDir()
	valid := filepath.Join(directory, "Main.ci")
	if err := os.WriteFile(valid, []byte("FUNCTION Main()\nEND\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, excluded := range []string{".hidden", "bin", "OBJ"} {
		path := filepath.Join(directory, excluded, "Bad.ci")
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("FUNCTION Broken()\nIF ready\nEND\nEND\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	var stdout, stderr bytes.Buffer
	if status := run([]string{directory}, &stdout, &stderr); status != 0 {
		t.Fatalf("run() returned %d for valid Cicode; stderr: %q", status, stderr.String())
	}
	if stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("unexpected output for valid Cicode: stdout %q, stderr %q", stdout.String(), stderr.String())
	}
}

func TestRunReportsInputErrors(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if status := run([]string{"missing.ci"}, &stdout, &stderr); status == 0 {
		t.Fatal("run() returned success for a missing input")
	}
	if !strings.Contains(stderr.String(), "missing.ci") {
		t.Fatalf("missing input error was not reported: %q", stderr.String())
	}
}

func TestRunUnmatchedGroupsReferencesAndResolvesProjectDeclarations(t *testing.T) {
	directory := t.TempDir()
	library := filepath.Join(directory, "Library.ci")
	caller := filepath.Join(directory, "Caller.ci")
	duplicate := filepath.Join(directory, "Duplicate.ci")
	if err := os.WriteFile(library, []byte("INT GlobalValue;\nFUNCTION KnownGlobal()\nEND\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	source := `FUNCTION Main()
INT localValue;
GlobalValue = localValue;
KnownGlobal();
UnknownCall();
unknowncall();
UnknownVar = 1;
END
FUNCTION Other()
localValue = 2;
END`
	if err := os.WriteFile(caller, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(duplicate, []byte("FUNCTION Main()\nlocalValue = 3;\nEND\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if status := runUnmatched([]string{directory}, &stdout, &stderr); status != 0 {
		t.Fatalf("runUnmatched() returned %d; stderr: %q", status, stderr.String())
	}
	output := stdout.String()
	for _, want := range []string{
		"UnknownCall: 2 reference(s), first at ",
		"UnknownVar: 1 reference(s), first at ",
		"localValue: 2 reference(s), first at ",
	} {
		if !strings.Contains(output, want) {
			t.Errorf("missing unmatched summary %q in %q", want, output)
		}
	}
	for _, resolved := range []string{"GlobalValue", "KnownGlobal"} {
		if strings.Contains(output, resolved) {
			t.Errorf("matched declaration %q reported as unmatched: %q", resolved, output)
		}
	}
	if strings.Contains(output, "unknowncall:") {
		t.Errorf("case-insensitive references were split into separate summaries: %q", output)
	}
	if stderr.Len() != 0 {
		t.Fatalf("unexpected stderr: %q", stderr.String())
	}
}

func TestRunUnmatchedExcludesStandardFunctions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Main.ci")
	source := "FUNCTION Main()\nAbs(-1);\nUnknownFunction();\nEND\n"
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if status := runUnmatched([]string{path}, &stdout, &stderr); status != 0 {
		t.Fatalf("runUnmatched() returned %d; stderr: %q", status, stderr.String())
	}
	if strings.Contains(stdout.String(), "Abs") || !strings.Contains(stdout.String(), "UnknownFunction") {
		t.Fatalf("standard/unmatched function results were incorrect: %q", stdout.String())
	}
}

func TestRunUnmatchedExcludesKnownAlarmProperties(t *testing.T) {
	collection := t.TempDir()
	project := filepath.Join(collection, "MainProject")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestDBF(t, filepath.Join(collection, "MASTER.DBF"), []testDBFColumn{
		{name: "NAME", size: 32},
		{name: "PATH", size: 240},
	}, [][]string{{"MainProject", project}})
	writeTestDBF(t, filepath.Join(project, "anaalm.DBF"), []testDBFColumn{
		{name: "TAG", size: 48},
	}, [][]string{{"KnownAlarm"}})

	source := filepath.Join(project, "Main.ci")
	if err := os.WriteFile(source, []byte(
		"FUNCTION Main()\nKnownAlarm.High;\nKnownAlarm.L;\nKnownAlarm.LL;\nHigh;\nEND\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if status := runUnmatched([]string{collection}, &stdout, &stderr); status != 0 {
		t.Fatalf("runUnmatched() returned %d; stderr: %q", status, stderr.String())
	}
	output := stdout.String()
	if !strings.Contains(output, "High: 1 reference(s)") {
		t.Fatalf("known .High property should not add to the standalone High reference: %q", output)
	}
	for _, property := range []string{"L:", "LL:"} {
		if strings.Contains(output, property) {
			t.Errorf("known alarm property %q was reported unmatched: %q", property, output)
		}
	}
	if stderr.Len() != 0 {
		t.Fatalf("unexpected stderr: %q", stderr.String())
	}
}

func TestRunUnmatchedExcludesKnownProjectTagExtensions(t *testing.T) {
	collection := t.TempDir()
	project := filepath.Join(collection, "MainProject")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	writeTestDBF(t, filepath.Join(collection, "MASTER.DBF"), []testDBFColumn{
		{name: "NAME", size: 32},
		{name: "PATH", size: 240},
	}, [][]string{{"MainProject", project}})
	writeTestDBF(t, filepath.Join(project, "variable.DBF"), []testDBFColumn{
		{name: "NAME", size: 32},
	}, [][]string{{"KnownTag"}})

	source := filepath.Join(project, "Main.ci")
	if err := os.WriteFile(source, []byte(
		"FUNCTION Main()\nKnownTag.vt;\nvt;\nEND\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if status := runUnmatched([]string{collection}, &stdout, &stderr); status != 0 {
		t.Fatalf("runUnmatched() returned %d; stderr: %q", status, stderr.String())
	}
	if got, want := stdout.String(), "vt: 1 reference(s), first at "+source+":3:1\n"; got != want {
		t.Fatalf("runUnmatched() output = %q, want %q", got, want)
	}
	if stderr.Len() != 0 {
		t.Fatalf("unexpected stderr: %q", stderr.String())
	}
}

func TestSourcePositionCountsUnicodeAndCRLF(t *testing.T) {
	line, column := sourcePosition("éx\r\nnext", len("éx\r\n"))
	if line != 2 || column != 1 {
		t.Fatalf("sourcePosition() = (%d, %d), want (2, 1)", line, column)
	}
}
