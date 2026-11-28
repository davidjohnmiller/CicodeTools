package cicode

import (
	"strings"
	"testing"
)

func TestParseRetainsDeclarationAndFunctionTypes(t *testing.T) {
	document := Parse("PRIVATE STRING FUNCTION CreateMeter(OBJECT meter, INT count)\nSTRING text = \"ready\";\nEND")
	if document.Symbols[0].Kind != Function || document.Symbols[0].Type != "" {
		t.Fatalf("unexpected function symbol type metadata: %#v", document.Symbols[0])
	}
	if document.Symbols[1].Name != "meter" || document.Symbols[1].Type != "OBJECT" {
		t.Fatalf("parameter type was not retained: %#v", document.Symbols[1])
	}
	if document.Symbols[2].Name != "count" || document.Symbols[2].Type != "INT" {
		t.Fatalf("parameter type was not retained: %#v", document.Symbols[2])
	}
	if document.Symbols[3].Name != "text" || document.Symbols[3].Type != "STRING" {
		t.Fatalf("local variable type was not retained: %#v", document.Symbols[3])
	}
	if len(document.Functions) != 1 || document.Functions[0].Type != "STRING" {
		t.Fatalf("function return type was not retained: %#v", document.Functions)
	}
	if len(document.Functions[0].ParameterTypes) != 2 ||
		document.Functions[0].ParameterTypes[0] != "OBJECT" ||
		document.Functions[0].ParameterTypes[1] != "INT" {
		t.Fatalf("function parameter types were not retained: %#v", document.Functions[0].ParameterTypes)
	}
}

func TestParseDeclarationsAndReferences(t *testing.T) {
	source := `FUNCTION StartTask(INT nCount)
INT nIndex;
nIndex = nCount;
RunTask(nIndex);
END`
	document := Parse(source)

	if len(document.Symbols) != 3 {
		t.Fatalf("got %d symbols, want function and two variables: %#v", len(document.Symbols), document.Symbols)
	}
	if document.Symbols[0].Name != "StartTask" || document.Symbols[0].Kind != Function {
		t.Fatalf("unexpected function symbol: %#v", document.Symbols[0])
	}
	if document.Symbols[1].Name != "nCount" || document.Symbols[1].Scope != "StartTask" {
		t.Fatalf("unexpected parameter symbol: %#v", document.Symbols[1])
	}
	if document.Symbols[2].Name != "nIndex" || document.Symbols[2].Scope != "StartTask" {
		t.Fatalf("unexpected local symbol: %#v", document.Symbols[2])
	}
	if len(document.References) != 4 {
		t.Fatalf("got %d references, want 4: %#v", len(document.References), document.References)
	}
	if document.References[0].Name != "nIndex" || document.References[1].Name != "nCount" || document.References[2].Name != "RunTask" {
		t.Fatalf("unexpected reference order: %#v", document.References)
	}
}

func TestParseIgnoresCommentsAndStrings(t *testing.T) {
	source := `! FUNCTION Fake()
// FUNCTION AlsoFake()
/* FUNCTION NotAFunction() */
FUNCTION Real()
STRING sText = "FUNCTION StringFake()";
END`
	document := Parse(source)
	if len(document.Symbols) != 2 || document.Symbols[0].Name != "Real" || document.Symbols[1].Name != "sText" {
		t.Fatalf("unexpected symbols: %#v", document.Symbols)
	}
}

func TestParseSizedStringAndGlobalAfterFunction(t *testing.T) {
	source := "FUNCTION Start()\nEND\nSTRING * 80 Message;\nMessage = \"ready\";"
	document := Parse(source)
	if len(document.Symbols) != 2 {
		t.Fatalf("got %d symbols, want function and global variable: %#v", len(document.Symbols), document.Symbols)
	}
	if document.Symbols[1].Name != "Message" || document.Symbols[1].Scope != "" {
		t.Fatalf("unexpected global variable: %#v", document.Symbols[1])
	}
}

func TestParseCicodeWordOperatorsAsKeywords(t *testing.T) {
	document := Parse(`FUNCTION Operators()
result = left BITAND right;
result = left BITOR right;
result = left BITXOR right;
result = days MOD 7;
IF value IS > 0 THEN
	result = 1;
END
END`)
	operators := map[string]struct{}{
		"BITAND": {}, "BITOR": {}, "BITXOR": {}, "MOD": {}, "IS": {},
	}
	for _, reference := range document.References {
		word := strings.ToUpper(reference.Name)
		if _, isOperator := operators[word]; isOperator {
			t.Errorf("Cicode operator %q was recorded as a reference", reference.Name)
		}
	}
}

