package lsp

import (
	"fmt"
	"strings"

	"github.com/davidjohnmiller/CicodeTools/internal/cicode"

	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

func (s *Server) hover(_ *glsp.Context, params *protocol.HoverParams) (*protocol.Hover, error) {
	document := s.loadDocument(params.TextDocument.URI)
	if document == nil {
		return nil, nil
	}
	offset := cicode.OffsetAt(document.text, int(params.Position.Line), int(params.Position.Character))
	tagElement := ""
	if segments, segmentIndex, fullSpan, ok := cicode.DottedIdentifierAt(document.text, offset); ok && segmentIndex > 0 {
		base := strings.Join(segments, ".")
		if isTagExtension(segments[len(segments)-1]) {
			tagElement = segments[len(segments)-1]
			base = strings.Join(segments[:len(segments)-1], ".")
		}
		equipment, variables := s.projectEquipmentMatches(base, document.uri)
		var alarms []projectAlarm
		if tagElement != "" && isAlarmPropertyExtension(tagElement) {
			alarms = s.projectAlarmMatches(base, document.uri)
		}
		if len(equipment)+len(variables)+len(alarms) > 0 {
			if len(equipment)+len(variables)+len(alarms) != 1 {
				return nil, nil
			}
			var hover *protocol.Hover
			if len(alarms) == 1 {
				hover = projectAlarmHover(document, fullSpan, alarms[0])
			} else {
				hover = projectEquipmentHover(document, fullSpan, equipment, variables)
			}
			if tagElement != "" {
				appendHoverDetail(hover, tagElementDetail(tagElement))
			}
			return hover, nil
		}
		if tagElement != "" && !strings.Contains(base, ".") {
			offset = fullSpan.Start
		}
	}
	name, scope, declaration := identifierAt(document, offset)
	if name == "" {
		return nil, nil
	}
	span := cicode.Span{}
	var projectSymbol *symbolLocation
	if declaration != nil {
		span = declaration.symbol.Span
		projectSymbol = declaration
	} else {
		for _, reference := range document.parsed.References {
			if contains(reference.Span, offset) {
				span = reference.Span
				resolved := s.resolve(reference.Name, reference.Scope, document.uri)
				if len(resolved) == 1 {
					projectSymbol = &resolved[0]
				}
				break
			}
		}
	}

	if projectSymbol != nil {
		kind := "variable"
		detail := fmt.Sprintf("Cicode %s `%s`", kind, projectSymbol.symbol.Name)
		if projectSymbol.symbol.Kind == cicode.Function {
			kind = "function"
			detail = "```cicode\n" + projectFunctionSignature(projectSymbol) + "\n```"
		} else {
			detail = fmt.Sprintf("Cicode %s `%s`", kind, projectSymbol.symbol.Name)
		}
		if projectSymbol.symbol.Scope != "" {
			detail += "\n\nDeclared in `" + projectSymbol.symbol.Scope + "`."
		}
		hover := &protocol.Hover{
			Contents: protocol.MarkupContent{Kind: protocol.MarkupKindMarkdown, Value: detail},
			Range:    new(spanRange(document.text, span)),
		}
		if tagElement != "" {
			appendHoverDetail(hover, tagElementDetail(tagElement))
		}
		return hover, nil
	}
	if s.hasProjectSymbol(name, scope, document.uri) {
		return nil, nil
	}
	if declaration == nil {
		variables := s.projectVariableMatches(name, document.uri)
		labels := s.projectLabelMatches(name, document.uri)
		if len(variables)+len(labels) > 1 {
			return nil, nil
		}
		if len(variables) == 1 {
			hover := projectVariableHover(document, span, variables[0])
			if tagElement != "" {
				appendHoverDetail(hover, tagElementDetail(tagElement))
			}
			return hover, nil
		}
		if len(labels) == 1 {
			return projectLabelHover(document, span, labels[0]), nil
		}
	}

	if function, ok := cicodeFunctionDetailsByName[strings.ToUpper(name)]; ok {
		parts := make([]string, 0, 5)
		if function.Signature != "" {
			parts = append(parts, "```cicode\n"+normalizeSignature(function.Signature)+"\n```")
		}
		parts = append(parts, "**"+function.Category+"**")
		if function.Summary != "" {
			parts = append(parts, function.Summary)
		}
		if function.Return != "" {
			parts = append(parts, "**Returns:** "+function.Return)
		}
		parts = append(parts, fmt.Sprintf("[AVEVA function reference](https://docs.aveva.com/bundle/plant-scada/page/%s.html)", function.Page))
		return &protocol.Hover{
			Contents: protocol.MarkupContent{Kind: protocol.MarkupKindMarkdown, Value: strings.Join(parts, "\n\n")},
			Range:    new(spanRange(document.text, span)),
		}, nil
	}

	return nil, nil
}

func isTagExtension(name string) bool {
	switch strings.ToLower(name) {
	case "v", "vt", "t", "q", "raw", "status", "override", "field",
		"high", "highhigh", "low", "lowlow", "h", "hh", "l", "ll":
		return true
	default:
		return false
	}
}

func isAlarmPropertyExtension(name string) bool {
	switch strings.ToLower(name) {
	case "high", "highhigh", "low", "lowlow", "h", "hh", "l", "ll":
		return true
	default:
		return false
	}
}

func tagElementDetail(element string) string {
	descriptions := map[string]string{
		"v": "value", "vt": "value timestamp", "t": "timestamp", "q": "quality",
		"raw": "raw value", "status": "status", "override": "override", "field": "field",
		"high": "high alarm limit", "highhigh": "high-high alarm limit",
		"low": "low alarm limit", "lowlow": "low-low alarm limit",
		"h": "high alarm state", "hh": "high-high alarm state",
		"l": "low alarm state", "ll": "low-low alarm state",
	}
	detailType := "Tag element"
	if isAlarmPropertyExtension(element) {
		detailType = "Alarm property"
	}
	return fmt.Sprintf("%s `.%s` (%s).", detailType, element, descriptions[strings.ToLower(element)])
}

func appendHoverDetail(hover *protocol.Hover, detail string) {
	content, ok := hover.Contents.(protocol.MarkupContent)
	if !ok {
		return
	}
	content.Value += "\n\n" + detail
	hover.Contents = content
}

func projectEquipmentHover(document *sourceDocument, span cicode.Span, equipment []projectEquipment, variables []projectVariable) *protocol.Hover {
	parts := make([]string, 0, 5)
	if len(variables) == 1 {
		variable := variables[0]
		parts = append(parts, "Equipment item `"+variable.equipment+"."+variable.item+"`")
		parts = append(parts, "**Variable:** `"+variable.name+"`")
		if variable.typeName != "" {
			parts = append(parts, "**Type:** "+variable.typeName)
		}
		if variable.comment != "" {
			parts = append(parts, variable.comment)
		}
		parts = append(parts, "**Project:** "+variable.project)
	} else if len(equipment) == 1 {
		item := equipment[0]
		parts = append(parts, "Equipment `"+item.name+"`")
		if item.typeName != "" {
			parts = append(parts, "**Type:** "+item.typeName)
		}
		if item.comment != "" {
			parts = append(parts, item.comment)
		}
		parts = append(parts, "**Project:** "+item.project)
	}
	return &protocol.Hover{
		Contents: protocol.MarkupContent{Kind: protocol.MarkupKindMarkdown, Value: strings.Join(parts, "\n\n")},
		Range:    new(spanRange(document.text, span)),
	}
}

func projectVariableHover(document *sourceDocument, span cicode.Span, variable projectVariable) *protocol.Hover {
	parts := []string{"Cicode project variable `" + variable.name + "`"}
	if variable.typeName != "" {
		parts = append(parts, "**Type:** "+variable.typeName)
	}
	if variable.address != "" {
		parts = append(parts, "**Address:** "+variable.address)
	}
	if variable.unit != "" {
		parts = append(parts, "**Unit:** "+variable.unit)
	}
	if variable.format != "" {
		parts = append(parts, "**Format:** "+variable.format)
	}
	if variable.comment != "" {
		parts = append(parts, variable.comment)
	}
	parts = append(parts, "**Project:** "+variable.project)
	return &protocol.Hover{
		Contents: protocol.MarkupContent{Kind: protocol.MarkupKindMarkdown, Value: strings.Join(parts, "\n\n")},
		Range:    new(spanRange(document.text, span)),
	}
}

func projectAlarmHover(document *sourceDocument, span cicode.Span, alarm projectAlarm) *protocol.Hover {
	detail := fmt.Sprintf("Cicode project alarm `%s`\n\n**Project:** %s", alarm.tag, alarm.project)
	return &protocol.Hover{
		Contents: protocol.MarkupContent{Kind: protocol.MarkupKindMarkdown, Value: detail},
		Range:    new(spanRange(document.text, span)),
	}
}

func projectLabelHover(document *sourceDocument, span cicode.Span, label projectLabel) *protocol.Hover {
	parts := []string{"Cicode project label `" + label.name + "`"}
	if label.expression != "" {
		parts = append(parts, "**Expression:**\n\n"+label.expression)
	}
	if label.comment != "" {
		parts = append(parts, label.comment)
	}
	parts = append(parts, "**Project:** "+label.project)
	return &protocol.Hover{
		Contents: protocol.MarkupContent{Kind: protocol.MarkupKindMarkdown, Value: strings.Join(parts, "\n\n")},
		Range:    new(spanRange(document.text, span)),
	}
}

func (s *Server) signatureHelp(_ *glsp.Context, params *protocol.SignatureHelpParams) (*protocol.SignatureHelp, error) {
	document := s.loadDocument(params.TextDocument.URI)
	if document == nil {
		return nil, nil
	}
	offset := cicode.OffsetAt(document.text, int(params.Position.Line), int(params.Position.Character))
	if _, _, valid := cicode.CompletionPrefixAt(document.text, offset); !valid {
		return nil, nil
	}
	name, activeParameter := cicode.CallContextAt(document.text, offset)
	if name == "" {
		return nil, nil
	}
	scope := cicode.ScopeAt(document.text, offset)
	if resolved := s.resolve(name, scope, document.uri); len(resolved) == 1 {
		if resolved[0].symbol.Kind != cicode.Function {
			return nil, nil
		}
		function := functionDeclaration(resolved[0].document, resolved[0].symbol)
		if function == nil || !function.HasParameterList || !function.Complete ||
			len(function.ParameterLabels) != function.Parameters {
			return nil, nil
		}
		parameters := make([]protocol.ParameterInformation, len(function.ParameterLabels))
		for index, parameter := range function.ParameterLabels {
			parameters[index] = protocol.ParameterInformation{Label: parameter}
		}
		signature := protocol.SignatureInformation{
			Label:      projectFunctionSignature(&resolved[0]),
			Parameters: parameters,
		}
		if len(parameters) > 0 {
			if activeParameter >= len(parameters) {
				activeParameter = len(parameters) - 1
			}
			active := protocol.UInteger(activeParameter)
			signature.ActiveParameter = &active
		}
		activeSignature := protocol.UInteger(0)
		return &protocol.SignatureHelp{
			Signatures:      []protocol.SignatureInformation{signature},
			ActiveSignature: &activeSignature,
			ActiveParameter: signature.ActiveParameter,
		}, nil
	}
	if s.hasProjectSymbol(name, scope, document.uri) {
		return nil, nil
	}
	function, ok := cicodeFunctionDetailsByName[strings.ToUpper(name)]
	if !ok || function.Signature == "" {
		return nil, nil
	}

	parameters := make([]protocol.ParameterInformation, 0, len(function.Parameters))
	for _, parameter := range function.Parameters {
		parameters = append(parameters, protocol.ParameterInformation{Label: parameter})
	}
	signature := protocol.SignatureInformation{
		Label:      normalizeSignature(function.Signature),
		Parameters: parameters,
	}
	if function.Summary != "" || function.Return != "" {
		documentation := function.Summary
		if function.Return != "" {
			if documentation != "" {
				documentation += "\n\n"
			}
			documentation += "Returns: " + function.Return
		}
		signature.Documentation = documentation
	}
	if len(parameters) > 0 {
		if activeParameter >= len(parameters) {
			activeParameter = len(parameters) - 1
		}
		active := protocol.UInteger(activeParameter)
		signature.ActiveParameter = &active
	}
	activeSignature := protocol.UInteger(0)
	return &protocol.SignatureHelp{
		Signatures:      []protocol.SignatureInformation{signature},
		ActiveSignature: &activeSignature,
		ActiveParameter: signature.ActiveParameter,
	}, nil
}

func functionDeclaration(document *sourceDocument, symbol cicode.Symbol) *cicode.FunctionDeclaration {
	for index := range document.parsed.Functions {
		if document.parsed.Functions[index].Span == symbol.Span {
			return &document.parsed.Functions[index]
		}
	}
	return nil
}

func projectFunctionSignature(symbol *symbolLocation) string {
	function := functionDeclaration(symbol.document, symbol.symbol)
	if function == nil || !function.HasParameterList || !function.Complete ||
		len(function.ParameterLabels) != function.Parameters {
		return "FUNCTION " + symbol.symbol.Name
	}
	parameters := make([]string, len(function.ParameterLabels))
	for index, parameter := range function.ParameterLabels {
		if index >= function.RequiredParameters {
			parameter = "[" + parameter + "]"
		}
		parameters[index] = parameter
	}
	return "FUNCTION " + symbol.symbol.Name + "(" + strings.Join(parameters, ", ") + ")"
}

func (s *Server) hasProjectSymbol(name, scope, currentURI string) bool {
	for _, document := range s.projectDocuments(currentURI) {
		for _, symbol := range document.parsed.Symbols {
			if strings.EqualFold(symbol.Name, name) &&
				(symbol.Scope == "" || document.uri == currentURI && scope != "" && strings.EqualFold(symbol.Scope, scope)) {
				return true
			}
		}
	}
	return false
}

var signatureReplacer = strings.NewReplacer(" ( ", "(", " (", "(", "( ", "(", " ,", ",", "[ ", "[", " ]", "]", " )", ")")

func normalizeSignature(signature string) string {
	signature = strings.Join(strings.Fields(signature), " ")
	return signatureReplacer.Replace(signature)
}
