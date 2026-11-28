package lsp

import (
	_ "embed"
	"encoding/json"
	"maps"
	"strings"
)

type cicodeFunctionCategory struct {
	Category  string              `json:"category"`
	Page      string              `json:"page"`
	Functions []cicodeStdFunction `json:"functions"`
}

type cicodeStdFunction struct {
	Name string `json:"name"`
	Page string `json:"page"`
}

type cicodeFunctionCatalogData struct {
	Source     string                   `json:"source"`
	Categories []cicodeFunctionCategory `json:"categories"`
}

type cicodeFunctionDetailsData struct {
	Functions []cicodeFunctionDetails `json:"functions"`
}

type cicodeFunctionDetails struct {
	Name       string   `json:"name"`
	Page       string   `json:"page"`
	Category   string   `json:"category"`
	Signature  string   `json:"signature"`
	Summary    string   `json:"summary"`
	Parameters []string `json:"parameters"`
	Return     string   `json:"returnValue"`
}

//go:embed cicode_functions.json
var cicodeFunctionCatalogJSON []byte

//go:embed cicode_function_details.json
var cicodeFunctionDetailsJSON []byte

var cicodeFunctionCatalog = loadCicodeFunctionCatalog()
var cicodeFunctionDetailsByName = loadCicodeFunctionDetails()
var cicodeFunctionNames = loadCicodeFunctionNames()
var obsoleteCicodeFunctionDetails = loadObsoleteCicodeFunctionDetails()
var obsoleteCicodeFunctionReplacements = loadObsoleteCicodeFunctionReplacements()

// IsStandardFunction reports whether name appears in the offline function catalog.
func IsStandardFunction(name string) bool {
	_, ok := cicodeFunctionNames[strings.ToUpper(name)]
	return ok
}

// StandardFunctionNames returns the names in the offline standard-function catalog.
func StandardFunctionNames() map[string]struct{} {
	names := make(map[string]struct{}, len(cicodeFunctionNames))
	for name := range cicodeFunctionNames {
		names[name] = struct{}{}
	}
	return names
}

// ObsoleteStandardFunctions returns the offline metadata for obsolete built-ins.
func ObsoleteStandardFunctions() map[string]string {
	functions := make(map[string]string, len(obsoleteCicodeFunctionDetails))
	maps.Copy(functions, obsoleteCicodeFunctionDetails)
	return functions
}

func ObsoleteStandardFunctionReplacement(name string) (string, bool) {
	replacement, ok := obsoleteCicodeFunctionReplacements[strings.ToUpper(name)]
	return replacement, ok
}

func loadCicodeFunctionCatalog() []cicodeFunctionCategory {
	var catalog cicodeFunctionCatalogData
	if err := json.Unmarshal(cicodeFunctionCatalogJSON, &catalog); err != nil {
		panic(err)
	}
	return catalog.Categories
}

func loadCicodeFunctionDetails() map[string]cicodeFunctionDetails {
	var data cicodeFunctionDetailsData
	if err := json.Unmarshal(cicodeFunctionDetailsJSON, &data); err != nil {
		panic(err)
	}
	details := make(map[string]cicodeFunctionDetails, len(data.Functions))
	for _, function := range data.Functions {
		key := strings.ToUpper(function.Name)
		if _, exists := details[key]; !exists {
			details[key] = function
		}
	}
	return details
}

func loadCicodeFunctionNames() map[string]struct{} {
	names := make(map[string]struct{})
	for _, category := range cicodeFunctionCatalog {
		for _, function := range category.Functions {
			names[strings.ToUpper(function.Name)] = struct{}{}
		}
	}
	return names
}

func loadObsoleteCicodeFunctionDetails() map[string]string {
	obsolete := make(map[string]string)
	for name, function := range cicodeFunctionDetailsByName {
		if strings.Contains(strings.ToLower(function.Summary), "deprecated") {
			obsolete[name] = function.Summary
		}
	}
	return obsolete
}

func loadObsoleteCicodeFunctionReplacements() map[string]string {
	replacements := make(map[string]string)
	for name, summary := range obsoleteCicodeFunctionDetails {
		const prefix = "Use "
		const suffix = " function instead."
		start := strings.Index(summary, prefix)
		if start < 0 {
			continue
		}
		start += len(prefix)
		end := strings.Index(summary[start:], suffix)
		if end < 0 {
			continue
		}
		replacement := strings.TrimSpace(summary[start : start+end])
		replacement = strings.TrimPrefix(replacement, "the ")
		if replacement != "" && !strings.ContainsAny(replacement, " \t\r\n") {
			replacements[name] = replacement
		}
	}
	return replacements
}