func TestParseSelectCaseLeavesFollowingDeclarationAtFileScope(t *testing.T) {
	source := `FUNCTION SelectScoped()
SELECT CASE nValue
CASE 1
	result = 1;
CASE 2
	result = 2;
END SELECT
END
STRING myGlobal;
myGlobal = "ready";`
	document := Parse(source)
	var global *Symbol
	for index := range document.Symbols {
		if document.Symbols[index].Name == "myGlobal" {
			global = &document.Symbols[index]
			break
		}
	}
	if global == nil || global.Scope != "" {
		t.Fatalf("following declaration was not parsed at file scope: %#v", document.Symbols)
	}
	for _, reference := range document.References {
		if reference.Name == "myGlobal" && reference.Scope != "" {
			t.Fatalf("following global reference retained function scope: %#v", reference)
		}
	}
	if scope := ScopeAt(source, strings.Index(source, "myGlobal =")); scope != "" {
		t.Fatalf("ScopeAt returned %q after END SELECT and function END", scope)
	}
}

func TestParseKeepsFunctionScopeAfterSeparateEndAndSelectStatements(t *testing.T) {
	source := `FUNCTION Main()
IF outer THEN
	IF inner THEN
	END
	SELECT mode
	CASE 1
		IF nested THEN
		END
	END SELECT
END
after = 1;
END`
	document := Parse(source)

	found := false
	for _, reference := range document.References {
		if reference.Name == "after" {
			found = true
			if reference.Scope != "Main" {
				t.Fatalf("reference after SELECT lost function scope: %#v", reference)
			}
		}
	}
	if !found {
		t.Fatal("reference after SELECT was not parsed")
	}
	if scope := ScopeAt(source, strings.Index(source, "after =")); scope != "Main" {
		t.Fatalf("ScopeAt returned %q after separate END and SELECT statements, want Main", scope)
	}
}

func TestDottedIdentifierHelpers(t *testing.T) {
	source := "Plant.Area.PV.vt"
	offset := strings.Index(source, "PV") + 1
	segments, segmentIndex, span, ok := DottedIdentifierAt(source, offset)
	if !ok || strings.Join(segments, ".") != source || segmentIndex != 2 ||
		source[span.Start:span.End] != source {
		t.Fatalf("unexpected dotted identifier at tag item: segments=%v index=%d span=%#v ok=%v", segments, segmentIndex, span, ok)
	}
	identifiers := DottedIdentifiers("Plant.Area.PV.vt + Tag.v")
	if len(identifiers) != 2 || strings.Join(identifiers[0].Segments, ".") != "Plant.Area.PV.vt" ||
		strings.Join(identifiers[1].Segments, ".") != "Tag.v" ||
		len(identifiers[0].SegmentSpans) != len(identifiers[0].Segments) {
		t.Fatalf("unexpected dotted identifier list: %#v", identifiers)
	}
	for index, span := range identifiers[0].SegmentSpans {
		if got, want := "Plant.Area.PV.vt"[span.Start:span.End], identifiers[0].Segments[index]; got != want {
			t.Errorf("segment span %d = %q, want %q", index, got, want)
		}
	}
	completionSource := "Plant.Area.P"
	parent, ok := DottedPrefixAt(completionSource, len(completionSource))
	if !ok || parent != "Plant.Area" {
		t.Fatalf("dotted completion parent = %q, ok=%v", parent, ok)
	}
}

func TestPositionAtUsesUTF16Characters(t *testing.T) {
	source := "a😀b\nc"
	line, character := PositionAt(source, len("a😀"))
	if line != 0 || character != 3 {
		t.Fatalf("got position (%d, %d), want (0, 3)", line, character)
	}
	line, character = PositionAt(source, len(source))
	if line != 1 || character != 1 {
		t.Fatalf("got position (%d, %d), want (1, 1)", line, character)
	}
	if offset := OffsetAt(source, 0, 3); offset != len("a😀") {
		t.Fatalf("got offset %d, want %d", offset, len("a😀"))
	}
}

