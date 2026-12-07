package lsp

import (
	"strings"
	"testing"
)

func TestOfflineCatalogIncludesMissingSampleFunctions(t *testing.T) {
	for _, name := range []string{
		"ArrayGetIntByAn",
		"DspFixedWidthText",
		"DspGetAnRawExtent",
		"DspIsVisible",
		"TrnGetBufMSTime",
		"MakeCitectColour",
		"CAPIPost",
		"RdbOpen",
		"RdbClose",
		"RdbGet",
		"RdbFirstRec",
		"RdbNextRec",
		"RDBPrevRec",
		"RDBLastRec",
		"AlarmFilterEditHasField",
		"WinFreeEx",
	} {
		if _, ok := cicodeFunctionNames[strings.ToUpper(name)]; !ok {
			t.Errorf("%s is missing from the offline standard-function catalog", name)
		}
	}

	arrayFunction, ok := cicodeFunctionDetailsByName["ARRAYGETINTBYAN"]
	if !ok || arrayFunction.Signature != "INT ArrayGetIntByAn (INT nAN , INT x [, INT y [, INT z ]])" {
		t.Fatalf("ArrayGetIntByAn signature is missing or incorrect: %#v", arrayFunction)
	}

	for name, signature := range map[string]string{
		"ALARMFILTEREDITHASFIELD": "INT AlarmFilterEditHasField (INT hSession , STRING sFieldName )",
		"WINFREEEX":               "WinFreeEx ( Window )",
	} {
		function, ok := cicodeFunctionDetailsByName[name]
		if !ok || function.Signature != signature {
			t.Errorf("%s signature is missing or incorrect: %#v", name, function)
		}
	}
}

func TestStandardFunctionParameterTypes(t *testing.T) {
	types, ok := StandardFunctionParameterTypes("DllClassCreate")
	if !ok || len(types) != 2 || types[0] != "STRING" || types[1] != "STRING" {
		t.Fatalf("unexpected DllClassCreate parameter types: %#v, %v", types, ok)
	}
	if types, ok := StandardFunctionParameterTypes("WinFreeEx"); ok {
		t.Fatalf("untyped standard signature unexpectedly returned types: %#v, %v", types, ok)
	}
}

func TestObsoleteStandardFunctionMetadataIsAvailableForDiagnostics(t *testing.T) {
	functions := ObsoleteStandardFunctions()
	for _, name := range []string{"ClusterGetName", "DspCol", "ReRead", "UserCreate"} {
		if _, ok := functions[strings.ToUpper(name)]; !ok {
			t.Errorf("%s is missing deprecated metadata", name)
		}
	}
	if replacement, ok := ObsoleteStandardFunctionReplacement("usercreate"); !ok || replacement != "UserCreateByRole" {
		t.Fatalf("unexpected UserCreate replacement: %q, %v", replacement, ok)
	}
	if _, ok := ObsoleteStandardFunctionReplacement("ReRead"); ok {
		t.Fatal("offered a quick fix without an explicit replacement in the metadata")
	}
}
