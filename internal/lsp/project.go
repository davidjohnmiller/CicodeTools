package lsp

import (
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/davidjohnmiller/CicodeTools/internal/cicode"

	protocol "github.com/tliron/glsp/protocol_3_16"
)

type projectInfo struct {
	name      string
	path      string
	key       string
	master    string
	includes  []string
	variables []projectVariable
	alarms    []projectAlarm
	labels    []projectLabel
	equipment []projectEquipment
}

type projectVariable struct {
	name      string
	typeName  string
	unit      string
	address   string
	format    string
	comment   string
	equipment string
	item      string
	project   string
	tablePath string
}

type projectAlarm struct {
	tag       string
	project   string
	tablePath string
}

type projectEquipment struct {
	name      string
	typeName  string
	comment   string
	project   string
	tablePath string
}

type projectLabel struct {
	name       string
	expression string
	comment    string
	project    string
	tablePath  string
}

type dbfTable struct {
	fields  map[string]dbfField
	records []map[string]string
}

type dbfField struct {
	offset int
	size   int
}

func (t *dbfTable) value(recordIndex int, name string) (string, bool) {
	if _, ok := t.fields[strings.ToUpper(name)]; !ok || recordIndex < 0 || recordIndex >= len(t.records) {
		return "", false
	}
	value, ok := t.records[recordIndex][strings.ToUpper(name)]
	return value, ok
}

func readProjectDBF(path string, requiredFields ...string) (*dbfTable, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(data) < 33 {
		return nil, errors.New("DBF header is truncated")
	}
	recordCount := binary.LittleEndian.Uint32(data[4:8])
	headerLength := int(binary.LittleEndian.Uint16(data[8:10]))
	recordLength := int(binary.LittleEndian.Uint16(data[10:12]))
	if headerLength < 33 || headerLength > len(data) || recordLength < 1 {
		return nil, errors.New("DBF header has invalid lengths")
	}

	fields := make(map[string]dbfField)
	offset := 1
	for descriptor := 32; descriptor < headerLength; descriptor += 32 {
		if descriptor >= len(data) || data[descriptor] == 0x0d {
			break
		}
		if descriptor+32 > headerLength {
			return nil, errors.New("DBF field descriptor is truncated")
		}
		name := strings.ToUpper(strings.TrimSpace(strings.TrimRight(string(data[descriptor:descriptor+11]), "\x00")))
		size := int(data[descriptor+16])
		if name == "" || size == 0 || offset+size > recordLength {
			return nil, errors.New("DBF field descriptor has an invalid name or size")
		}
		fields[name] = dbfField{offset: offset, size: size}
		offset += size
	}
	for _, name := range requiredFields {
		if _, ok := fields[strings.ToUpper(name)]; !ok {
			return nil, fmt.Errorf("DBF is missing required %s field", name)
		}
	}
	if uint64(headerLength)+uint64(recordCount)*uint64(recordLength) > uint64(len(data)) {
		return nil, errors.New("DBF records are truncated")
	}

	table := &dbfTable{fields: fields}
	for index := range recordCount {
		start := headerLength + int(index)*recordLength
		record := data[start : start+recordLength]
		if record[0] == '*' {
			continue
		}
		values := make(map[string]string, len(fields))
		for name, field := range fields {
			values[name] = strings.TrimSpace(strings.Trim(string(record[field.offset:field.offset+field.size]), "\x00"))
		}
		table.records = append(table.records, values)
	}
	return table, nil
}

func findCaseInsensitiveFile(directory, name string) (string, bool, error) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return "", false, err
	}
	for _, entry := range entries {
		if !entry.IsDir() && strings.EqualFold(entry.Name(), name) {
			return filepath.Join(directory, entry.Name()), true, nil
		}
	}
	return "", false, nil
}

func readProjectIncludes(directory string) ([]string, error) {
	path, found, err := findCaseInsensitiveFile(directory, "include.DBF")
	if err != nil {
		return nil, fmt.Errorf("%s: %w", directory, err)
	}
	if !found {
		return nil, nil
	}
	table, err := readProjectDBF(path, "NAME")
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	includes := make([]string, 0, len(table.records))
	for index := range table.records {
		name, _ := table.value(index, "NAME")
		if name != "" {
			includes = append(includes, name)
		}
	}
	return includes, nil
}

