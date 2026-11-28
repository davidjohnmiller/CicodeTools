package lsp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"testing"

	protocol "github.com/tliron/glsp/protocol_3_16"
)

func TestServeLSPInitializationNavigationAndExit(t *testing.T) {
	var input bytes.Buffer
	writeTestMessage(t, &input, map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": protocol.MethodInitialize,
		"params": map[string]any{"capabilities": map[string]any{}, "rootUri": nil},
	})
	writeTestMessage(t, &input, map[string]any{
		"jsonrpc": "2.0", "method": protocol.MethodInitialized, "params": map[string]any{},
	})
	writeTestMessage(t, &input, map[string]any{
		"jsonrpc": "2.0", "method": protocol.MethodTextDocumentDidOpen,
		"params": map[string]any{"textDocument": map[string]any{
			"uri": "file:///workspace/Main.ci", "languageId": "cicode", "version": 1,
			"text": "FUNCTION Main()\nEND",
		}},
	})
	writeTestMessage(t, &input, map[string]any{
		"jsonrpc": "2.0", "method": protocol.MethodTextDocumentDidChange,
		"params": map[string]any{
			"textDocument":   map[string]any{"uri": "file:///workspace/Main.ci", "version": 2},
			"contentChanges": []any{map[string]any{"text": "FUNCTION Main()\nOldName(1); )\nEND\nFUNCTION OldName(INT value)\nEND"}},
		},
	})
	writeTestMessage(t, &input, map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": protocol.MethodTextDocumentCompletion,
		"params": map[string]any{
			"textDocument": map[string]any{"uri": "file:///workspace/Main.ci"},
			"position":     map[string]any{"line": 0, "character": 0},
		},
	})
	writeTestMessage(t, &input, map[string]any{
		"jsonrpc": "2.0", "id": 5, "method": protocol.MethodTextDocumentHover,
		"params": map[string]any{
			"textDocument": map[string]any{"uri": "file:///workspace/Main.ci"},
			"position":     map[string]any{"line": 1, "character": 3},
		},
	})
	writeTestMessage(t, &input, map[string]any{
		"jsonrpc": "2.0", "id": 6, "method": protocol.MethodTextDocumentSignatureHelp,
		"params": map[string]any{
			"textDocument": map[string]any{"uri": "file:///workspace/Main.ci"},
			"position":     map[string]any{"line": 1, "character": 9},
		},
	})
	writeTestMessage(t, &input, map[string]any{
		"jsonrpc": "2.0", "id": 3, "method": protocol.MethodTextDocumentDocumentSymbol,
		"params": map[string]any{"textDocument": map[string]any{"uri": "file:///workspace/Main.ci"}},
	})
	writeTestMessage(t, &input, map[string]any{
		"jsonrpc": "2.0", "id": 7, "method": protocol.MethodWorkspaceSymbol,
		"params": map[string]any{"query": "OldName"},
	})
	writeTestMessage(t, &input, map[string]any{
		"jsonrpc": "2.0", "id": 8, "method": protocol.MethodTextDocumentSemanticTokensFull,
		"params": map[string]any{"textDocument": map[string]any{"uri": "file:///workspace/Main.ci"}},
	})
	writeTestMessage(t, &input, map[string]any{
		"jsonrpc": "2.0", "id": 9, "method": protocol.MethodTextDocumentCodeAction,
		"params": map[string]any{
			"textDocument": map[string]any{"uri": "file:///workspace/Main.ci"},
			"range": map[string]any{
				"start": map[string]any{"line": 1, "character": 12},
				"end":   map[string]any{"line": 1, "character": 13},
			},
			"context": map[string]any{"diagnostics": []any{map[string]any{
				"range": map[string]any{
					"start": map[string]any{"line": 1, "character": 12},
					"end":   map[string]any{"line": 1, "character": 13},
				},
				"severity": 1,
				"code":     "cicode.syntax.unmatched-closing-delimiter",
				"source":   "cicode-lsp",
				"message":  "unmatched closing delimiter )",
			}}},
		},
	})
	writeTestMessage(t, &input, map[string]any{
		"jsonrpc": "2.0", "id": 10, "method": protocol.MethodTextDocumentRename,
		"params": map[string]any{
			"textDocument": map[string]any{"uri": "file:///workspace/Main.ci"},
			"position":     map[string]any{"line": 3, "character": 9},
			"newName":      "NewName",
		},
	})
	writeTestMessage(t, &input, map[string]any{
		"jsonrpc": "2.0", "method": protocol.MethodTextDocumentDidClose,
		"params": map[string]any{"textDocument": map[string]any{"uri": "file:///workspace/Main.ci"}},
	})
	writeTestMessage(t, &input, map[string]any{"jsonrpc": "2.0", "id": 4, "method": protocol.MethodShutdown})
	writeTestMessage(t, &input, map[string]any{"jsonrpc": "2.0", "method": protocol.MethodExit})

	var output bytes.Buffer
	exitCode, err := Serve(&input, &output, NewServer().Handler())
	if err != nil {
		t.Fatal(err)
	}
	if exitCode != 0 {
		t.Fatalf("got exit code %d after shutdown, want 0", exitCode)
	}

	reader := bufio.NewReader(&output)
	responses := make([]map[string]json.RawMessage, 0, 10)
	diagnosticNotifications := make([]protocol.PublishDiagnosticsParams, 0, 3)
	for {
		payload, err := readFrame(reader)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		var response map[string]json.RawMessage
		if err := json.Unmarshal(payload, &response); err != nil {
			t.Fatal(err)
		}
		if _, hasID := response["id"]; hasID {
			responses = append(responses, response)
		} else {
			var method string
			if err := json.Unmarshal(response["method"], &method); err != nil {
				t.Fatal(err)
			}
			if method != string(protocol.ServerTextDocumentPublishDiagnostics) {
				continue
			}
			var notification protocol.PublishDiagnosticsParams
			if err := json.Unmarshal(response["params"], &notification); err != nil {
				t.Fatal(err)
			}
			diagnosticNotifications = append(diagnosticNotifications, notification)
		}
	}
	if len(responses) != 10 {
		t.Fatalf("got %d responses, want initialize, completion, hover, signature, symbols, workspace symbols, semantic tokens, code action, rename, and shutdown", len(responses))
	}
	if len(diagnosticNotifications) < 3 {
		t.Fatalf("got %d diagnostics notifications, want open/change/close lifecycle updates", len(diagnosticNotifications))
	}
	publishedUnmatchedDelimiter := false
	for _, notification := range diagnosticNotifications {
		for _, diagnostic := range notification.Diagnostics {
			if diagnostic.Message == "unmatched closing delimiter )" {
				publishedUnmatchedDelimiter = true
			}
		}
	}
	if !publishedUnmatchedDelimiter {
		t.Fatalf("document change did not publish the unmatched delimiter diagnostic: %#v", diagnosticNotifications)
	}
	if len(diagnosticNotifications[len(diagnosticNotifications)-1].Diagnostics) != 0 {
		t.Fatalf("document close did not clear diagnostics: %#v", diagnosticNotifications[len(diagnosticNotifications)-1])
	}
	var initialized protocol.InitializeResult
	if err := json.Unmarshal(responses[0]["result"], &initialized); err != nil {
		t.Fatal(err)
	}
	if initialized.ServerInfo == nil || initialized.ServerInfo.Name != "cicode-lsp" ||
		initialized.ServerInfo.Version == nil || *initialized.ServerInfo.Version != "0.3.0" {
		t.Fatalf("unexpected server version metadata: %#v", initialized.ServerInfo)
	}
	if initialized.Capabilities.DocumentSymbolProvider != true || initialized.Capabilities.DocumentHighlightProvider != true || initialized.Capabilities.DefinitionProvider != true || initialized.Capabilities.ReferencesProvider != true || initialized.Capabilities.WorkspaceSymbolProvider != true {
		t.Fatalf("navigation capabilities missing: %#v", initialized.Capabilities)
	}
	if initialized.Capabilities.CompletionProvider == nil {
		t.Fatal("completion capability was not advertised")
	}
	if initialized.Capabilities.HoverProvider != true || initialized.Capabilities.SignatureHelpProvider == nil {
		t.Fatal("hover or signature-help capability was not advertised")
	}
	if initialized.Capabilities.RenameProvider == nil || initialized.Capabilities.CodeActionProvider == nil {
		t.Fatal("rename or code-action capability was not advertised")
	}
	if len(initialized.Capabilities.SignatureHelpProvider.TriggerCharacters) != 2 ||
		initialized.Capabilities.SignatureHelpProvider.TriggerCharacters[0] != "(" ||
		initialized.Capabilities.SignatureHelpProvider.TriggerCharacters[1] != "," {
		t.Fatalf("unexpected signature-help triggers: %#v", initialized.Capabilities.SignatureHelpProvider.TriggerCharacters)
	}
	var semanticOptions protocol.SemanticTokensOptions
	switch options := initialized.Capabilities.SemanticTokensProvider.(type) {
	case protocol.SemanticTokensOptions:
		semanticOptions = options
	case *protocol.SemanticTokensOptions:
		if options != nil {
			semanticOptions = *options
		}
	default:
		t.Fatalf("semantic-token capability was not advertised: %#v", initialized.Capabilities.SemanticTokensProvider)
	}
	if semanticOptions.Full != true || len(semanticOptions.Legend.TokenTypes) == 0 {
		t.Fatalf("semantic-token capability was not advertised: %#v", initialized.Capabilities.SemanticTokensProvider)
	}
	var completions protocol.CompletionList
	if err := json.Unmarshal(responses[1]["result"], &completions); err != nil {
		t.Fatal(err)
	}
	if len(completions.Items) == 0 {
		t.Fatal("completion request returned no keyword suggestions")
	}
	var hover protocol.Hover
	if err := json.Unmarshal(responses[2]["result"], &hover); err != nil {
		t.Fatal(err)
	}
	if hover.Contents == nil {
		t.Fatal("hover request returned no contents")
	}
	var signatureHelp protocol.SignatureHelp
	if err := json.Unmarshal(responses[3]["result"], &signatureHelp); err != nil {
		t.Fatal(err)
	}
	if len(signatureHelp.Signatures) != 1 || signatureHelp.ActiveParameter == nil || *signatureHelp.ActiveParameter != 0 ||
		signatureHelp.Signatures[0].Label != "FUNCTION OldName(INT value)" {
		t.Fatalf("unexpected signature help: %#v", signatureHelp)
	}
	var symbols []protocol.DocumentSymbol
	if err := json.Unmarshal(responses[4]["result"], &symbols); err != nil {
		t.Fatal(err)
	}
	if len(symbols) != 3 || symbols[0].Name != "Main" || symbols[1].Name != "OldName" || symbols[2].Name != "value" {
		t.Fatalf("unexpected document symbols: %#v", symbols)
	}
	var workspaceSymbols []protocol.SymbolInformation
	if err := json.Unmarshal(responses[5]["result"], &workspaceSymbols); err != nil {
		t.Fatal(err)
	}
	if len(workspaceSymbols) != 1 || workspaceSymbols[0].Name != "OldName" {
		t.Fatalf("unexpected workspace symbols: %#v", workspaceSymbols)
	}
	var semanticTokens protocol.SemanticTokens
	if err := json.Unmarshal(responses[6]["result"], &semanticTokens); err != nil {
		t.Fatal(err)
	}
	if len(semanticTokens.Data) == 0 {
		t.Fatal("semantic-token request returned no tokens")
	}
	var actions []protocol.CodeAction
	if err := json.Unmarshal(responses[7]["result"], &actions); err != nil {
		t.Fatal(err)
	}
	if len(actions) != 1 || actions[0].Edit == nil ||
		actions[0].Title != "Remove unmatched closing delimiter `)`" {
		t.Fatalf("unexpected code-action response: %#v", actions)
	}
	var renameEdit protocol.WorkspaceEdit
	if err := json.Unmarshal(responses[8]["result"], &renameEdit); err != nil {
		t.Fatal(err)
	}
	edits := renameEdit.Changes["file:///workspace/Main.ci"]
	if len(edits) != 2 || edits[0].NewText != "NewName" || edits[1].NewText != "NewName" {
		t.Fatalf("unexpected rename response: %#v", renameEdit)
	}
	if string(responses[9]["result"]) != "null" {
		t.Fatalf("shutdown result is %s, want null", responses[9]["result"])
	}
}

