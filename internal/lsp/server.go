package lsp

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/davidjohnmiller/CicodeTools/internal/cicode"

	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

type sourceDocument struct {
	uri     string
	path    string
	text    string
	version int
	open    bool
	parsed  cicode.Document
}

type Server struct {
	mu                 sync.RWMutex
	documents          map[string]*sourceDocument
	workspaceRoots     map[string]string
	projectsByPath     map[string]projectInfo
	projectsByName     map[string][]projectInfo
	projectRoots       map[string]string
	projectMasterPaths map[string]string
	watchFiles         bool
	undeclaredNames    bool
	typeChecking       bool
	allDocsCache       []*sourceDocument
}

func NewServer() *Server {
	return &Server{
		documents:          make(map[string]*sourceDocument),
		workspaceRoots:     make(map[string]string),
		projectsByPath:     make(map[string]projectInfo),
		projectsByName:     make(map[string][]projectInfo),
		projectRoots:       make(map[string]string),
		projectMasterPaths: make(map[string]string),
	}
}

func (s *Server) Handler() *protocol.Handler {
	return &protocol.Handler{
		Initialize:                         s.initialize,
		Initialized:                        s.initialized,
		Shutdown:                           s.shutdown,
		WorkspaceDidChangeConfiguration:    s.didChangeConfiguration,
		WorkspaceDidChangeWorkspaceFolders: s.didChangeWorkspaceFolders,
		WorkspaceDidChangeWatchedFiles:     s.didChangeWatchedFiles,
		TextDocumentDidOpen:                s.didOpen,
		TextDocumentDidChange:              s.didChange,
		TextDocumentDidClose:               s.didClose,
		TextDocumentCompletion:             s.completion,
		TextDocumentHover:                  s.hover,
		TextDocumentSignatureHelp:          s.signatureHelp,
		TextDocumentDocumentSymbol:         s.documentSymbols,
		TextDocumentDocumentHighlight:      s.documentHighlights,
		TextDocumentDefinition:             s.definition,
		TextDocumentReferences:             s.references,
		TextDocumentPrepareCallHierarchy:   s.prepareCallHierarchy,
		CallHierarchyIncomingCalls:         s.callHierarchyIncomingCalls,
		CallHierarchyOutgoingCalls:         s.callHierarchyOutgoingCalls,
		TextDocumentRename:                 s.rename,
		TextDocumentCodeAction:             s.codeActions,
		TextDocumentCodeLens:               s.codeLens,
		TextDocumentFormatting:             s.formatting,
		TextDocumentFoldingRange:           s.foldingRanges,
		TextDocumentSemanticTokensFull:     s.semanticTokensFull,
		WorkspaceExecuteCommand:            s.executeCommand,
		WorkspaceSymbol:                    s.workspaceSymbols,
	}
}

func (s *Server) registerFileWatchers(ctx *glsp.Context) {
	s.mu.RLock()
	watchFiles := s.watchFiles
	s.mu.RUnlock()
	if !watchFiles || ctx == nil || ctx.Call == nil {
		return
	}
	kind := protocol.WatchKindCreate | protocol.WatchKindChange | protocol.WatchKindDelete
	ctx.Call(protocol.ServerClientRegisterCapability, protocol.RegistrationParams{
		Registrations: []protocol.Registration{{
			ID:     "cicode-lsp-ci-files",
			Method: string(protocol.MethodWorkspaceDidChangeWatchedFiles),
			RegisterOptions: protocol.DidChangeWatchedFilesRegistrationOptions{
				Watchers: []protocol.FileSystemWatcher{{
					GlobPattern: "**/*.{ci,CI,Ci,cI,DBF,DbF,DBf,Dbf,dBF,dBf,dbF,dbf}",
					Kind:        &kind,
				}},
			},
		}},
	}, nil)
}

func (s *Server) initialized(ctx *glsp.Context, _ *protocol.InitializedParams) error {
	s.registerFileWatchers(ctx)
	s.publishWorkspaceDiagnostics(ctx)
	return nil
}

func (s *Server) applyInitializationOptions(options any) {
	root, ok := options.(map[string]any)
	if !ok {
		return
	}
	if enabled, ok := root["undeclaredNames"].(bool); ok {
		s.mu.Lock()
		s.undeclaredNames = enabled
		s.mu.Unlock()
	}
	if enabled, ok := root["typeChecking"].(bool); ok {
		s.mu.Lock()
		s.typeChecking = enabled
		s.mu.Unlock()
	}
}

func (s *Server) didChangeConfiguration(ctx *glsp.Context, params *protocol.DidChangeConfigurationParams) error {
	settings, ok := params.Settings.(map[string]any)
	if ok {
		if cicodeSettings, ok := settings["cicode"].(map[string]any); ok {
			if diagnostics, ok := cicodeSettings["diagnostics"].(map[string]any); ok {
				if enabled, ok := diagnostics["undeclaredNames"].(bool); ok {
					s.mu.Lock()
					s.undeclaredNames = enabled
					s.mu.Unlock()
					s.publishWorkspaceDiagnostics(ctx)
				}
				if enabled, ok := diagnostics["typeChecking"].(bool); ok {
					s.mu.Lock()
					s.typeChecking = enabled
					s.mu.Unlock()
					s.publishWorkspaceDiagnostics(ctx)
				}
			}
		}
	}
	return nil
}