func readProjectVariables(directory, projectName string) ([]projectVariable, error) {
	variables := make([]projectVariable, 0)
	var errs []error
	for _, tableName := range []string{"variable.DBF", "locvar.DBF"} {
		path, found, err := findCaseInsensitiveFile(directory, tableName)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", directory, err))
			return variables, errors.Join(errs...)
		}
		if !found {
			continue
		}
		table, err := readProjectDBF(path, "NAME")
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", path, err))
			continue
		}
		for index := range table.records {
			name, _ := table.value(index, "NAME")
			if !cicode.IsValidIdentifier(name) {
				continue
			}
			variable := projectVariable{name: name, project: projectName, tablePath: path}
			variable.typeName, _ = table.value(index, "TYPE")
			variable.unit, _ = table.value(index, "UNIT")
			variable.address, _ = table.value(index, "ADDR")
			variable.format, _ = table.value(index, "FORMAT")
			variable.comment, _ = table.value(index, "COMMENT")
			variable.equipment, _ = table.value(index, "EQUIP")
			variable.item, _ = table.value(index, "ITEM")
			variables = append(variables, variable)
		}
	}
	return variables, errors.Join(errs...)
}

func readProjectAlarms(directory, projectName string) ([]projectAlarm, error) {
	var alarms []projectAlarm
	var errs []error
	for _, tableName := range []string{
		"advalm.DBF", "anaalm.DBF", "digalm.DBF", "hresalm.DBF", "dbptalm.DBF", "hardalm.DBF",
	} {
		path, found, err := findCaseInsensitiveFile(directory, tableName)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", directory, err))
			return alarms, errors.Join(errs...)
		}
		if !found {
			continue
		}
		table, err := readProjectDBF(path, "TAG")
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", path, err))
			continue
		}
		for index := range table.records {
			tag, _ := table.value(index, "TAG")
			if !cicode.IsValidIdentifier(tag) {
				continue
			}
			alarms = append(alarms, projectAlarm{tag: tag, project: projectName, tablePath: path})
		}
	}
	return alarms, errors.Join(errs...)
}

func readProjectEquipment(directory, projectName string) ([]projectEquipment, error) {
	path, found, err := findCaseInsensitiveFile(directory, "equip.DBF")
	if err != nil {
		return nil, fmt.Errorf("%s: %w", directory, err)
	}
	if !found {
		return nil, nil
	}
	table, err := readProjectDBF(path, "NAME")
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	equipment := make([]projectEquipment, 0, len(table.records))
	for index := range table.records {
		name, _ := table.value(index, "NAME")
		if name == "" {
			continue
		}
		entry := projectEquipment{name: name, project: projectName, tablePath: path}
		entry.typeName, _ = table.value(index, "TYPE")
		entry.comment, _ = table.value(index, "COMMENT")
		equipment = append(equipment, entry)
	}
	return equipment, nil
}

func readProjectLabels(directory, projectName string) ([]projectLabel, error) {
	path, found, err := findCaseInsensitiveFile(directory, "labels.DBF")
	if err != nil {
		return nil, fmt.Errorf("%s: %w", directory, err)
	}
	if !found {
		return nil, nil
	}
	table, err := readProjectDBF(path, "NAME", "EXPR")
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	labels := make([]projectLabel, 0, len(table.records))
	for index := range table.records {
		name, _ := table.value(index, "NAME")
		if !cicode.IsValidIdentifier(name) {
			continue
		}
		label := projectLabel{name: name, project: projectName, tablePath: path}
		label.expression, _ = table.value(index, "EXPR")
		label.comment, _ = table.value(index, "COMMENT")
		labels = append(labels, label)
	}
	return labels, nil
}

func projectPathFromMaster(rawPath, name, masterDirectory string) string {
	rawPath = strings.TrimSpace(strings.Trim(rawPath, "\""))
	path := rawPath
	windowsAbsolute := len(path) >= 3 && path[1] == ':' && (path[2] == '\\' || path[2] == '/')
	if !filepath.IsAbs(path) && !windowsAbsolute {
		path = filepath.Join(masterDirectory, filepath.FromSlash(strings.ReplaceAll(path, "\\", string(os.PathSeparator))))
	} else {
		path = filepath.Clean(path)
	}
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		return path
	}
	fallback := filepath.Join(masterDirectory, name)
	if info, err := os.Stat(fallback); err == nil && info.IsDir() {
		return fallback
	}
	return filepath.Clean(path)
}

