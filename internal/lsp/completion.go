package lsp

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/davidjohnmiller/CicodeTools/internal/cicode"

	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

type completionCandidate struct {
	label         string
	detail        string
	kind          protocol.CompletionItemKind
	documentation string
	rank          int
	exactPrefix   bool
	insertText    string
	snippet       bool
}

var cicodeKeywords = []string{
	"AND", "BEGIN", "BREAK", "CASE", "CONTINUE", "DO", "ELSE", "END",
	"ENDCASE", "ENDFOR", "ENDFUNCTION", "ENDIF", "ENDWHILE", "FOR",
	"FUNCTION", "GLOBAL", "IF", "MODULE", "NOT", "OR", "PRIVATE",
	"PUBLIC", "REPEAT", "RETURN", "SELECT", "THEN", "TO", "UNTIL", "WHILE",
}

func (s *Server) completion(_ *glsp.Context, params *protocol.CompletionParams) (any, error) {
	result := protocol.CompletionList{Items: []protocol.CompletionItem{}}
	document := s.loadDocument(params.TextDocument.URI)
	if document == nil {
		return result, nil
	}
	offset := cicode.OffsetAt(document.text, int(params.Position.Line), int(params.Position.Character))
	prefix, replacement, validPosition := cicode.CompletionPrefixAt(document.text, offset)
	if !validPosition {
		return result, nil
	}
	if parent, ok := cicode.DottedPrefixAt(document.text, replacement.Start); ok {
		candidates := s.projectEquipmentCompletions(parent, document.uri)
		for _, candidate := range candidates {
			if !strings.HasPrefix(strings.ToUpper(candidate.label), strings.ToUpper(prefix)) {
				continue
			}
			kind := candidate.kind
			detail := candidate.detail
			format := protocol.InsertTextFormatPlainText
			result.Items = append(result.Items, protocol.CompletionItem{
				Label:            candidate.label,
				Kind:             &kind,
				Detail:           &detail,
				SortText:         new(fmt.Sprintf("%02d_%s", candidate.rank, strings.ToUpper(candidate.label))),
				InsertTextFormat: &format,
				TextEdit: protocol.TextEdit{
					Range:   spanRange(document.text, replacement),
					NewText: candidate.label,
				},
			})
		}
		return result, nil
	}
	currentScope := cicode.ScopeAt(document.text, offset)

	documents := s.projectDocuments(document.uri)
	candidatesByName := make(map[string]completionCandidate)
	declarationContext := isDeclarationContext(document.text, replacement.Start)
	addCandidate := func(candidate completionCandidate) {
		key := strings.ToUpper(candidate.label)
		if !strings.HasPrefix(key, strings.ToUpper(prefix)) {
			return
		}
		candidate.exactPrefix = strings.HasPrefix(candidate.label, prefix)
		current, exists := candidatesByName[key]
		if !exists || candidate.rank < current.rank ||
			candidate.rank == current.rank && candidate.exactPrefix && !current.exactPrefix {
			candidatesByName[key] = candidate
		}
	}
	for _, candidateDocument := range documents {
		for _, symbol := range candidateDocument.parsed.Symbols {
			if symbol.Scope != "" && (candidateDocument.uri != document.uri || !strings.EqualFold(symbol.Scope, currentScope)) {
				continue
			}
			kind := protocol.CompletionItemKindVariable
			detail := "global variable"
			if symbol.Kind == cicode.Function {
				kind = protocol.CompletionItemKindFunction
				detail = "Cicode function"
			} else if symbol.Scope != "" {
				detail = "local variable"
			}
			rank := 10
			if symbol.Scope != "" {
				rank = 0
			}
			candidate := completionCandidate{label: symbol.Name, detail: detail, kind: kind, rank: rank}
			if symbol.Kind == cicode.Function {
				if function := functionDeclaration(candidateDocument, symbol); function != nil {
					if snippet, ok := projectFunctionSnippet(symbol.Name, *function); ok {
						candidate.insertText, candidate.snippet = snippet, true
					}
				}
			}
			addCandidate(candidate)
		}
	}
	variables := s.projectVariables(document.uri)
	labels := s.projectLabels(document.uri)
	variableCounts := make(map[string]int, len(variables)+len(labels))
	for _, variable := range variables {
		variableCounts[strings.ToUpper(variable.name)]++
	}
	for _, label := range labels {
		variableCounts[strings.ToUpper(label.name)]++
	}
	addedVariables := make(map[string]struct{}, len(variableCounts))
	for _, variable := range variables {
		key := strings.ToUpper(variable.name)
		if _, added := addedVariables[key]; added {
			continue
		}
		addedVariables[key] = struct{}{}
		detail := "Project variable"
		if variableCounts[key] > 1 {
			detail = "Project variable (ambiguous across visible projects)"
		} else {
			detail = projectVariableDetail(variable)
		}
		addCandidate(completionCandidate{
			label: variable.name, detail: detail, kind: protocol.CompletionItemKindVariable, rank: 11,
		})
	}
	for _, label := range labels {
		key := strings.ToUpper(label.name)
		if _, added := addedVariables[key]; added {
			continue
		}
		addedVariables[key] = struct{}{}
		detail := "Project label"
		if variableCounts[key] > 1 {
			detail = "Project label (ambiguous across visible project metadata)"
		} else {
			detail = projectLabelDetail(label)
		}
		addCandidate(completionCandidate{
			label: label.name, detail: detail, kind: protocol.CompletionItemKindConstant, rank: 11,
		})
	}
	for _, equipment := range s.projectEquipmentRoots(document.uri) {
		addCandidate(equipment)
	}
	for _, category := range cicodeFunctionCatalog {
		for _, function := range category.Functions {
			candidate := completionCandidate{
				label:         function.Name,
				detail:        "Cicode standard function: " + category.Category,
				kind:          protocol.CompletionItemKindFunction,
				documentation: "https://docs.aveva.com/bundle/plant-scada/page/" + function.Page + ".html",
				rank:          20,
			}
			if details, ok := cicodeFunctionDetailsByName[strings.ToUpper(function.Name)]; ok {
				if snippet, ok := standardFunctionSnippet(details); ok {
					candidate.insertText, candidate.snippet = snippet, true
				}
			}
			addCandidate(candidate)
		}
	}
	for _, keyword := range cicodeKeywords {
		addCandidate(completionCandidate{label: keyword, detail: "Cicode keyword", kind: protocol.CompletionItemKindKeyword, rank: 30})
	}
	if declarationContext {
		for _, typeName := range cicode.Types {
			addCandidate(completionCandidate{
				label: typeName, detail: "Cicode type", kind: protocol.CompletionItemKindTypeParameter, rank: 40,
			})
		}
	}
	candidates := make([]completionCandidate, 0, len(candidatesByName))
	for _, candidate := range candidatesByName {
		candidates = append(candidates, candidate)
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].rank != candidates[j].rank {
			return candidates[i].rank < candidates[j].rank
		}
		if candidates[i].exactPrefix != candidates[j].exactPrefix {
			return candidates[i].exactPrefix
		}
		return strings.ToUpper(candidates[i].label) < strings.ToUpper(candidates[j].label)
	})
	for _, candidate := range candidates {
		kind := candidate.kind
		detail := candidate.detail
		var documentation any
		if candidate.documentation != "" {
			documentation = protocol.MarkupContent{
				Kind:  protocol.MarkupKindMarkdown,
				Value: fmt.Sprintf("[AVEVA function reference](%s)", candidate.documentation),
			}
		}
		insertText := candidate.label
		format := protocol.InsertTextFormatPlainText
		if candidate.snippet && !hasOpeningParenthesisAfter(document.text, replacement.End) {
			insertText = candidate.insertText
			format = protocol.InsertTextFormatSnippet
		}
		result.Items = append(result.Items, protocol.CompletionItem{
			Label:            candidate.label,
			Kind:             &kind,
			Detail:           &detail,
			Documentation:    documentation,
			SortText:         new(fmt.Sprintf("%02d_%d_%s", candidate.rank, boolScore(candidate.exactPrefix), strings.ToUpper(candidate.label))),
			InsertTextFormat: &format,
			TextEdit: protocol.TextEdit{
				Range:   spanRange(document.text, replacement),
				NewText: insertText,
			},
		})
	}
	return result, nil
}