func TestPositionAtAndOffsetAtIgnoreCRLFCarriageReturn(t *testing.T) {
	source := "a😀b\r\nc"
	line, character := PositionAt(source, len("a😀b\r"))
	if line != 0 || character != 4 {
		t.Fatalf("got position (%d, %d) before LF, want (0, 4)", line, character)
	}
	if offset := OffsetAt(source, 0, 4); offset != len("a😀b") {
		t.Fatalf("got offset %d at end of CRLF line, want %d", offset, len("a😀b"))
	}
	line, character = PositionAt(source, len("a😀b\r\n"))
	if line != 1 || character != 0 {
		t.Fatalf("got position (%d, %d) after CRLF, want (1, 0)", line, character)
	}
}

func TestCompletionPrefixAndScope(t *testing.T) {
	source := "FUNCTION Main()\nINT target;\ntar\nEND\n// target"
	offset := len("FUNCTION Main()\nINT target;\ntar")
	prefix, span, ok := CompletionPrefixAt(source, offset)
	if !ok || prefix != "tar" || source[span.Start:span.End] != "tar" {
		t.Fatalf("got prefix %q and span %q, want tar", prefix, source[span.Start:span.End])
	}
	if scope := ScopeAt(source, offset); scope != "Main" {
		t.Fatalf("got scope %q, want Main", scope)
	}
	commentOffset := len(source) - len("target") + 3
	if _, _, ok := CompletionPrefixAt(source, commentOffset); ok {
		t.Fatal("completion position inside a comment was accepted")
	}
	stringSource := `FUNCTION Main()\nSTRING text = "target";\nEND`
	stringOffset := len(`FUNCTION Main()\nSTRING text = "tar`)
	if _, _, ok := CompletionPrefixAt(stringSource, stringOffset); ok {
		t.Fatal("completion position inside a string was accepted")
	}
	if scope := ScopeAt(source, len(source)); scope != "" {
		t.Fatalf("got file scope %q after function end, want empty", scope)
	}
}

func TestParseTypedFunctionsAndExtendedDeclarations(t *testing.T) {
	source := `MODULE STRING l_sName = "meter";
GLOBAL TIMESTAMP g_tsStart;
PRIVATE STRING FUNCTION CreateMeter(OBJECT CiMeter, TIMESTAMP tsEvent, INT nInterval = 0)
	OBJECT oPanes, oPane;
	QUALITY qQuality;
	TIMESTAMP tsDate, tsDefault;
	INT values[2][2];
	CiMeter = oPane;
ENDFUNCTION
INT FUNCTION Helper()
END`
	document := Parse(source)

	want := []struct {
		name  string
		kind  SymbolKind
		scope string
	}{
		{name: "l_sName", kind: Variable, scope: ""},
		{name: "g_tsStart", kind: Variable, scope: ""},
		{name: "CreateMeter", kind: Function},
		{name: "CiMeter", kind: Variable, scope: "CreateMeter"},
		{name: "tsEvent", kind: Variable, scope: "CreateMeter"},
		{name: "nInterval", kind: Variable, scope: "CreateMeter"},
		{name: "oPanes", kind: Variable, scope: "CreateMeter"},
		{name: "oPane", kind: Variable, scope: "CreateMeter"},
		{name: "qQuality", kind: Variable, scope: "CreateMeter"},
		{name: "tsDate", kind: Variable, scope: "CreateMeter"},
		{name: "tsDefault", kind: Variable, scope: "CreateMeter"},
		{name: "values", kind: Variable, scope: "CreateMeter"},
		{name: "Helper", kind: Function},
	}
	if len(document.Symbols) != len(want) {
		t.Fatalf("got %d symbols, want %d: %#v", len(document.Symbols), len(want), document.Symbols)
	}
	for index, expected := range want {
		got := document.Symbols[index]
		if got.Name != expected.name || got.Kind != expected.kind || got.Scope != expected.scope {
			t.Fatalf("symbol %d = %#v, want name=%s kind=%d scope=%q", index, got, expected.name, expected.kind, expected.scope)
		}
	}
	for _, reference := range document.References {
		switch strings.ToUpper(reference.Name) {
		case "FUNCTION", "PRIVATE", "MODULE", "GLOBAL", "STRING", "OBJECT", "TIMESTAMP", "QUALITY", "INT":
			t.Fatalf("reserved word recorded as a reference: %#v", reference)
		}
	}
	if scope := ScopeAt(source, strings.Index(source, "oPane;")); scope != "CreateMeter" {
		t.Fatalf("got scope %q inside typed function, want CreateMeter", scope)
	}
	if scope := ScopeAt(source, len(source)); scope != "" {
		t.Fatalf("got file scope %q after ENDFUNCTION, want empty", scope)
	}
}