func masterCandidates(root string) []string {
	direct := filepath.Join(root, "MASTER.DBF")
	if _, err := os.Stat(direct); !errors.Is(err, os.ErrNotExist) {
		return []string{direct}
	}
	return []string{filepath.Join(filepath.Dir(root), "MASTER.DBF")}
}

func isProjectDBF(path string) bool {
	name := filepath.Base(path)
	return strings.EqualFold(name, "MASTER.DBF") ||
		strings.EqualFold(name, "include.DBF") ||
		strings.EqualFold(name, "variable.DBF") ||
		strings.EqualFold(name, "locvar.DBF") ||
		strings.EqualFold(name, "advalm.DBF") ||
		strings.EqualFold(name, "anaalm.DBF") ||
		strings.EqualFold(name, "digalm.DBF") ||
		strings.EqualFold(name, "hresalm.DBF") ||
		strings.EqualFold(name, "dbptalm.DBF") ||
		strings.EqualFold(name, "hardalm.DBF") ||
		strings.EqualFold(name, "equip.DBF") ||
		strings.EqualFold(name, "labels.DBF")
}

func (s *Server) isProjectMetadataPath(path string) bool {
	if s.isWorkspacePath(path) {
		return true
	}
	key := workspacePathKey(path)
	s.mu.RLock()
	defer s.mu.RUnlock()
	if _, ok := s.projectMasterPaths[key]; ok {
		return true
	}
	for _, project := range s.projectsByPath {
		if workspacePathKey(filepath.Dir(path)) == project.key {
			return true
		}
	}
	for _, root := range s.workspaceRoots {
		for _, candidate := range masterCandidates(root) {
			if workspacePathKey(candidate) == key {
				return true
			}
		}
	}
	return false
}

func loadProjectMaster(path string) ([]projectInfo, error) {
	table, err := readProjectDBF(path, "NAME", "PATH")
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	projects := make([]projectInfo, 0, len(table.records))
	for index := range table.records {
		name, _ := table.value(index, "NAME")
		projectPath, _ := table.value(index, "PATH")
		if name == "" || projectPath == "" {
			continue
		}
		projectPath = projectPathFromMaster(projectPath, name, filepath.Dir(path))
		projects = append(projects, projectInfo{
			name: name, path: projectPath, key: workspacePathKey(projectPath), master: workspacePathKey(path),
		})
	}
	return projects, nil
}

