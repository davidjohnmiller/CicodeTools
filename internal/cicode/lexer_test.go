package cicode

import "testing"

func TestLexPreservesKindsSpansAndCicodeBoundaries(t *testing.T) {
	source := "name := 12\r\n! note\r\nvalue=\"a^\"b\""
	tokens, diagnostics := lex(source)
	if len(diagnostics) != 0 {
		t.Fatalf("lex() returned diagnostics: %#v", diagnostics)
	}
	want := []struct {
		kind        tokenKind
		text        string
		newlines    int
		lineComment bool
	}{
		{kind: tokenIdentifier, text: "name"},
		{kind: tokenWhitespace, text: " ", newlines: 0},
		{kind: tokenOperator, text: ":="},
		{kind: tokenWhitespace, text: " ", newlines: 0},
		{kind: tokenNumber, text: "12"},
		{kind: tokenWhitespace, text: "\r\n", newlines: 1},
		{kind: tokenComment, text: "! note", lineComment: true},
		{kind: tokenWhitespace, text: "\r\n", newlines: 1},
		{kind: tokenIdentifier, text: "value"},
		{kind: tokenOperator, text: "="},
		{kind: tokenString, text: `"a^"b"`},
	}
	if len(tokens) != len(want) {
		t.Fatalf("lex() returned %d tokens, want %d: %#v", len(tokens), len(want), tokens)
	}
	for index, expected := range want {
		item := tokens[index]
		if item.kind != expected.kind || item.text != expected.text || item.newlines != expected.newlines || item.lineComment != expected.lineComment {
			t.Errorf("token %d = %#v, want kind=%d text=%q newlines=%d lineComment=%v", index, item, expected.kind, expected.text, expected.newlines, expected.lineComment)
		}
		if item.span.End-item.span.Start != len(item.text) || source[item.span.Start:item.span.End] != item.text {
			t.Errorf("token %d span %#v does not cover its source text %q", index, item.span, item.text)
		}
	}
}

func TestLexReportsUnterminatedStringsAndComments(t *testing.T) {
	for _, test := range []struct {
		source  string
		message string
	}{
		{source: `STRING value = "unfinished`, message: "unterminated string literal"},
		{source: "/* unfinished", message: "unterminated block comment"},
	} {
		_, diagnostics := lex(test.source)
		if len(diagnostics) != 1 || diagnostics[0].Message != test.message {
			t.Errorf("lex(%q) diagnostics = %#v, want %q", test.source, diagnostics, test.message)
		}
	}
}

func TestLexScansDecimalAndExponentNumbers(t *testing.T) {
	tokens, diagnostics := lex("0.6 + 1.25e-3")
	if len(diagnostics) != 0 {
		t.Fatalf("lex() returned diagnostics: %#v", diagnostics)
	}
	numbers := make([]string, 0, 2)
	for _, item := range tokens {
		if item.kind == tokenNumber {
			numbers = append(numbers, item.text)
		}
	}
	if len(numbers) != 2 || numbers[0] != "0.6" || numbers[1] != "1.25e-3" {
		t.Fatalf("numeric tokens = %#v, want [0.6 1.25e-3]", numbers)
	}
}

func TestLexScansHexadecimalNumbers(t *testing.T) {
	tokens, diagnostics := lex("mask = 0x0001")
	if len(diagnostics) != 0 {
		t.Fatalf("lex() returned diagnostics: %#v", diagnostics)
	}
	if tokens[len(tokens)-1].kind != tokenNumber || tokens[len(tokens)-1].text != "0x0001" {
		t.Fatalf("last token = %#v, want hexadecimal number 0x0001", tokens[len(tokens)-1])
	}
}
