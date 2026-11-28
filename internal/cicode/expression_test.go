package cicode

import "testing"

func TestValidExpressionSupportsCicodeExpressions(t *testing.T) {
	valid := []string{
		"value",
		"-1 + 2 * 3",
		"NOT ready OR enabled AND count >= 2",
		"(status BITAND mask) <> 0 OR enabled",
		"(value BITOR mask) BITXOR flags",
		"DspAnGetMetadata(curAN, m_Metadata)",
		"values[index + 1]",
		"object.Property",
		"0x10 + value:#",
		"value:#0#",
		"value:#0",
		"value:##",
		"value:#.##",
		"value:#s##",
		"Pow(10, width):# + suffix",
		`"C:\" + path`,
		`Pow((x + 1), 2)`,
		"0.6 + 1.25e-3",
	}
	for _, source := range valid {
		tokens, diagnostics := lex(source)
		if len(diagnostics) != 0 {
			t.Errorf("lex(%q) returned diagnostics: %#v", source, diagnostics)
			continue
		}
		significant := significantTokens(tokens)
		if ok, span := validExpression(significant); !ok {
			precedence := 0
			if len(significant) > 2 {
				precedence = expressionPrecedence(significant[2])
			}
			t.Errorf("validExpression(%q) failed at %#v; precedence=%d tokens=%#v", source, span, precedence, significant)
		}
	}
}

func TestValidExpressionListSupportsArrayInitializers(t *testing.T) {
	source := `"first", "second", Call(1, 2)`
	tokens, diagnostics := lex(source)
	if len(diagnostics) != 0 {
		t.Fatalf("lex() returned diagnostics: %#v", diagnostics)
	}
	if valid, span := validExpressionList(significantTokens(tokens)); !valid {
		t.Fatalf("validExpressionList(%q) failed at %#v", source, span)
	}
	for _, source := range []string{", value", "value,", "value,,other"} {
		tokens, _ := lex(source)
		if valid, _ := validExpressionList(significantTokens(tokens)); valid {
			t.Errorf("validExpressionList(%q) succeeded, want failure", source)
		}
	}
}

func TestValidExpressionRejectsMalformedExpressions(t *testing.T) {
	invalid := []string{"value +", "(value * count", "Call(value,)", "value other", "value + * count"}
	for _, source := range invalid {
		tokens, _ := lex(source)
		if ok, _ := validExpression(significantTokens(tokens)); ok {
			t.Errorf("validExpression(%q) succeeded, want failure", source)
		}
	}
}
