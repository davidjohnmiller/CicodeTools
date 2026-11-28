package cicode

import "testing"

func TestFormatSpacingAndBlockIndentation(t *testing.T) {
	source := "FUNCTION Main()\nIF value=1 THEN\nvalue=2;\nELSE\nvalue=3;\nEND\nEND"
	want := "FUNCTION Main()\n\tIF value = 1 THEN\n\t\tvalue = 2;\n\tELSE\n\t\tvalue = 3;\n\tEND\nEND\n"
	got := Format(source)
	if got != want {
		t.Fatalf("Format() = %q, want %q", got, want)
	}
	if formattedAgain := Format(got); formattedAgain != got {
		t.Fatalf("Format() is not idempotent: second result %q", formattedAgain)
	}
}

func TestFormatPreservesLiteralsAndComments(t *testing.T) {
	source := "FUNCTION Main()\nSTRING text=\"x=1; THEN\"; ! keep = spacing\ntext='a\\'b';\nEND"
	got := Format(source)
	want := "FUNCTION Main()\n\tSTRING text = \"x=1; THEN\"; ! keep = spacing\n\ttext = 'a\\'b';\nEND\n"
	if got != want {
		t.Fatalf("Format() = %q, want %q", got, want)
	}
}

func TestFormatPreservesMultilineBlockComments(t *testing.T) {
	source := "FUNCTION Main()\n/* keep\ncomment */\nEND"
	want := "FUNCTION Main()\n\t/* keep\ncomment */\nEND\n"
	if got := Format(source); got != want {
		t.Fatalf("Format() = %q, want %q", got, want)
	}
}

func TestFormatNormalizesWindowsLineEndings(t *testing.T) {
	source := "FUNCTION Main()\r\nINT value;\r\nEND\r\n"
	want := "FUNCTION Main()\n\tINT value;\nEND\n"
	if got := Format(source); got != want {
		t.Fatalf("Format() = %q, want %q", got, want)
	}
}

func TestFormatPreservesUnaryAndBinarySigns(t *testing.T) {
	source := "FUNCTION Main()\nvalue=-1;\nvalue=value-1;\nvalue=value*-1;\nEND"
	want := "FUNCTION Main()\n\tvalue = -1;\n\tvalue = value - 1;\n\tvalue = value * -1;\nEND\n"
	if got := Format(source); got != want {
		t.Fatalf("Format() = %q, want %q", got, want)
	}
}

func TestFormatNormalizesCicodeKeywordsTypesAndFunctionSpacing(t *testing.T) {
	source := "function Main()\nint pumpState;\nif pumpState=1 then\nreturnValue=pumpState;\nend\nend\n\nfunction helper(real speed)\nend"
	want := "FUNCTION Main()\n\tINT pumpState;\n\tIF pumpState = 1 THEN\n\t\treturnValue = pumpState;\n\tEND\nEND\n\nFUNCTION helper(REAL speed)\nEND\n"
	got := Format(source)
	if got != want {
		t.Fatalf("Format() = %q, want %q", got, want)
	}
	if formattedAgain := Format(got); formattedAgain != got {
		t.Fatalf("Format() is not idempotent: second result %q", formattedAgain)
	}
}

func TestFormatSeparatesTopLevelFunctionsAndPreservesStringCase(t *testing.T) {
	source := "function First()\nstring title=\"if pumpState then\";\nend\nfunction second()\nend"
	want := "FUNCTION First()\n\tSTRING title = \"if pumpState then\";\nEND\n\nFUNCTION second()\nEND\n"
	if got := Format(source); got != want {
		t.Fatalf("Format() = %q, want %q", got, want)
	}
}