func TestParseIncompleteInitializerDoesNotConsumeNextLineDeclaration(t *testing.T) {
	document := Parse("FUNCTION Main()\nINT value = Call(\nINT next;\n")
	if len(document.Symbols) != 3 {
		t.Fatalf("got %d symbols, want function and both variables: %#v", len(document.Symbols), document.Symbols)
	}
	if document.Symbols[1].Name != "value" || document.Symbols[2].Name != "next" {
		t.Fatalf("unexpected declarations after incomplete initializer: %#v", document.Symbols)
	}
}

func TestParseRetainsDuplicateDeclarationsAndFunctionScope(t *testing.T) {
	document := Parse("FUNCTION Work()\nINT value;\nEND\nFUNCTION WORK()\nINT value;\nEND")
	if len(document.Symbols) != 4 {
		t.Fatalf("got %d symbols, want both functions and locals: %#v", len(document.Symbols), document.Symbols)
	}
	if document.Symbols[0].Name != "Work" || document.Symbols[1].Scope != "Work" ||
		document.Symbols[2].Name != "WORK" || document.Symbols[3].Scope != "WORK" {
		t.Fatalf("duplicate declaration scopes were not preserved: %#v", document.Symbols)
	}
}

func TestParseFunctionParameterMetadata(t *testing.T) {
	source := `INT FUNCTION Calculate(
	INT first,
	REAL second = 1.0,
	STRING * 80 label = ""
)
END
FUNCTION BackgroundTask
END
FUNCTION Incomplete(INT value,
`
	document := Parse(source)
	if len(document.Functions) != 3 {
		t.Fatalf("got %d function declarations, want 3: %#v", len(document.Functions), document.Functions)
	}
	calculate := document.Functions[0]
	if calculate.Name != "Calculate" || !calculate.HasParameterList || !calculate.Complete ||
		calculate.Parameters != 3 || calculate.RequiredParameters != 1 {
		t.Fatalf("unexpected Calculate signature metadata: %#v", calculate)
	}
	if strings.Join(calculate.ParameterLabels, "|") != "INT first|REAL second|STRING * 80 label" {
		t.Fatalf("unexpected parsed parameter labels: %#v", calculate.ParameterLabels)
	}
	if document.Functions[1].Name != "BackgroundTask" || document.Functions[1].HasParameterList {
		t.Fatalf("unexpected parameterless function metadata: %#v", document.Functions[1])
	}
	if document.Functions[2].Complete {
		t.Fatalf("incomplete signature was marked complete: %#v", document.Functions[2])
	}
}

func TestParseToleratesMalformedAndIncompleteSource(t *testing.T) {
	for _, source := range []string{
		"FUNCTION\nINT",
		"FUNCTION Main(\nINT value =",
		"FUNCTION First()\nIF ready THEN\nFUNCTION Second(\nINT value",
		"/* unterminated comment",
	} {
		_ = Parse(source)
	}
}

func TestCallContextAtHandlesNestedCallsAndStrings(t *testing.T) {
	source := `Outer(first, Inner("a,b", second), third`
	name, argument := CallContextAt(source, len(source))
	if name != "Outer" || argument != 2 {
		t.Fatalf("got call %q argument %d, want Outer argument 2", name, argument)
	}
	innerOffset := len(`Outer(first, Inner("a,b", second`)
	name, argument = CallContextAt(source, innerOffset)
	if name != "Inner" || argument != 1 {
		t.Fatalf("got call %q argument %d, want Inner argument 1", name, argument)
	}
	commentSource := "Outer(first, ! ignored,\n second"
	name, argument = CallContextAt(commentSource, len(commentSource))
	if name != "Outer" || argument != 1 {
		t.Fatalf("got call %q argument %d with comment, want Outer argument 1", name, argument)
	}
}