func (s *Server) rebuildProjectMetadata() ([]error, []string) {
	s.mu.RLock()
	roots := make([]string, 0, len(s.workspaceRoots))
	for _, root := range s.workspaceRoots {
		roots = append(roots, root)
	}
	s.mu.RUnlock()

	projectsByPath := make(map[string]projectInfo)
	projectsByName := make(map[string][]projectInfo)
	masterPaths := make(map[string]string)
	var errs []error
	for _, root := range roots {
		for _, path := range masterCandidates(root) {
			info, err := os.Stat(path)
			if err != nil {
				if !errors.Is(err, os.ErrNotExist) {
					errs = append(errs, fmt.Errorf("%s: %w", path, err))
				}
				continue
			}
			if info.IsDir() {
				continue
			}
			masterPaths[workspacePathKey(path)] = path
			projects, err := loadProjectMaster(path)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			for _, project := range projects {
				if _, exists := projectsByPath[project.key]; !exists {
					projectsByPath[project.key] = project
				}
			}
		}
	}
	for key, project := range projectsByPath {
		labels, err := readProjectLabels(project.path, project.name)
		if err != nil {
			errs = append(errs, err)
		} else {
			project.labels = labels
			projectsByPath[key] = project
		}
	}
	for _, project := range projectsByPath {
		nameKey := projectLookupKey(project.master, project.name)
		projectsByName[nameKey] = append(projectsByName[nameKey], project)
	}
	for name := range projectsByName {
		sortProjects(projectsByName[name])
	}

	seeds := make(map[string]struct{})
	for key, project := range projectsByPath {
		for _, root := range roots {
			if pathWithinRoot(root, project.path) || pathWithinRoot(project.path, root) {
				seeds[key] = struct{}{}
				break
			}
		}
	}

	visited := make(map[string]bool)
	visiting := make(map[string]bool)
	projectRoots := make(map[string]string)
	var visit func(projectInfo)
	visit = func(project projectInfo) {
		if visiting[project.key] {
			errs = append(errs, fmt.Errorf("project include cycle reaches %q", project.name))
			return
		}
		if visited[project.key] {
			return
		}
		visiting[project.key] = true
		projectRoots[project.key] = project.path
		includes, err := readProjectIncludes(project.path)
		if err != nil {
			errs = append(errs, err)
		} else {
			project.includes = includes
		}
		variables, err := readProjectVariables(project.path, project.name)
		if err != nil {
			errs = append(errs, err)
		}
		project.variables = variables
		alarms, err := readProjectAlarms(project.path, project.name)
		if err != nil {
			errs = append(errs, err)
		}
		project.alarms = alarms
		equipment, err := readProjectEquipment(project.path, project.name)
		if err != nil {
			errs = append(errs, err)
		}
		project.equipment = equipment
		projectsByPath[project.key] = project
		for _, includeName := range includes {
			matches := projectsByName[projectLookupKey(project.master, includeName)]
			if len(matches) == 0 {
				errs = append(errs, fmt.Errorf("project %q includes unknown project %q", project.name, includeName))
				continue
			}
			if len(matches) > 1 {
				errs = append(errs, fmt.Errorf("project %q includes ambiguous project name %q", project.name, includeName))
				continue
			}
			visit(matches[0])
		}
		if implicitInclude, ok := implicitIncludeProject(project, projectsByName); ok {
			visit(implicitInclude)
		}
		delete(visiting, project.key)
		visited[project.key] = true
	}
	for key := range seeds {
		visit(projectsByPath[key])
	}
	projectsByName = make(map[string][]projectInfo)
	for _, project := range projectsByPath {
		nameKey := projectLookupKey(project.master, project.name)
		projectsByName[nameKey] = append(projectsByName[nameKey], project)
	}
	for name := range projectsByName {
		sortProjects(projectsByName[name])
	}

	s.mu.Lock()
	s.projectsByPath = projectsByPath
	s.projectsByName = projectsByName
	s.projectRoots = projectRoots
	s.projectMasterPaths = masterPaths
	var removedDocuments []string
	for uri, document := range s.documents {
		if document.open || document.path == "" {
			continue
		}
		inside := false
		for _, root := range roots {
			if pathWithinRoot(root, document.path) {
				inside = true
				break
			}
		}
		if !inside {
			for _, root := range projectRoots {
				if pathWithinRoot(root, document.path) {
					inside = true
					break
				}
			}
		}
		if !inside {
			delete(s.documents, uri)
			s.allDocsCache = nil
			removedDocuments = append(removedDocuments, uri)
		}
	}
	s.mu.Unlock()

	for _, projectPath := range projectRoots {
		insideWorkspaceRoot := false
		for _, root := range roots {
			if pathWithinRoot(root, projectPath) {
				insideWorkspaceRoot = true
				break
			}
		}
		if !insideWorkspaceRoot {
			if err := s.indexWorkspace(projectPath); err != nil {
				errs = append(errs, err)
			}
		}
	}
	sort.Strings(removedDocuments)
	return errs, removedDocuments
}