func (s *Server) initialize(ctx *glsp.Context, params *protocol.InitializeParams) (any, error) {
	s.applyInitializationOptions(params.InitializationOptions)
	var roots []string
	var indexErrors []error
	for _, folder := range params.WorkspaceFolders {
		if path, ok := uriToPath(folder.URI); ok {
			roots = append(roots, path)
		} else {
			indexErrors = append(indexErrors, fmt.Errorf("workspace folder has a non-file URI: %s", folder.URI))
		}
	}
	if len(roots) == 0 && params.RootURI != nil {
		if path, ok := uriToPath(*params.RootURI); ok {
			roots = append(roots, path)
		} else {
			indexErrors = append(indexErrors, fmt.Errorf("workspace root has a non-file URI: %s", *params.RootURI))
		}
	}
	if len(roots) == 0 && params.RootPath != nil {
		roots = append(roots, *params.RootPath)
	}
	s.mu.Lock()
	s.watchFiles = params.Capabilities.Workspace != nil &&
		params.Capabilities.Workspace.DidChangeWatchedFiles != nil &&
		params.Capabilities.Workspace.DidChangeWatchedFiles.DynamicRegistration != nil &&
		*params.Capabilities.Workspace.DidChangeWatchedFiles.DynamicRegistration
	s.mu.Unlock()

	for _, root := range roots {
		if err := s.addWorkspaceRoot(root); err != nil {
			indexErrors = append(indexErrors, err)
		}
	}
	logErrors(ctx, "workspace indexing", indexErrors)
	projectErrors, removedProjectDocuments := s.rebuildProjectMetadata()
	logProjectErrors(ctx, projectErrors)
	publishRemovedDocuments(ctx, removedProjectDocuments)

	fullSync := protocol.TextDocumentSyncKindFull
	version := "0.4.0"
	capabilities := protocol.ServerCapabilities{
		TextDocumentSync:          protocol.TextDocumentSyncOptions{OpenClose: &protocol.True, Change: &fullSync},
		CompletionProvider:        &protocol.CompletionOptions{},
		HoverProvider:             true,
		SignatureHelpProvider:     &protocol.SignatureHelpOptions{TriggerCharacters: []string{"(", ","}, RetriggerCharacters: []string{",", ")"}},
		DocumentSymbolProvider:    true,
		DocumentHighlightProvider: true,
		DefinitionProvider:        true,
		WorkspaceSymbolProvider:   true,
		ReferencesProvider:        true,
		CallHierarchyProvider:     true,
		RenameProvider:            &protocol.RenameOptions{},
		CodeLensProvider:          &protocol.CodeLensOptions{},
		FoldingRangeProvider:      true,
		ExecuteCommandProvider: &protocol.ExecuteCommandOptions{
			Commands: []string{"cicode.getFunctionDoc", "cicode.getFunctionHelp"},
		},
		CodeActionProvider: &protocol.CodeActionOptions{
			CodeActionKinds: []protocol.CodeActionKind{protocol.CodeActionKindQuickFix},
		},
		DocumentFormattingProvider: true,
		SemanticTokensProvider: &protocol.SemanticTokensOptions{
			Legend: protocol.SemanticTokensLegend{TokenTypes: semanticTokenTypes},
			Full:   true,
		},
	}
	if params.Capabilities.Workspace != nil && params.Capabilities.Workspace.WorkspaceFolders != nil &&
		*params.Capabilities.Workspace.WorkspaceFolders {
		supported := true
		capabilities.Workspace = &protocol.ServerCapabilitiesWorkspace{
			WorkspaceFolders: &protocol.WorkspaceFoldersServerCapabilities{
				Supported:           &supported,
				ChangeNotifications: &protocol.BoolOrString{Value: true},
			},
		}
	}
	return protocol.InitializeResult{
		Capabilities: capabilities,
		ServerInfo:   &protocol.InitializeResultServerInfo{Name: "cicode-lsp", Version: &version},
	}, nil
}

func logWarning(ctx *glsp.Context, message string) {
	if ctx == nil || ctx.Notify == nil {
		return
	}
	ctx.Notify(protocol.ServerWindowLogMessage, protocol.LogMessageParams{
		Type:    protocol.MessageTypeWarning,
		Message: message,
	})
}

func logErrors(ctx *glsp.Context, operation string, errs []error) {
	if len(errs) == 0 {
		return
	}
	logWarning(ctx, fmt.Sprintf("Cicode %s encountered %d error(s), first: %v", operation, len(errs), errs[0]))
}

func logProjectErrors(ctx *glsp.Context, errs []error) {
	if len(errs) == 0 {
		return
	}
	details := make([]string, 0, min(len(errs), 10))
	for _, err := range errs[:min(len(errs), 10)] {
		details = append(details, err.Error())
	}
	if len(errs) > len(details) {
		details = append(details, fmt.Sprintf("%d additional error(s) omitted", len(errs)-len(details)))
	}
	logWarning(ctx, fmt.Sprintf("Cicode project metadata resolution encountered %d error(s): %s", len(errs), strings.Join(details, "; ")))
}

func (s *Server) addWorkspaceRoot(root string) error {
	absolute, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	absolute = filepath.Clean(absolute)
	s.mu.Lock()
	s.workspaceRoots[workspacePathKey(absolute)] = absolute
	s.mu.Unlock()
	return s.indexWorkspace(absolute)
}

