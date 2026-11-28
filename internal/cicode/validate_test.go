package cicode

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateAcceptsBalancedControlFlow(t *testing.T) {
	source := `FUNCTION Main()
IF ready THEN
WHILE active DO
RunTask();
END
ELSE
SELECT CASE mode
CASE 1:
StartTask();
CASE 2:
StopTask();
END SELECT
END
REPEAT
Tick();
UNTIL done
END`
	if diagnostics := Validate(source); len(diagnostics) != 0 {
		t.Fatalf("Validate() returned diagnostics for valid structure: %#v", diagnostics)
	}
}

func TestValidateReportsLexicalAndDelimiterErrors(t *testing.T) {
	stringDiagnostics := Validate("FUNCTION Main()\nSTRING value = \"unterminated")
	if !hasDiagnostic(stringDiagnostics, "unterminated string literal") {
		t.Errorf("missing unterminated-string diagnostic in %#v", stringDiagnostics)
	}
	delimiterDiagnostics := Validate("FUNCTION Main()\nCall([value);\nEND")
	if !hasDiagnostic(delimiterDiagnostics, "mismatched closing delimiter )") {
		t.Errorf("missing mismatched-delimiter diagnostic in %#v", delimiterDiagnostics)
	}
}

func TestValidateReportsUnclosedBlocksAndUnterminatedComments(t *testing.T) {
	source := "FUNCTION Main()\nIF ready THEN\n/* comment"
	diagnostics := Validate(source)
	for _, message := range []string{"unterminated block comment", "unclosed IF block", "unclosed FUNCTION block"} {
		if !hasDiagnostic(diagnostics, message) {
			t.Errorf("missing diagnostic %q in %#v", message, diagnostics)
		}
	}
}

func TestValidateIgnoresKeywordsInsideCommentsAndStrings(t *testing.T) {
	source := `FUNCTION Main()
STRING value = "END IF";
// ENDIF
! END
END`
	if diagnostics := Validate(source); len(diagnostics) != 0 {
		t.Fatalf("Validate() returned diagnostics for keywords in comments/strings: %#v", diagnostics)
	}
}

func TestValidateHandlesCicodePathAndDoubledQuoteStrings(t *testing.T) {
	source := `FUNCTION Main()
STRING path = "C:\" + file;
STRING quote = "say ""hello""";
STRING escapedQuote = "^"quoted^"";
END`
	if diagnostics := Validate(source); len(diagnostics) != 0 {
		t.Fatalf("Validate() returned diagnostics for Cicode strings: %#v", diagnostics)
	}
}

func TestValidateReportsMismatchedBlockCloser(t *testing.T) {
	source := "FUNCTION Main()\nIF ready THEN\nENDWHILE\nEND"
	diagnostics := Validate(source)
	if !hasDiagnostic(diagnostics, "ENDWHILE does not match IF block") {
		t.Fatalf("missing mismatched-block diagnostic: %#v", diagnostics)
	}
}

func TestValidateHandlesSelectCaseLabelsAndEndSelect(t *testing.T) {
	source := `FUNCTION Main()
SELECT CASE mode
CASE 1:
StartTask();
CASE 2:
StopTask();
END SELECT
END`
	if diagnostics := Validate(source); len(diagnostics) != 0 {
		t.Fatalf("Validate() returned diagnostics for SELECT CASE: %#v", diagnostics)
	}
}

func TestValidateDoesNotJoinEndWithNextLineKeyword(t *testing.T) {
	source := `FUNCTION Main()
IF first THEN
END
IF second THEN
END
END`
	if diagnostics := Validate(source); len(diagnostics) != 0 {
		t.Fatalf("Validate() joined END with a keyword on the next line: %#v", diagnostics)
	}
}

func TestValidateReportsMissingBlockHeaderKeywords(t *testing.T) {
	tests := []struct {
		name    string
		source  string
		message string
	}{
		{name: "if then", source: "FUNCTION Main()\nIF ready\nEND\nEND", message: "IF is missing THEN"},
		{name: "while do", source: "FUNCTION Main()\nWHILE ready\nEND\nEND", message: "WHILE is missing DO"},
		{name: "for to", source: "FUNCTION Main()\nFOR index = 0 DO\nEND\nEND", message: "FOR is missing TO"},
		{name: "for do", source: "FUNCTION Main()\nFOR index = 0 TO 2\nEND\nEND", message: "FOR is missing DO"},
		{name: "select case", source: "FUNCTION Main()\nSELECT mode\nEND SELECT\nEND", message: "SELECT is missing CASE"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if diagnostics := Validate(test.source); !hasDiagnostic(diagnostics, test.message) {
				t.Fatalf("missing diagnostic %q in %#v", test.message, diagnostics)
			}
		})
	}
}