func (s *Server) projectDocuments(currentURI string) []*sourceDocument {
	documents := s.allDocuments()
	var current *sourceDocument
	for _, document := range documents {
		if document.uri == currentURI {
			current = document
			break
		}
	}
	if current == nil || current.path == "" {
		return documents
	}

	s.mu.RLock()
	projects := make(map[string]projectInfo, len(s.projectsByPath))
	maps.Copy(projects, s.projectsByPath)
	projectsByName := make(map[string][]projectInfo, len(s.projectsByName))
	for name, matches := range s.projectsByName {
		projectsByName[name] = append([]projectInfo(nil), matches...)
	}
	s.mu.RUnlock()
	if len(projects) == 0 {
		return documents
	}

	projectKeys := make([]string, 0, len(projects))
	for key, project := range projects {
		if pathWithinRoot(project.path, current.path) {
			projectKeys = append(projectKeys, key)
		}
	}
	if len(projectKeys) == 0 {
		return documents
	}
	sort.Slice(projectKeys, func(i, j int) bool {
		return len(projects[projectKeys[i]].path) > len(projects[projectKeys[j]].path)
	})
	visible := make(map[string]struct{})
	visited := make(map[string]struct{})
	var visit func(projectInfo)
	visit = func(project projectInfo) {
		if _, ok := visited[project.key]; ok {
			return
		}
		visited[project.key] = struct{}{}
		visible[project.key] = struct{}{}
		for _, includeName := range project.includes {
			matches := projectsByName[projectLookupKey(project.master, includeName)]
			if len(matches) == 1 {
				visit(matches[0])
			}
		}
		if implicitInclude, ok := implicitIncludeProject(project, projectsByName); ok {
			visit(implicitInclude)
		}
	}
	visit(projects[projectKeys[0]])

	result := make([]*sourceDocument, 0)
	for _, document := range documents {
		for key := range visible {
			if pathWithinRoot(projects[key].path, document.path) {
				result = append(result, document)
				break
			}
		}
	}
	return result
}

func (s *Server) projectVariables(currentURI string) []projectVariable {
	var variables []projectVariable
	for _, project := range s.visibleProjects(currentURI) {
		variables = append(variables, project.variables...)
	}
	sort.Slice(variables, func(i, j int) bool {
		if !strings.EqualFold(variables[i].name, variables[j].name) {
			return strings.ToUpper(variables[i].name) < strings.ToUpper(variables[j].name)
		}
		if variables[i].project != variables[j].project {
			return variables[i].project < variables[j].project
		}
		return variables[i].name < variables[j].name
	})
	return variables
}

func (s *Server) projectLabels(currentURI string) []projectLabel {
	path, ok := uriToPath(currentURI)
	if !ok {
		return nil
	}

	s.mu.RLock()
	var current projectInfo
	for _, project := range s.projectsByPath {
		if pathWithinRoot(project.path, path) && len(project.path) > len(current.path) {
			current = project
		}
	}
	var labels []projectLabel
	if current.master != "" {
		for _, project := range s.projectsByPath {
			if project.master == current.master {
				labels = append(labels, project.labels...)
			}
		}
	}
	s.mu.RUnlock()

	sort.Slice(labels, func(i, j int) bool {
		if !strings.EqualFold(labels[i].name, labels[j].name) {
			return strings.ToUpper(labels[i].name) < strings.ToUpper(labels[j].name)
		}
		if labels[i].project != labels[j].project {
			return labels[i].project < labels[j].project
		}
		return labels[i].name < labels[j].name
	})
	return labels
}

func (s *Server) visibleProjects(currentURI string) []projectInfo {
	path, ok := uriToPath(currentURI)
	if !ok {
		return nil
	}

	s.mu.RLock()
	projects := make(map[string]projectInfo, len(s.projectsByPath))
	maps.Copy(projects, s.projectsByPath)
	projectsByName := make(map[string][]projectInfo, len(s.projectsByName))
	for name, matches := range s.projectsByName {
		projectsByName[name] = append([]projectInfo(nil), matches...)
	}
	s.mu.RUnlock()

	projectKeys := make([]string, 0, len(projects))
	for key, project := range projects {
		if pathWithinRoot(project.path, path) {
			projectKeys = append(projectKeys, key)
		}
	}
	if len(projectKeys) == 0 {
		return nil
	}
	sort.Slice(projectKeys, func(i, j int) bool {
		return len(projects[projectKeys[i]].path) > len(projects[projectKeys[j]].path)
	})

	visible := make(map[string]struct{})
	visited := make(map[string]struct{})
	var visit func(projectInfo)
	visit = func(project projectInfo) {
		if _, ok := visited[project.key]; ok {
			return
		}
		visited[project.key] = struct{}{}
		visible[project.key] = struct{}{}
		for _, includeName := range project.includes {
			matches := projectsByName[projectLookupKey(project.master, includeName)]
			if len(matches) == 1 {
				visit(matches[0])
			}
		}
		if implicitInclude, ok := implicitIncludeProject(project, projectsByName); ok {
			visit(implicitInclude)
		}
	}
	visit(projects[projectKeys[0]])

	visibleProjects := make([]projectInfo, 0, len(visible))
	for key := range visible {
		visibleProjects = append(visibleProjects, projects[key])
	}
	return visibleProjects
}