// IndexWorkspace indexes source and project metadata under root for offline tools.
func (s *Server) IndexWorkspace(root string) error {
	if err := s.addWorkspaceRoot(root); err != nil {
		return err
	}
	projectErrors, _ := s.rebuildProjectMetadata()
	return errors.Join(projectErrors...)
}

func (s *Server) removeWorkspaceRoot(root string) []string {
	absolute, err := filepath.Abs(root)
	if err != nil {
		return nil
	}
	key := workspacePathKey(filepath.Clean(absolute))
	s.mu.Lock()
	delete(s.workspaceRoots, key)
	removed := make([]string, 0)
	roots := make([]string, 0, len(s.workspaceRoots))
	for _, current := range s.workspaceRoots {
		roots = append(roots, current)
	}
	for uri, document := range s.documents {
		if document.open || document.path == "" || !pathWithinRoot(absolute, document.path) {
			continue
		}
		stillInWorkspace := false
		for _, current := range roots {
			if pathWithinRoot(current, document.path) {
				stillInWorkspace = true
				break
			}
		}
		if !stillInWorkspace {
			delete(s.documents, uri)
			removed = append(removed, uri)
		}
	}
	s.allDocsCache = nil
	s.mu.Unlock()
	return removed
}

func (s *Server) didChangeWorkspaceFolders(ctx *glsp.Context, params *protocol.DidChangeWorkspaceFoldersParams) error {
	var indexErrors []error
	var removedDocuments []string
	for _, folder := range params.Event.Removed {
		if path, ok := uriToPath(folder.URI); ok {
			removedDocuments = append(removedDocuments, s.removeWorkspaceRoot(path)...)
		} else {
			indexErrors = append(indexErrors, fmt.Errorf("removed workspace folder has a non-file URI: %s", folder.URI))
		}
	}
	for _, folder := range params.Event.Added {
		path, ok := uriToPath(folder.URI)
		if !ok {
			indexErrors = append(indexErrors, errors.New("workspace folder has a non-file URI: "+string(folder.URI)))
			continue
		}
		if err := s.addWorkspaceRoot(path); err != nil {
			indexErrors = append(indexErrors, err)
		}
	}
	logErrors(ctx, "workspace indexing", indexErrors)
	projectErrors, removedProjectDocuments := s.rebuildProjectMetadata()
	logProjectErrors(ctx, projectErrors)
	removedDocuments = append(removedDocuments, removedProjectDocuments...)
	for _, uri := range removedDocuments {
		publishSyntaxDiagnostics(ctx, uri, "", nil)
	}
	s.publishWorkspaceDiagnostics(ctx)
	return nil
}

func (s *Server) didChangeWatchedFiles(ctx *glsp.Context, params *protocol.DidChangeWatchedFilesParams) error {
	var refreshErrors []error
	changed := false
	metadataChanged := false
	for _, change := range params.Changes {
		path, ok := uriToPath(change.URI)
		if !ok {
			continue
		}
		if isProjectDBF(path) && s.isProjectMetadataPath(path) {
			switch change.Type {
			case protocol.FileChangeTypeCreated, protocol.FileChangeTypeChanged, protocol.FileChangeTypeDeleted:
				metadataChanged = true
				changed = true
			}
			continue
		}
		if !isCicodeFile(path) || s.isExcludedWorkspacePath(path) || !s.isWorkspacePath(path) {
			continue
		}
		switch change.Type {
		case protocol.FileChangeTypeCreated, protocol.FileChangeTypeChanged, protocol.FileChangeTypeDeleted:
			if err := s.refreshDiskDocument(string(change.URI), path); err != nil {
				refreshErrors = append(refreshErrors, err)
			}
			changed = true
			if change.Type == protocol.FileChangeTypeDeleted && s.getDocument(string(change.URI)) == nil {
				publishSyntaxDiagnostics(ctx, string(change.URI), "", nil)
			}
		}
	}
	logErrors(ctx, "workspace refresh", refreshErrors)
	if metadataChanged {
		projectErrors, removedDocuments := s.rebuildProjectMetadata()
		logProjectErrors(ctx, projectErrors)
		publishRemovedDocuments(ctx, removedDocuments)
	}
	if changed {
		s.publishWorkspaceDiagnostics(ctx)
	}
	return nil
}

func publishRemovedDocuments(ctx *glsp.Context, uris []string) {
	sort.Strings(uris)
	previous := ""
	for _, uri := range uris {
		if uri == previous {
			continue
		}
		publishSyntaxDiagnostics(ctx, uri, "", nil)
		previous = uri
	}
}

func (s *Server) isWorkspacePath(path string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, root := range s.workspaceRoots {
		if pathWithinRoot(root, path) {
			return true
		}
	}
	for _, root := range s.projectRoots {
		if pathWithinRoot(root, path) {
			return true
		}
	}
	return false
}

func (s *Server) isExcludedWorkspacePath(path string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	roots := make([]string, 0, len(s.workspaceRoots)+len(s.projectRoots))
	for _, root := range s.workspaceRoots {
		roots = append(roots, root)
	}
	for _, root := range s.projectRoots {
		roots = append(roots, root)
	}
	for _, root := range roots {
		if !pathWithinRoot(root, path) {
			continue
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			continue
		}
		for component := range strings.SplitSeq(relative, string(os.PathSeparator)) {
			if strings.HasPrefix(component, ".") || strings.EqualFold(component, "bin") || strings.EqualFold(component, "obj") {
				return true
			}
		}
	}
	return false
}