func TestValidateChecksControlFlowExpressions(t *testing.T) {
	valid := "FUNCTION Main()\nIF ready AND count > 0 THEN\nWHILE values[index + 1] <> 0 DO\nEND\nEND\nEND"
	if diagnostics := Validate(valid); len(diagnostics) != 0 {
		t.Fatalf("Validate() rejected valid control expressions: %#v", diagnostics)
	}
	invalid := "FUNCTION Main()\nIF ready AND THEN\nEND\nEND"
	if diagnostics := Validate(invalid); !hasDiagnostic(diagnostics, "invalid if condition") {
		t.Fatalf("missing invalid IF condition diagnostic: %#v", diagnostics)
	}
}

func TestValidateChecksAssignmentAndReturnExpressions(t *testing.T) {
	valid := "FUNCTION Main()\nINT value;\nvalue = Add(1, 2 * 3);\nRETURN value;\nEND"
	if diagnostics := Validate(valid); len(diagnostics) != 0 {
		t.Fatalf("Validate() rejected valid assignment/return expressions: %#v", diagnostics)
	}
	invalid := "FUNCTION Main()\nvalue = 1 + ;\nRETURN Add(value, );\nEND"
	diagnostics := Validate(invalid)
	for _, message := range []string{"invalid assignment expression", "invalid RETURN expression"} {
		if !hasDiagnostic(diagnostics, message) {
			t.Errorf("missing %q diagnostic: %#v", message, diagnostics)
		}
	}
}

func TestValidateChecksProjectFunctionArgumentCounts(t *testing.T) {
	source := `FUNCTION Configure(INT mode, STRING name = "", INT retries = 0)
END
FUNCTION Main()
	Configure(1);
	Configure(1, "pump", Max(1, 2));
	Configure();
	Configure(1, "pump", 2, 3);
END`
	diagnostics := Validate(source)
	if len(diagnostics) != 2 {
		t.Fatalf("got %d diagnostics, want two call-arity warnings: %#v", len(diagnostics), diagnostics)
	}
	for _, diagnostic := range diagnostics {
		if diagnostic.Code != "cicode.call.argument-count" || diagnostic.Severity != DiagnosticWarning {
			t.Errorf("unexpected call-arity diagnostic metadata: %#v", diagnostic)
		}
	}
	if !hasDiagnostic(diagnostics, "call to Configure has 0 arguments; function accepts 1 to 3") ||
		!hasDiagnostic(diagnostics, "call to Configure has 4 arguments; function accepts 1 to 3") {
		t.Fatalf("unexpected call-arity messages: %#v", diagnostics)
	}
}

func TestValidateWithFunctionsChecksUnambiguousProjectCalls(t *testing.T) {
	functions := Parse("FUNCTION Configure(INT mode)\nEND").Functions
	source := "FUNCTION Main()\nConfigure();\nEND"
	diagnostics := ValidateWithFunctions(source, functions)
	if len(diagnostics) != 1 || diagnostics[0].Code != "cicode.call.argument-count" {
		t.Fatalf("got %#v, want one cross-file call-arity diagnostic", diagnostics)
	}

	ambiguous := append(functions, Parse("FUNCTION CONFIGURE(INT mode, INT retries)\nEND").Functions...)
	if diagnostics := ValidateWithFunctions(source, ambiguous); len(diagnostics) != 0 {
		t.Fatalf("reported a call with ambiguous project declarations: %#v", diagnostics)
	}
}

func TestValidateReportsUnusedLocalVariablesWhenEnabled(t *testing.T) {
	source := `FUNCTION Main()
INT usedValue, unusedValue;
usedValue = 1;
RETURN usedValue;
END`
	diagnostics := ValidateWithOptions(source, ValidationOptions{UnusedVariables: true})
	if len(diagnostics) != 1 || diagnostics[0].Code != "cicode.variable.unused" ||
		diagnostics[0].Severity != DiagnosticWarning || !strings.Contains(diagnostics[0].Message, "unusedValue") {
		t.Fatalf("got %#v, want one warning for unusedValue", diagnostics)
	}
}