func projectVariableDetail(variable projectVariable) string {
	details := []string{"Project variable"}
	if variable.typeName != "" {
		details = append(details, variable.typeName)
	}
	if variable.address != "" {
		details = append(details, variable.address)
	}
	if variable.unit != "" {
		details = append(details, variable.unit)
	}
	return strings.Join(details, ", ")
}

func projectLabelDetail(label projectLabel) string {
	details := []string{"Project label"}
	if label.expression != "" {
		details = append(details, label.expression)
	}
	if label.comment != "" {
		details = append(details, label.comment)
	}
	return strings.Join(details, ", ")
}

var declarationModifiers = []string{"GLOBAL", "MODULE", "PRIVATE", "PUBLIC"}

func isDeclarationContext(source string, offset int) bool {
	if offset < 0 {
		offset = 0
	}
	if offset > len(source) {
		offset = len(source)
	}
	lineStart := strings.LastIndex(source[:offset], "\n") + 1
	before := strings.TrimSpace(source[lineStart:offset])
	if before == "" {
		return true
	}
	upper := strings.ToUpper(before)
	for _, modifier := range declarationModifiers {
		if strings.HasPrefix(modifier, upper) {
			return true
		}
	}
	if strings.ContainsAny(upper, " \t") {
		parts := strings.Fields(upper)
		if len(parts) == 2 && containsString(declarationModifiers, parts[0]) {
			for _, typeName := range cicode.Types {
				if strings.HasPrefix(typeName, parts[1]) {
					return true
				}
			}
		}
	}
	for _, typeName := range cicode.Types {
		if strings.HasPrefix(typeName, upper) {
			return true
		}
	}
	return false
}