func (s *Server) workspaceSymbols(_ *glsp.Context, params *protocol.WorkspaceSymbolParams) ([]protocol.SymbolInformation, error) {
	query := strings.ToLower(params.Query)
	documents := s.allDocuments()
	symbols := make([]protocol.SymbolInformation, 0)
	for _, document := range documents {
		for _, symbol := range document.parsed.Symbols {
			if symbol.Scope != "" || !containsFoldASCII(symbol.Name, query) {
				continue
			}
			kind := protocol.SymbolKindVariable
			if symbol.Kind == cicode.Function {
				kind = protocol.SymbolKindFunction
			}
			symbols = append(symbols, protocol.SymbolInformation{
				Name:     symbol.Name,
				Kind:     kind,
				Location: location(document.uri, symbol.Span, document.text),
			})
		}
	}
	for _, variable := range s.allProjectVariables() {
		if !containsFoldASCII(variable.name, query) {
			continue
		}
		containerName := variable.project
		symbols = append(symbols, protocol.SymbolInformation{
			Name:          variable.name,
			Kind:          protocol.SymbolKindVariable,
			Location:      location(pathToURI(variable.tablePath), cicode.Span{}, ""),
			ContainerName: &containerName,
		})
	}
	for _, label := range s.allProjectLabels() {
		if !containsFoldASCII(label.name, query) {
			continue
		}
		containerName := label.project
		symbols = append(symbols, protocol.SymbolInformation{
			Name:          label.name,
			Kind:          protocol.SymbolKindConstant,
			Location:      location(pathToURI(label.tablePath), cicode.Span{}, ""),
			ContainerName: &containerName,
		})
	}
	return symbols, nil
}