func (s *Server) allProjectVariables() []projectVariable {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var variables []projectVariable
	for key := range s.projectRoots {
		if project, ok := s.projectsByPath[key]; ok {
			variables = append(variables, project.variables...)
		}
	}
	sort.Slice(variables, func(i, j int) bool {
		if variables[i].tablePath != variables[j].tablePath {
			return variables[i].tablePath < variables[j].tablePath
		}
		return variables[i].name < variables[j].name
	})
	return variables
}

func (s *Server) allProjectLabels() []projectLabel {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var labels []projectLabel
	for _, project := range s.projectsByPath {
		labels = append(labels, project.labels...)
	}
	sort.Slice(labels, func(i, j int) bool {
		if labels[i].tablePath != labels[j].tablePath {
			return labels[i].tablePath < labels[j].tablePath
		}
		return labels[i].name < labels[j].name
	})
	return labels
}

func (s *Server) projectVariableMatches(name, currentURI string) []projectVariable {
	var matches []projectVariable
	for _, variable := range s.projectVariables(currentURI) {
		if strings.EqualFold(variable.name, name) {
			matches = append(matches, variable)
		}
	}
	return matches
}

func (s *Server) projectLabelMatches(name, currentURI string) []projectLabel {
	var matches []projectLabel
	for _, label := range s.projectLabels(currentURI) {
		if strings.EqualFold(label.name, name) {
			matches = append(matches, label)
		}
	}
	return matches
}

func (s *Server) projectEquipmentMatches(expression, currentURI string) ([]projectEquipment, []projectVariable) {
	var equipmentMatches []projectEquipment
	var variableMatches []projectVariable
	for _, project := range s.visibleProjects(currentURI) {
		for _, equipment := range project.equipment {
			if strings.EqualFold(equipment.name, expression) {
				equipmentMatches = append(equipmentMatches, equipment)
			}
		}
		for _, variable := range project.variables {
			if variable.equipment == "" || variable.item == "" {
				continue
			}
			if strings.EqualFold(variable.equipment+"."+variable.item, expression) {
				variableMatches = append(variableMatches, variable)
			}
		}
	}
	return equipmentMatches, variableMatches
}

// ProjectSymbols returns the symbols supplied by the project metadata visible to currentFile.
func (s *Server) ProjectSymbols(currentFile string) map[string]struct{} {
	currentURI := pathToURI(currentFile)
	symbols := make(map[string]struct{})
	for _, project := range s.visibleProjects(currentURI) {
		for _, variable := range project.variables {
			symbols[strings.ToUpper(variable.name)] = struct{}{}
			if variable.item != "" {
				symbols[strings.ToUpper(variable.item)] = struct{}{}
			}
			for segment := range strings.SplitSeq(variable.equipment, ".") {
				if segment != "" {
					symbols[strings.ToUpper(segment)] = struct{}{}
				}
			}
		}
		for _, alarm := range project.alarms {
			symbols[strings.ToUpper(alarm.tag)] = struct{}{}
		}
		for _, equipment := range project.equipment {
			for segment := range strings.SplitSeq(equipment.name, ".") {
				if segment != "" {
					symbols[strings.ToUpper(segment)] = struct{}{}
				}
			}
		}
	}

	for _, label := range s.projectLabels(currentURI) {
		symbols[strings.ToUpper(label.name)] = struct{}{}
	}
	return symbols
}

func (s *Server) projectAlarmMatches(tag, currentURI string) []projectAlarm {
	var matches []projectAlarm
	for _, project := range s.visibleProjects(currentURI) {
		for _, alarm := range project.alarms {
			if strings.EqualFold(alarm.tag, tag) {
				matches = append(matches, alarm)
			}
		}
	}
	return matches
}