func hasOpeningParenthesisAfter(source string, offset int) bool {
	if offset < 0 || offset > len(source) {
		return false
	}
	return strings.HasPrefix(strings.TrimLeft(source[offset:], " \t\r\n"), "(")
}

func projectFunctionSnippet(name string, function cicode.FunctionDeclaration) (string, bool) {
	if !function.HasParameterList || !function.Complete || len(function.ParameterLabels) != function.Parameters {
		return "", false
	}
	parameters := make([]string, len(function.ParameterLabels))
	for index, label := range function.ParameterLabels {
		parts := strings.Fields(label)
		if len(parts) == 0 || !cicode.IsValidIdentifier(parts[len(parts)-1]) {
			return "", false
		}
		parameters[index] = parts[len(parts)-1]
	}
	return makeFunctionSnippet(name, parameters), true
}

func standardFunctionSnippet(function cicodeFunctionDetails) (string, bool) {
	if function.Signature == "" || !strings.Contains(function.Signature, "(") || !strings.Contains(function.Signature, ")") {
		return "", false
	}
	count, ok := signatureParameterCount(function.Signature)
	if !ok || count != len(function.Parameters) {
		return "", false
	}
	for _, parameter := range function.Parameters {
		if !cicode.IsValidIdentifier(parameter) {
			return "", false
		}
	}
	return makeFunctionSnippet(function.Name, function.Parameters), true
}

func signatureParameterCount(signature string) (int, bool) {
	open := strings.IndexByte(signature, '(')
	if open < 0 {
		return 0, false
	}
	depth := 0
	for index := open; index < len(signature); index++ {
		switch signature[index] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				parameters := strings.TrimSpace(signature[open+1 : index])
				if parameters == "" {
					return 0, true
				}
				count := 1
				depth = 0
				for _, character := range parameters {
					if character == '(' {
						depth++
					} else if character == ')' && depth > 0 {
						depth--
					} else if character == ',' && depth == 0 {
						count++
					}
				}
				return count, true
			}
		}
	}
	return 0, false
}

func makeFunctionSnippet(name string, parameters []string) string {
	if len(parameters) == 0 {
		return name + "()"
	}
	placeholders := make([]string, len(parameters))
	for index, parameter := range parameters {
		placeholders[index] = fmt.Sprintf("${%d:%s}", index+1, parameter)
	}
	return name + "(" + strings.Join(placeholders, ", ") + ")"
}

func containsString(values []string, value string) bool {
	return slices.Contains(values, value)
}

func boolScore(value bool) int {
	if value {
		return 0
	}
	return 1
}