func containsFoldASCII(s, subLower string) bool {
	if len(subLower) == 0 {
		return true
	}
	if len(subLower) > len(s) {
		return false
	}
	hasNonASCII := false
	for i := 0; i < len(subLower); i++ {
		if subLower[i] >= 128 { // utf8.RuneSelf
			hasNonASCII = true
			break
		}
	}
	if !hasNonASCII {
		for i := 0; i < len(s); i++ {
			if s[i] >= 128 {
				hasNonASCII = true
				break
			}
		}
	}
	if hasNonASCII {
		return strings.Contains(strings.ToLower(s), subLower)
	}

	maxStart := len(s) - len(subLower)
	first := subLower[0]
	for i := 0; i <= maxStart; i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != first {
			continue
		}
		match := true
		for j := 1; j < len(subLower); j++ {
			cj := s[i+j]
			if cj >= 'A' && cj <= 'Z' {
				cj += 'a' - 'A'
			}
			if cj != subLower[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func (s *Server) shutdown(_ *glsp.Context) error {
	return nil
}

func (s *Server) didOpen(ctx *glsp.Context, params *protocol.DidOpenTextDocumentParams) error {
	uri := params.TextDocument.URI
	previous := s.getDocument(uri)
	s.setDocument(uri, params.TextDocument.Text, int(params.TextDocument.Version), true)
	document := s.getDocument(uri)
	if previous == nil || !sameFunctionDeclarations(previous.parsed.Functions, document.parsed.Functions) {
		s.publishWorkspaceDiagnostics(ctx)
	} else {
		s.publishDocumentDiagnostics(ctx, document)
	}
	return nil
}

func (s *Server) didChange(ctx *glsp.Context, params *protocol.DidChangeTextDocumentParams) error {
	document := s.getDocument(params.TextDocument.URI)
	version := int(params.TextDocument.Version)
	if document != nil && document.open && version <= document.version {
		return nil
	}
	previous := document
	if document == nil {
		document = &sourceDocument{uri: params.TextDocument.URI}
	}
	text := document.text
	for _, rawChange := range params.ContentChanges {
		switch change := rawChange.(type) {
		case protocol.TextDocumentContentChangeEventWhole:
			text = change.Text
		case protocol.TextDocumentContentChangeEvent:
			if change.Range == nil {
				text = change.Text
				continue
			}
			start := cicode.OffsetAt(text, int(change.Range.Start.Line), int(change.Range.Start.Character))
			end := cicode.OffsetAt(text, int(change.Range.End.Line), int(change.Range.End.Character))
			if start <= end {
				text = text[:start] + change.Text + text[end:]
			}
		case *protocol.TextDocumentContentChangeEventWhole:
			if change != nil {
				text = change.Text
			}
		case *protocol.TextDocumentContentChangeEvent:
			if change == nil {
				continue
			}
			if change.Range == nil {
				text = change.Text
				continue
			}
			start := cicode.OffsetAt(text, int(change.Range.Start.Line), int(change.Range.Start.Character))
			end := cicode.OffsetAt(text, int(change.Range.End.Line), int(change.Range.End.Character))
			if start <= end {
				text = text[:start] + change.Text + text[end:]
			}
		}
	}
	s.setDocument(params.TextDocument.URI, text, version, true)
	document = s.getDocument(params.TextDocument.URI)
	if previous == nil || !sameFunctionDeclarations(previous.parsed.Functions, document.parsed.Functions) {
		s.publishWorkspaceDiagnostics(ctx)
	} else {
		s.publishDocumentDiagnostics(ctx, document)
	}
	return nil
}

func (s *Server) didClose(ctx *glsp.Context, params *protocol.DidCloseTextDocumentParams) error {
	uri := params.TextDocument.URI
	previous := s.getDocument(uri)
	s.mu.Lock()
	if document := s.documents[uri]; document != nil {
		closedDocument := *document
		closedDocument.open = false
		s.documents[uri] = &closedDocument
		s.allDocsCache = nil
	}
	s.mu.Unlock()
	if path, ok := uriToPath(uri); ok {
		if !s.isWorkspacePath(path) || s.isExcludedWorkspacePath(path) {
			s.mu.Lock()
			if document := s.documents[uri]; document != nil && !document.open {
				delete(s.documents, uri)
				s.allDocsCache = nil
			}
			s.mu.Unlock()
		} else if err := s.refreshDiskDocument(uri, path); err != nil {
			logWarning(ctx, "Cicode document could not be refreshed after close: "+err.Error())
		}
	}
	document := s.getDocument(uri)
	if document == nil || !s.isWorkspaceDocument(document) {
		publishSyntaxDiagnostics(ctx, uri, "", nil)
		if previous != nil && s.isWorkspacePath(previous.path) {
			s.publishWorkspaceDiagnostics(ctx)
		}
	} else {
		if previous == nil || !sameFunctionDeclarations(previous.parsed.Functions, document.parsed.Functions) {
			s.publishWorkspaceDiagnostics(ctx)
		} else {
			s.publishDocumentDiagnostics(ctx, document)
		}
	}
	return nil
}

func (s *Server) documentSymbols(_ *glsp.Context, params *protocol.DocumentSymbolParams) (any, error) {
	document := s.loadDocument(params.TextDocument.URI)
	if document == nil {
		return []protocol.DocumentSymbol{}, nil
	}
	symbols := make([]protocol.DocumentSymbol, 0, len(document.parsed.Symbols))
	for _, symbol := range document.parsed.Symbols {
		range_ := spanRange(document.text, symbol.Span)
		kind := protocol.SymbolKindVariable
		if symbol.Kind == cicode.Function {
			kind = protocol.SymbolKindFunction
		}
		symbols = append(symbols, protocol.DocumentSymbol{
			Name:           symbol.Name,
			Kind:           kind,
			Range:          range_,
			SelectionRange: range_,
		})
	}
	return symbols, nil
}

func (s *Server) definition(_ *glsp.Context, params *protocol.DefinitionParams) (any, error) {
	document := s.loadDocument(params.TextDocument.URI)
	if document == nil {
		return nil, nil
	}
	offset := cicode.OffsetAt(document.text, int(params.Position.Line), int(params.Position.Character))
	if segments, segmentIndex, span, ok := cicode.DottedIdentifierAt(document.text, offset); ok && segmentIndex > 0 {
		base := strings.Join(segments, ".")
		tagElement := isTagExtension(segments[len(segments)-1])
		if tagElement {
			base = strings.Join(segments[:len(segments)-1], ".")
		}
		equipment, variables := s.projectEquipmentMatches(base, document.uri)
		var alarms []projectAlarm
		if tagElement && isAlarmPropertyExtension(segments[len(segments)-1]) {
			alarms = s.projectAlarmMatches(base, document.uri)
		}
		if len(equipment)+len(variables)+len(alarms) == 1 {
			if len(variables) == 1 {
				return location(pathToURI(variables[0].tablePath), cicode.Span{}, ""), nil
			}
			if len(alarms) == 1 {
				return location(pathToURI(alarms[0].tablePath), cicode.Span{}, ""), nil
			}
			return location(pathToURI(equipment[0].tablePath), cicode.Span{}, ""), nil
		}
		if tagElement && !strings.Contains(base, ".") {
			offset = span.Start
		}
	}
	name, scope, declaration := identifierAt(document, offset)
	if name == "" {
		return nil, nil
	}
	if declaration == nil && s.projectDBFMatchCount(name, document.uri) > 0 {
		return nil, nil
	}
	if declaration != nil {
		return location(declaration.uri, declaration.symbol.Span, declaration.document.text), nil
	}
	for _, candidate := range s.resolve(name, scope, document.uri) {
		return location(candidate.uri, candidate.symbol.Span, candidate.document.text), nil
	}
	return nil, nil
}

func (s *Server) documentHighlights(_ *glsp.Context, params *protocol.DocumentHighlightParams) ([]protocol.DocumentHighlight, error) {
	document := s.loadDocument(params.TextDocument.URI)
	if document == nil {
		return []protocol.DocumentHighlight{}, nil
	}
	offset := cicode.OffsetAt(document.text, int(params.Position.Line), int(params.Position.Character))
	name, scope, declaration := identifierAt(document, offset)
	if name == "" {
		return []protocol.DocumentHighlight{}, nil
	}
	if declaration == nil {
		resolved := s.resolve(name, scope, document.uri)
		if len(resolved) == 0 {
			return []protocol.DocumentHighlight{}, nil
		}
		declaration = &resolved[0]
	}

	targetName := declaration.symbol.Name
	targetScope := declaration.symbol.Scope
	spans := make([]cicode.Span, 0)
	for _, symbol := range document.parsed.Symbols {
		if !strings.EqualFold(symbol.Name, targetName) {
			continue
		}
		if !strings.EqualFold(symbol.Scope, targetScope) {
			continue
		}
		spans = append(spans, symbol.Span)
	}
	for _, reference := range document.parsed.References {
		if !strings.EqualFold(reference.Name, targetName) {
			continue
		}
		if targetScope != "" {
			if !strings.EqualFold(reference.Scope, targetScope) {
				continue
			}
		} else if reference.Scope != "" && hasLocal(document, reference.Name, reference.Scope) {
			continue
		}
		spans = append(spans, reference.Span)
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].Start < spans[j].Start })
	kind := protocol.DocumentHighlightKindText
	highlights := make([]protocol.DocumentHighlight, 0, len(spans))
	for _, span := range spans {
		highlights = append(highlights, protocol.DocumentHighlight{
			Range: spanRange(document.text, span),
			Kind:  &kind,
		})
	}
	return highlights, nil
}

func (s *Server) references(_ *glsp.Context, params *protocol.ReferenceParams) ([]protocol.Location, error) {
	document := s.loadDocument(params.TextDocument.URI)
	if document == nil {
		return []protocol.Location{}, nil
	}
	offset := cicode.OffsetAt(document.text, int(params.Position.Line), int(params.Position.Character))
	if segments, segmentIndex, span, ok := cicode.DottedIdentifierAt(document.text, offset); ok && segmentIndex > 0 {
		base := strings.Join(segments, ".")
		tagElement := isTagExtension(segments[len(segments)-1])
		if tagElement {
			base = strings.Join(segments[:len(segments)-1], ".")
		}
		equipment, variables := s.projectEquipmentMatches(base, document.uri)
		var alarms []projectAlarm
		if tagElement && isAlarmPropertyExtension(segments[len(segments)-1]) {
			alarms = s.projectAlarmMatches(base, document.uri)
		}
		if len(equipment)+len(variables)+len(alarms) > 0 {
			if len(equipment)+len(variables)+len(alarms) != 1 {
				return []protocol.Location{}, nil
			}
			locations := make([]protocol.Location, 0)
			for _, candidate := range s.projectDocuments(document.uri) {
				for _, dotted := range cicode.DottedIdentifiers(candidate.text) {
					dottedName := strings.Join(dotted.Segments, ".")
					if strings.EqualFold(dottedName, base) ||
						tagElement && strings.EqualFold(dottedName, strings.Join(segments, ".")) {
						locations = append(locations, location(candidate.uri, dotted.Span, candidate.text))
					}
				}
			}
			if len(locations) == 0 {
				locations = append(locations, location(document.uri, span, document.text))
			}
			return locations, nil
		}
		if tagElement && !strings.Contains(base, ".") {
			offset = span.Start
		}
	}
	name, scope, declaration := identifierAt(document, offset)
	if name == "" {
		return []protocol.Location{}, nil
	}
	if declaration != nil {
		scope = declaration.symbol.Scope
	} else {
		dbfMatchCount := s.projectDBFMatchCount(name, document.uri)
		if dbfMatchCount > 1 && len(s.resolve(name, scope, document.uri)) == 0 {
			return []protocol.Location{}, nil
		}
		if dbfMatchCount == 1 && !hasLocal(document, name, scope) {
			scope = ""
		}
	}
	documents := s.projectDocuments(document.uri)
	locations := make([]protocol.Location, 0)
	for _, candidate := range documents {
		for _, symbol := range candidate.parsed.Symbols {
			if !strings.EqualFold(symbol.Name, name) || !params.Context.IncludeDeclaration {
				continue
			}
			if scope != "" && (candidate.uri != document.uri || !strings.EqualFold(symbol.Scope, scope)) {
				continue
			}
			if scope == "" && symbol.Scope != "" {
				continue
			}
			locations = append(locations, location(candidate.uri, symbol.Span, candidate.text))
		}
		for _, reference := range candidate.parsed.References {
			if !strings.EqualFold(reference.Name, name) {
				continue
			}
			if scope != "" {
				if candidate.uri != document.uri || !strings.EqualFold(reference.Scope, scope) {
					continue
				}
			} else if reference.Scope != "" && hasLocal(candidate, reference.Name, reference.Scope) {
				continue
			}
			locations = append(locations, location(candidate.uri, reference.Span, candidate.text))
		}
	}
	return locations, nil
}

type symbolLocation struct {
	document *sourceDocument
	symbol   cicode.Symbol
	uri      string
}

func identifierAt(document *sourceDocument, offset int) (string, string, *symbolLocation) {
	for _, symbol := range document.parsed.Symbols {
		if contains(symbol.Span, offset) {
			return symbol.Name, symbol.Scope, &symbolLocation{document: document, symbol: symbol, uri: document.uri}
		}
	}
	for _, reference := range document.parsed.References {
		if contains(reference.Span, offset) {
			return reference.Name, reference.Scope, nil
		}
	}
	return "", "", nil
}

func (s *Server) resolve(name, scope, currentURI string) []symbolLocation {
	documents := s.projectDocuments(currentURI)
	matches := make([]symbolLocation, 0)
	if scope != "" {
		for _, document := range documents {
			if document.uri != currentURI {
				continue
			}
			for _, symbol := range document.parsed.Symbols {
				if strings.EqualFold(symbol.Scope, scope) && strings.EqualFold(symbol.Name, name) {
					matches = append(matches, symbolLocation{document: document, symbol: symbol, uri: document.uri})
				}
			}
		}
		if len(matches) > 0 {
			return uniqueSymbol(matches)
		}
	}
	for _, document := range documents {
		for _, symbol := range document.parsed.Symbols {
			if symbol.Scope == "" && strings.EqualFold(symbol.Name, name) {
				matches = append(matches, symbolLocation{document: document, symbol: symbol, uri: document.uri})
			}
		}
	}
	return uniqueSymbol(matches)
}

func uniqueSymbol(matches []symbolLocation) []symbolLocation {
	if len(matches) != 1 {
		return nil
	}
	return matches
}

func (s *Server) setDocument(uri, text string, version int, open bool) {
	path, _ := uriToPath(uri)
	document := &sourceDocument{
		uri: uri, path: path, text: text, version: version, open: open,
		parsed: cicode.Parse(text),
	}
	s.mu.Lock()
	s.documents[uri] = document
	s.allDocsCache = nil
	s.mu.Unlock()
}

func (s *Server) setDiskDocumentIfClosed(uri, text string) {
	path, _ := uriToPath(uri)
	document := &sourceDocument{
		uri: uri, path: path, text: text,
		parsed: cicode.Parse(text),
	}
	s.mu.Lock()
	if current := s.documents[uri]; current != nil && current.open {
		s.mu.Unlock()
		return
	}
	s.documents[uri] = document
	s.allDocsCache = nil
	s.mu.Unlock()
}

func publishSyntaxDiagnostics(ctx *glsp.Context, uri, text string, version *protocol.UInteger) {
	if ctx == nil || ctx.Notify == nil {
		return
	}

	diagnostics := make([]protocol.Diagnostic, 0)
	for _, diagnostic := range cicode.Validate(text) {
		diagnostics = append(diagnostics, protocolDiagnostic(text, diagnostic))
	}
	ctx.Notify(protocol.ServerTextDocumentPublishDiagnostics, protocol.PublishDiagnosticsParams{
		URI:         uri,
		Version:     version,
		Diagnostics: diagnostics,
	})
}

func (s *Server) publishDocumentDiagnostics(ctx *glsp.Context, document *sourceDocument) {
	if document == nil {
		return
	}
	var version *protocol.UInteger
	if document.open {
		versionValue := protocol.UInteger(document.version)
		version = &versionValue
	}
	diagnostics := make([]protocol.Diagnostic, 0)
	for _, diagnostic := range s.diagnosticsForDocument(document) {
		diagnostics = append(diagnostics, protocolDiagnostic(document.text, diagnostic))
	}
	if ctx != nil && ctx.Notify != nil {
		ctx.Notify(protocol.ServerTextDocumentPublishDiagnostics, protocol.PublishDiagnosticsParams{
			URI:         protocol.DocumentUri(document.uri),
			Version:     version,
			Diagnostics: diagnostics,
		})
	}
}

func (s *Server) publishWorkspaceDiagnostics(ctx *glsp.Context) {
	for _, document := range s.allDocuments() {
		if s.isWorkspaceDocument(document) || document.open {
			s.publishDocumentDiagnostics(ctx, document)
		}
	}
}

func (s *Server) diagnosticsForDocument(document *sourceDocument) []cicode.Diagnostic {
	var projectFunctions []cicode.FunctionDeclaration
	knownNames := StandardFunctionNames()
	standardParameterTypes := make(map[string][]string)
	for name := range knownNames {
		if parameterTypes, ok := StandardFunctionParameterTypes(name); ok {
			standardParameterTypes[name] = parameterTypes
		}
	}
	if s.isWorkspaceDocument(document) {
		for _, candidate := range s.projectDocuments(document.uri) {
			if candidate.uri != document.uri && s.isWorkspaceDocument(candidate) {
				projectFunctions = append(projectFunctions, candidate.parsed.Functions...)
			}
		}
		for name := range s.ProjectSymbols(document.path) {
			knownNames[name] = struct{}{}
		}
	}
	s.mu.RLock()
	undeclaredNames := s.undeclaredNames
	typeChecking := s.typeChecking
	s.mu.RUnlock()
	return cicode.ValidateWithOptions(document.text, cicode.ValidationOptions{
		ProjectFunctions:               projectFunctions,
		ObsoleteFunctions:              ObsoleteStandardFunctions(),
		StandardFunctionParameterTypes: standardParameterTypes,
		KnownNames:                     knownNames,
		UnusedVariables:                true,
		UndeclaredNames:                undeclaredNames,
		TypeChecking:                   typeChecking,
	})
}

func (s *Server) isWorkspaceDocument(document *sourceDocument) bool {
	return document != nil && document.path != "" &&
		s.isWorkspacePath(document.path) && !s.isExcludedWorkspacePath(document.path)
}

func sameFunctionDeclarations(left, right []cicode.FunctionDeclaration) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if !strings.EqualFold(left[index].Name, right[index].Name) ||
			left[index].Parameters != right[index].Parameters ||
			left[index].RequiredParameters != right[index].RequiredParameters ||
			left[index].HasParameterList != right[index].HasParameterList ||
			left[index].Complete != right[index].Complete ||
			left[index].Private != right[index].Private {
			return false
		}
	}
	return true
}

