package cicodemcp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/davidjohnmiller/CicodeTools/internal/cicode"
	"github.com/davidjohnmiller/CicodeTools/internal/lsp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const serverVersion = "0.4.0"

const instructions = `# Cicode MCP guidance

Use the tools for Cicode source assistance:

- cicode_analyze_source accepts Cicode source text and returns recognized functions, symbols, references, and supported diagnostics.
- cicode_format_source accepts source text and returns canonical formatted text; it does not modify files.
- cicode_project_symbols lists project metadata symbols visible from a Cicode file in the indexed workspace. Pass file_path relative to the workspace root or an absolute path within it.

The parser is intentionally tolerant and supports only an initial Cicode subset. Diagnostics are structural checks, not a replacement for the AVEVA compiler. Treat unresolved names as a triage signal: they may come from Cicode built-ins, project includes, DBF metadata, external libraries, or runtime symbols. Project metadata is scoped to the current project's visible include closure; do not assume a symbol is workspace-global.

Cicode names are case-insensitive, but preserve their original spelling. Treat dotted references as complete chains because their segments may represent equipment paths, items, or tag properties rather than independent symbols.
`

type Server struct {
	workspaceRoot string
	lspServer     *lsp.Server
}

type analyzeSourceInput struct {
	Source string `json:"source" jsonschema:"Cicode source text to parse and validate"`
}

type analyzeSourceOutput struct {
	Functions   []cicode.FunctionDeclaration `json:"functions"`
	Symbols     []cicode.Symbol              `json:"symbols"`
	References  []cicode.Reference           `json:"references"`
	Diagnostics []cicode.Diagnostic          `json:"diagnostics"`
}

type formatSourceInput struct {
	Source string `json:"source" jsonschema:"Cicode source text to format"`
}

type formatSourceOutput struct {
	Formatted string `json:"formatted"`
}

type projectSymbolsInput struct {
	FilePath string `json:"file_path" jsonschema:"Cicode file path, relative to the configured workspace or absolute within it"`
}

type projectSymbolsOutput struct {
	Symbols []string `json:"symbols"`
}

func Instructions() string {
	return instructions
}

func NewServer(workspaceRoot string) (*Server, error) {
	if workspaceRoot == "" {
		workspaceRoot = "."
	}
	absoluteRoot, err := filepath.Abs(workspaceRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve workspace root: %w", err)
	}
	absoluteRoot, err = filepath.EvalSymlinks(absoluteRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve workspace root: %w", err)
	}
	info, err := os.Stat(absoluteRoot)
	if err != nil {
		return nil, fmt.Errorf("inspect workspace root: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("workspace root is not a directory: %s", absoluteRoot)
	}

	lspServer := lsp.NewServer()
	if err := lspServer.IndexWorkspace(absoluteRoot); err != nil {
		return nil, fmt.Errorf("index workspace: %w", err)
	}
	return &Server{workspaceRoot: absoluteRoot, lspServer: lspServer}, nil
}

func (s *Server) Run(ctx context.Context) error {
	return s.mcpServer().Run(ctx, &mcp.StdioTransport{})
}

func (s *Server) mcpServer() *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "cicode-mcp", Version: serverVersion}, nil)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "cicode_analyze_source",
		Description: "Parse Cicode source and report recognized functions, symbols, references, and supported diagnostics.",
	}, s.analyzeSource)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "cicode_format_source",
		Description: "Format Cicode source using the canonical CicodeTools formatter.",
	}, s.formatSource)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "cicode_project_symbols",
		Description: "List project metadata symbols visible from a Cicode file in the indexed workspace.",
	}, s.projectSymbols)
	return server
}

func (s *Server) analyzeSource(_ context.Context, _ *mcp.CallToolRequest, input analyzeSourceInput) (*mcp.CallToolResult, analyzeSourceOutput, error) {
	document := cicode.Parse(input.Source)
	return nil, analyzeSourceOutput{
		Functions:   document.Functions,
		Symbols:     document.Symbols,
		References:  document.References,
		Diagnostics: cicode.Validate(input.Source),
	}, nil
}

func (s *Server) formatSource(_ context.Context, _ *mcp.CallToolRequest, input formatSourceInput) (*mcp.CallToolResult, formatSourceOutput, error) {
	return nil, formatSourceOutput{Formatted: cicode.Format(input.Source)}, nil
}

func (s *Server) projectSymbols(_ context.Context, _ *mcp.CallToolRequest, input projectSymbolsInput) (*mcp.CallToolResult, projectSymbolsOutput, error) {
	path, err := s.workspaceFile(input.FilePath)
	if err != nil {
		return nil, projectSymbolsOutput{}, err
	}
	symbols := s.lspServer.ProjectSymbols(path)
	names := make([]string, 0, len(symbols))
	for name := range symbols {
		names = append(names, name)
	}
	sort.Strings(names)
	return nil, projectSymbolsOutput{Symbols: names}, nil
}

func (s *Server) workspaceFile(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", fmt.Errorf("file_path is required")
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(s.workspaceRoot, path)
	}
	absolutePath, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolve Cicode file path: %w", err)
	}
	absolutePath, err = filepath.EvalSymlinks(absolutePath)
	if err != nil {
		return "", fmt.Errorf("resolve Cicode file path: %w", err)
	}
	if !isWithinWorkspace(s.workspaceRoot, absolutePath) {
		return "", fmt.Errorf("Cicode file is outside the configured workspace")
	}
	info, err := os.Stat(absolutePath)
	if err != nil {
		return "", fmt.Errorf("inspect Cicode file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("Cicode file path is not a regular file")
	}
	if !strings.EqualFold(filepath.Ext(absolutePath), ".ci") {
		return "", fmt.Errorf("file_path must refer to a .ci file")
	}
	return absolutePath, nil
}

func isWithinWorkspace(root, path string) bool {
	relative, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return relative != ".." &&
		!filepath.IsAbs(relative) &&
		!strings.HasPrefix(relative, ".."+string(filepath.Separator))
}
