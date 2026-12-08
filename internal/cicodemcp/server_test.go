package cicodemcp

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestAnalyzeSourceReturnsParsedFunctions(t *testing.T) {
	server := &Server{}
	_, result, err := server.analyzeSource(context.Background(), nil, analyzeSourceInput{
		Source: "FUNCTION Main()\nEND",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Functions) != 1 || result.Functions[0].Name != "Main" {
		t.Fatalf("functions = %#v, want Main", result.Functions)
	}
}

func TestProjectSymbolsRequiresFileInsideWorkspace(t *testing.T) {
	root := t.TempDir()
	sourcePath := filepath.Join(root, "Main.ci")
	if err := os.WriteFile(sourcePath, []byte("FUNCTION Main()\nEND"), 0o600); err != nil {
		t.Fatal(err)
	}
	server, err := NewServer(root)
	if err != nil {
		t.Fatal(err)
	}
	_, result, err := server.projectSymbols(context.Background(), nil, projectSymbolsInput{FilePath: "Main.ci"})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Symbols) != 0 {
		t.Fatalf("symbols = %#v, want none in an empty project", result.Symbols)
	}

	outsidePath := filepath.Join(t.TempDir(), "Outside.ci")
	if err := os.WriteFile(outsidePath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := server.projectSymbols(context.Background(), nil, projectSymbolsInput{FilePath: outsidePath}); err == nil {
		t.Fatal("project symbols accepted a file outside the workspace")
	}
}

func TestServerRegistersAndServesMCPTools(t *testing.T) {
	ctx := context.Background()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := (&Server{}).mcpServer().Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer serverSession.Close()

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.1.0"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	list, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(list.Tools))
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
	}
	for _, expected := range []string{"cicode_analyze_source", "cicode_format_source", "cicode_project_symbols"} {
		if !slices.Contains(names, expected) {
			t.Errorf("tools = %v, missing %q", names, expected)
		}
	}

	result, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "cicode_analyze_source",
		Arguments: map[string]any{"source": "FUNCTION Main()\nEND"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.IsError || len(result.Content) == 0 {
		t.Fatalf("analysis result = %#v, want successful tool content", result)
	}
}