func TestValidateReportsDuplicateFunctionDefinitions(t *testing.T) {
	source := "FUNCTION Configure()\nEND\nFUNCTION configure()\nEND"
	diagnostics := Validate(source)
	if len(diagnostics) != 1 || diagnostics[0].Code != "cicode.declaration.duplicate-function" ||
		diagnostics[0].Severity != DiagnosticError {
		t.Fatalf("got %#v, want one duplicate-definition error", diagnostics)
	}

	projectFunctions := Parse("FUNCTION CONFIGURE()\nEND").Functions
	diagnostics = ValidateWithFunctions("FUNCTION Configure()\nEND", projectFunctions)
	if len(diagnostics) != 1 || diagnostics[0].Code != "cicode.declaration.duplicate-function" {
		t.Fatalf("got %#v, want one cross-file duplicate-definition diagnostic", diagnostics)
	}

	diagnostics = Validate("FUNCTION Main()\nINT value;\nINT VALUE;\nEND")
	if len(diagnostics) != 1 || diagnostics[0].Code != "cicode.declaration.duplicate-variable" {
		t.Fatalf("got %#v, want one case-insensitive duplicate-variable diagnostic", diagnostics)
	}
}

func TestValidateReportsCallsToPrivateProjectFunctions(t *testing.T) {
	privateFunction := Parse("PRIVATE INT FUNCTION Configure()\nEND").Functions
	if len(privateFunction) != 1 || !privateFunction[0].Private {
		t.Fatalf("PRIVATE modifier was not retained: %#v", privateFunction)
	}
	caller := "FUNCTION Main()\nConfigure();\nEND"
	diagnostics := ValidateWithFunctions(caller, privateFunction)
	if len(diagnostics) != 1 || diagnostics[0].Code != "cicode.visibility.private-function" {
		t.Fatalf("got %#v, want one inaccessible-function warning", diagnostics)
	}

	localSource := "PRIVATE FUNCTION Configure()\nEND\nFUNCTION Main()\nConfigure();\nEND"
	if diagnostics := Validate(localSource); len(diagnostics) != 0 {
		t.Fatalf("same-file call to PRIVATE function was reported: %#v", diagnostics)
	}
}

func TestValidateReportsObsoleteBuiltInCalls(t *testing.T) {
	source := "FUNCTION Main()\nOldName();\nEND"
	options := ValidationOptions{
		ObsoleteFunctions: map[string]string{"OLDNAME": "Use NewName function instead."},
	}
	diagnostics := ValidateWithOptions(source, options)
	if len(diagnostics) != 1 || diagnostics[0].Code != "cicode.call.obsolete-built-in" ||
		!strings.Contains(diagnostics[0].Message, "NewName") {
		t.Fatalf("got %#v, want one actionable obsolete-built-in warning", diagnostics)
	}
	shadowed := "FUNCTION OldName()\nEND\nFUNCTION Main()\nOldName();\nEND"
	if diagnostics := ValidateWithOptions(shadowed, options); len(diagnostics) != 0 {
		t.Fatalf("project function shadowing an obsolete built-in was warned: %#v", diagnostics)
	}
}