// HasAlarmProperty reports whether property is a supported property on a visible project alarm.
func (s *Server) HasAlarmProperty(tag, property, currentFile string) bool {
	return isAlarmPropertyExtension(property) && len(s.projectAlarmMatches(tag, pathToURI(currentFile))) > 0
}

// HasProjectTagExtension reports whether extension is valid on a visible project tag.
func (s *Server) HasProjectTagExtension(tag, extension, currentFile string) bool {
	if !isTagExtension(extension) {
		return false
	}
	equipment, variables := s.projectEquipmentMatches(tag, pathToURI(currentFile))
	return len(equipment)+len(variables)+len(s.projectVariableMatches(tag, pathToURI(currentFile))) > 0
}

// HasProjectSymbol reports whether name is supplied by visible project DBF metadata.
func (s *Server) HasProjectSymbol(name, currentFile string) bool {
	_, found := s.ProjectSymbols(currentFile)[strings.ToUpper(name)]
	return found
}

func (s *Server) projectEquipmentCompletions(parent, currentURI string) []completionCandidate {
	candidates := make(map[string]completionCandidate)
	for _, project := range s.visibleProjects(currentURI) {
		for _, equipment := range project.equipment {
			if child, ok := dottedChild(parent, equipment.name); ok {
				candidates[strings.ToUpper(child)] = completionCandidate{
					label: child, detail: "Project equipment", kind: protocol.CompletionItemKindModule, rank: 1,
				}
			}
		}
		for _, variable := range project.variables {
			if variable.equipment == "" || variable.item == "" ||
				!strings.EqualFold(variable.equipment, parent) {
				continue
			}
			key := strings.ToUpper(variable.item)
			candidates[key] = completionCandidate{
				label: variable.item, detail: "Equipment item from " + variable.name,
				kind: protocol.CompletionItemKindField, rank: 0,
			}
		}
	}
	result := make([]completionCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		result = append(result, candidate)
	}
	sort.Slice(result, func(i, j int) bool {
		return strings.ToUpper(result[i].label) < strings.ToUpper(result[j].label)
	})
	return result
}

func (s *Server) projectEquipmentRoots(currentURI string) []completionCandidate {
	candidates := make(map[string]completionCandidate)
	for _, project := range s.visibleProjects(currentURI) {
		for _, equipment := range project.equipment {
			if strings.Contains(equipment.name, ".") {
				continue
			}
			key := strings.ToUpper(equipment.name)
			candidates[key] = completionCandidate{
				label: equipment.name, detail: "Project equipment", kind: protocol.CompletionItemKindModule, rank: 12,
			}
		}
	}
	result := make([]completionCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		result = append(result, candidate)
	}
	sort.Slice(result, func(i, j int) bool {
		return strings.ToUpper(result[i].label) < strings.ToUpper(result[j].label)
	})
	return result
}

func dottedChild(parent, candidate string) (string, bool) {
	if parent == "" {
		if candidate != "" && !strings.Contains(candidate, ".") {
			return candidate, true
		}
		return "", false
	}
	prefix := parent + "."
	if !strings.HasPrefix(strings.ToLower(candidate), strings.ToLower(prefix)) {
		return "", false
	}
	child := candidate[len(prefix):]
	if child == "" || strings.Contains(child, ".") {
		return "", false
	}
	return child, true
}

func (s *Server) projectDBFMatchCount(name, currentURI string) int {
	return len(s.projectVariableMatches(name, currentURI)) +
		len(s.projectAlarmMatches(name, currentURI)) +
		len(s.projectLabelMatches(name, currentURI))
}

func sortProjects(projects []projectInfo) {
	sort.Slice(projects, func(i, j int) bool {
		if len(projects[i].path) != len(projects[j].path) {
			return len(projects[i].path) > len(projects[j].path)
		}
		return projects[i].path < projects[j].path
	})
}

func projectLookupKey(masterPath, projectName string) string {
	return masterPath + "\x00" + strings.ToLower(projectName)
}

func implicitIncludeProject(project projectInfo, projectsByName map[string][]projectInfo) (projectInfo, bool) {
	if strings.EqualFold(project.name, "Include") {
		return projectInfo{}, false
	}
	matches := projectsByName[projectLookupKey(project.master, "Include")]
	if len(matches) != 1 {
		return projectInfo{}, false
	}
	return matches[0], true
}