func protocolDiagnostic(text string, diagnostic cicode.Diagnostic) protocol.Diagnostic {
	severity := protocol.DiagnosticSeverityError
	if diagnostic.Severity == cicode.DiagnosticWarning {
		severity = protocol.DiagnosticSeverityWarning
	}
	source := "cicode-lsp"
	var code *protocol.IntegerOrString
	if diagnostic.Code != "" {
		code = &protocol.IntegerOrString{Value: diagnostic.Code}
	}
	return protocol.Diagnostic{
		Range:    spanRange(text, diagnostic.Span),
		Severity: &severity,
		Code:     code,
		Source:   &source,
		Message:  diagnostic.Message,
	}
}

func (s *Server) getDocument(uri string) *sourceDocument {
	s.mu.RLock()
	document := s.documents[uri]
	s.mu.RUnlock()
	return document
}

func (s *Server) loadDocument(uri string) *sourceDocument {
	if document := s.getDocument(uri); document != nil {
		return document
	}
	path, ok := uriToPath(uri)
	if !ok || !isCicodeFile(path) {
		return nil
	}
	text, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	s.setDocument(uri, string(text), 0, false)
	return s.getDocument(uri)
}

func (s *Server) allDocuments() []*sourceDocument {
	s.mu.RLock()
	if s.allDocsCache != nil {
		docs := s.allDocsCache
		s.mu.RUnlock()
		return docs
	}
	s.mu.RUnlock()

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.allDocsCache != nil {
		return s.allDocsCache
	}
	documents := make([]*sourceDocument, 0, len(s.documents))
	for _, document := range s.documents {
		documents = append(documents, document)
	}
	sort.Slice(documents, func(i, j int) bool { return documents[i].uri < documents[j].uri })
	s.allDocsCache = documents
	return documents
}