func TestValidateOptionalStrictTypeAndStyleChecks(t *testing.T) {
	source := "FUNCTION Main()\n  mYsTyPe value;\n\tif ready then\n\t\tif done then\n\t\t\tRun();\n\t\tend\n\tend\nEND\n"
	strictTypes := ValidateWithOptions(source, ValidationOptions{StrictTypes: true})
	if !hasDiagnostic(strictTypes, "unrecognized declaration type mYsTyPe") {
		t.Fatalf("missing strict unknown-type diagnostic: %#v", strictTypes)
	}

	style := ValidateWithOptions(source, ValidationOptions{
		StyleChecks:     true,
		MaxLineLength:   10,
		MaxNestingDepth: 1,
	})
	for _, code := range []string{
		"cicode.style.mixed-indentation",
		"cicode.style.keyword-case",
		"cicode.style.line-length",
		"cicode.style.nesting-depth",
	} {
		found := false
		for _, diagnostic := range style {
			if diagnostic.Code == code {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("missing style diagnostic %s: %#v", code, style)
		}
	}
}

func TestValidateSkipsAmbiguousIncompleteExternalAndMalformedCalls(t *testing.T) {
	source := `FUNCTION Run(INT value)
END
FUNCTION RUN(INT value, INT other)
END
FUNCTION Incomplete(INT value,
FUNCTION Main()
	Run();
	Incomplete();
	ExternalFunction();
	Run(,);
	STRING text = "Run()";
	// Run()
END`
	for _, diagnostic := range Validate(source) {
		if diagnostic.Code == "cicode.call.argument-count" {
			t.Fatalf("validator reported a call without an unambiguous complete signature: %#v", diagnostic)
		}
	}
}

func TestValidateSkipsShadowedVariablesAndObjectMethods(t *testing.T) {
	source := `FUNCTION Configure(INT value)
END
FUNCTION Main()
	INT Configure;
	Configure();
	panel.Configure();
END`
	if diagnostics := Validate(source); len(diagnostics) != 0 {
		t.Fatalf("validator reported a shadowed or object-method call: %#v", diagnostics)
	}
}

func TestValidateChecksELSIFCondition(t *testing.T) {
	valid := "FUNCTION Main()\nIF ready THEN\nRun();\nELSIF count > 0 THEN\nRun();\nEND\nEND"
	if diagnostics := Validate(valid); len(diagnostics) != 0 {
		t.Fatalf("Validate() rejected a valid ELSIF condition: %#v", diagnostics)
	}
	invalid := "FUNCTION Main()\nIF ready THEN\nELSIF ready AND THEN\nEND\nEND"
	if diagnostics := Validate(invalid); !hasDiagnostic(diagnostics, "invalid elsif condition") {
		t.Fatalf("missing invalid ELSIF condition diagnostic: %#v", diagnostics)
	}
}

func TestValidateCallArgumentTypesReportsProjectMismatch(t *testing.T) {
	functions := Parse("FUNCTION Configure(STRING name, INT count)\nEND").Functions
	diagnostics := ValidateWithOptions("FUNCTION Main()\nConfigure(42, \"four\");\nEND",
		ValidationOptions{
			ProjectFunctions: functions,
			TypeChecking:     true,
		})
	if !hasDiagnostic(diagnostics, "argument 1 to Configure has incompatible NUMBER type for STRING") ||
		!hasDiagnostic(diagnostics, "argument 2 to Configure has incompatible STRING type for INT") {
		t.Fatalf("missing project call argument type diagnostics: %#v", diagnostics)
	}
}

func TestValidateAssignmentTypesReportsClearMismatches(t *testing.T) {
	source := `FUNCTION Main()
STRING text = 42;
INT count = "four";
STRING okay = "ready";
count = 3;
END`
	diagnostics := ValidateWithOptions(source, ValidationOptions{TypeChecking: true})
	if len(diagnostics) != 2 {
		t.Fatalf("got %#v, want two assignment type warnings", diagnostics)
	}
	if !hasDiagnostic(diagnostics, "cannot assign NUMBER expression to STRING variable text") ||
		!hasDiagnostic(diagnostics, "cannot assign STRING expression to INT variable count") {
		t.Fatalf("missing assignment type diagnostics: %#v", diagnostics)
	}
}

func TestValidateUndeclaredNamesUsesLocalProjectAndDottedScope(t *testing.T) {
	source := `FUNCTION Main()
INT localValue;
localValue;
ProjectTag.v;
KnownCall();
END
`
	options := ValidationOptions{
		UndeclaredNames: true,
		KnownNames: map[string]struct{}{
			"PROJECTTAG": {},
			"KNOWNCALL":  {},
		},
	}
	diagnostics := ValidateWithOptions(source, options)
	if hasDiagnostic(diagnostics, "undeclared identifier") {
		t.Fatalf("known local or dotted names were reported as undeclared: %#v", diagnostics)
	}

	diagnostics = ValidateWithOptions("FUNCTION Main()\nMissingName;\nEND\n", options)
	if !hasDiagnostic(diagnostics, "undeclared identifier MissingName") {
		t.Fatalf("missing undeclared-name diagnostic: %#v", diagnostics)
	}
}

func hasDiagnostic(diagnostics []Diagnostic, message string) bool {
	for _, diagnostic := range diagnostics {
		if strings.Contains(diagnostic.Message, message) {
			return true
		}
	}
	return false
}

func TestValidateSampleCorpus(t *testing.T) {
	root := filepath.Join("..", "..", "samples")
	sampleFiles, _ := filepath.Glob(filepath.Join(root, "*", "*.ci"))
	if len(sampleFiles) == 0 {
		t.Skip("sample corpus is not included in this checkout")
	}
	failures := make([]string, 0)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(path), ".ci") {
			return nil
		}
		source, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if diagnostics := Validate(string(source)); len(diagnostics) != 0 {
			details := make([]string, 0, 4)
			sourceLines := strings.Split(string(source), "\n")
			for _, diagnostic := range diagnostics[:min(4, len(diagnostics))] {
				line, _ := PositionAt(string(source), diagnostic.Span.Start)
				lineText := ""
				if line < len(sourceLines) {
					lineText = strings.TrimSpace(sourceLines[line])
				}
				details = append(details, fmt.Sprintf("%d %s: %s", line+1, diagnostic.Message, lineText))
			}
			failures = append(failures, fmt.Sprintf("%s: %d diagnostics: %s", path, len(diagnostics), strings.Join(details, "; ")))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(failures) != 0 {
		if len(failures) > 12 {
			failures = failures[:12]
		}
		t.Fatalf("validator reported false positives in sample corpus:\n%s", strings.Join(failures, "\n"))
	}
}