func TestServeExitBeforeShutdownReturnsFailure(t *testing.T) {
	var input bytes.Buffer
	writeTestMessage(t, &input, map[string]any{"jsonrpc": "2.0", "method": protocol.MethodExit})
	var output bytes.Buffer
	exitCode, err := Serve(&input, &output, NewServer().Handler())
	if err != nil {
		t.Fatal(err)
	}
	if exitCode != 1 {
		t.Fatalf("got exit code %d, want 1", exitCode)
	}
}

func TestWriteNotificationReportsOutputFailure(t *testing.T) {
	err := writeNotification(failingWriter{}, "test/notification", map[string]string{"value": "test"})
	if err == nil {
		t.Fatal("notification write failure was not returned")
	}
}

func TestServeRegistersDynamicWorkspaceWatchers(t *testing.T) {
	var input bytes.Buffer
	writeTestMessage(t, &input, map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": protocol.MethodInitialize,
		"params": map[string]any{
			"rootUri": nil,
			"capabilities": map[string]any{"workspace": map[string]any{
				"didChangeWatchedFiles": map[string]any{"dynamicRegistration": true},
			}},
		},
	})
	writeTestMessage(t, &input, map[string]any{
		"jsonrpc": "2.0", "method": protocol.MethodInitialized, "params": map[string]any{},
	})
	writeTestMessage(t, &input, map[string]any{
		"jsonrpc": "2.0", "id": "cicode-server-1", "result": nil,
	})
	writeTestMessage(t, &input, map[string]any{"jsonrpc": "2.0", "id": 2, "method": protocol.MethodShutdown})
	writeTestMessage(t, &input, map[string]any{"jsonrpc": "2.0", "method": protocol.MethodExit})

	var output bytes.Buffer
	if exitCode, err := Serve(&input, &output, NewServer().Handler()); err != nil || exitCode != 0 {
		t.Fatalf("Serve returned (%d, %v), want successful shutdown", exitCode, err)
	}
	reader := bufio.NewReader(&output)
	messages := make([]map[string]json.RawMessage, 0, 3)
	for {
		payload, err := readFrame(reader)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		var message map[string]json.RawMessage
		if err := json.Unmarshal(payload, &message); err != nil {
			t.Fatal(err)
		}
		messages = append(messages, message)
	}
	if len(messages) != 3 {
		t.Fatalf("got %d output messages, want initialize response, registration request, and shutdown response", len(messages))
	}
	var method string
	if err := json.Unmarshal(messages[1]["method"], &method); err != nil || method != string(protocol.ServerClientRegisterCapability) {
		t.Fatalf("unexpected watcher-registration request: %s (%v)", messages[1]["method"], err)
	}
	var params protocol.RegistrationParams
	if err := json.Unmarshal(messages[1]["params"], &params); err != nil {
		t.Fatal(err)
	}
	if len(params.Registrations) != 1 || params.Registrations[0].Method != string(protocol.MethodWorkspaceDidChangeWatchedFiles) {
		t.Fatalf("unexpected watcher registration: %#v", params)
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) {
	return 0, errors.New("closed output")
}

func writeTestMessage(t *testing.T, output io.Writer, message any) {
	t.Helper()
	payload, err := json.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintf(output, "Content-Length: %d\r\n\r\n", len(payload)); err != nil {
		t.Fatal(err)
	}
	if _, err := output.Write(payload); err != nil {
		t.Fatal(err)
	}
}