func (s *Server) indexWorkspace(root string) error {
	var failureCount int
	var firstErr error
	recordError := func(err error) {
		failureCount++
		if firstErr == nil {
			firstErr = err
		}
	}
	walkErr := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			recordError(fmt.Errorf("%s: %w", path, err))
			return nil
		}
		if entry.IsDir() {
			name := entry.Name()
			if path != root && (strings.HasPrefix(name, ".") || strings.EqualFold(name, "bin") || strings.EqualFold(name, "obj")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !isCicodeFile(path) {
			return nil
		}
		uri := pathToURI(path)
		if s.getDocument(uri) != nil {
			return nil
		}
		text, err := os.ReadFile(path)
		if err != nil {
			recordError(fmt.Errorf("%s: %w", path, err))
			return nil
		}
		s.setDiskDocumentIfClosed(uri, string(text))
		return nil
	})
	if walkErr != nil {
		recordError(walkErr)
	}
	if failureCount > 0 {
		return fmt.Errorf("%d filesystem error(s), first: %w", failureCount, firstErr)
	}
	return nil
}

func (s *Server) refreshDiskDocument(uri, path string) error {
	if document := s.getDocument(uri); document != nil && document.open {
		return nil
	}
	text, err := os.ReadFile(path)
	if err != nil {
		s.mu.Lock()
		if document := s.documents[uri]; document == nil || !document.open {
			delete(s.documents, uri)
			s.allDocsCache = nil
		}
		s.mu.Unlock()
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("%s: %w", path, err)
	}
	s.setDiskDocumentIfClosed(uri, string(text))
	return nil
}

func workspacePathKey(path string) string {
	path = filepath.Clean(path)
	if runtime.GOOS == "windows" {
		return strings.ToLower(path)
	}
	return path
}

func pathWithinRoot(root, path string) bool {
	root = filepath.Clean(root)
	path = filepath.Clean(path)
	relative, err := filepath.Rel(root, path)
	if err != nil || filepath.IsAbs(relative) {
		return false
	}
	return relative == "." || relative != ".." && !strings.HasPrefix(relative, ".."+string(os.PathSeparator))
}

func uriToPath(uri string) (string, bool) {
	parsed, err := url.Parse(uri)
	if err != nil || parsed.Scheme != "file" {
		return "", false
	}
	path := parsed.Path
	if parsed.Host != "" {
		path = "//" + parsed.Host + path
	}
	if len(path) >= 3 && path[0] == '/' && path[2] == ':' {
		path = path[1:]
	}
	return filepath.FromSlash(path), true
}

func pathToURI(path string) string {
	absolute, err := filepath.Abs(path)
	if err == nil {
		path = absolute
	}
	path = filepath.ToSlash(path)
	if len(path) >= 2 && path[1] == ':' {
		path = "/" + path
	}
	return (&url.URL{Scheme: "file", Path: path}).String()
}

func isCicodeFile(path string) bool {
	return strings.EqualFold(filepath.Ext(path), ".ci")
}

func contains(span cicode.Span, offset int) bool {
	return span.Start <= offset && offset <= span.End
}

func hasLocal(document *sourceDocument, name, scope string) bool {
	for _, symbol := range document.parsed.Symbols {
		if strings.EqualFold(symbol.Scope, scope) && strings.EqualFold(symbol.Name, name) {
			return true
		}
	}
	return false
}

func spanRange(source string, span cicode.Span) protocol.Range {
	startLine, startCharacter := cicode.PositionAt(source, span.Start)
	endLine, endCharacter := cicode.PositionAt(source, span.End)
	return protocol.Range{
		Start: protocol.Position{Line: protocol.UInteger(startLine), Character: protocol.UInteger(startCharacter)},
		End:   protocol.Position{Line: protocol.UInteger(endLine), Character: protocol.UInteger(endCharacter)},
	}
}

func location(uri string, span cicode.Span, source string) protocol.Location {
	return protocol.Location{URI: uri, Range: spanRange(source, span)}
}
