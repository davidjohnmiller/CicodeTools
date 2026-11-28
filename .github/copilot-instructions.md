# CicodeTools

## Architecture
- This is a Go module (`cicodetools`) with two executables: `cmd/cicode-lsp` and `cmd/cicode-fmt`.
- `internal/cicode` is shared language infrastructure: `lexer.go` tokenizes source and tracks byte spans; `parser.go` extracts function/typed-variable symbols and references; `validate.go` reports structural diagnostics; `format.go` applies canonical formatting.
- `Parse` is deliberately tolerant and navigation-focused, not a complete Cicode grammar. Keep recognition changes consistent with the lexer and test them in `internal/cicode`; `Validate` likewise checks selected structure and expressions, not compiler correctness.
- `internal/lsp` adapts the shared Cicode code to LSP features. It indexes workspace `.ci` files on initialization (skipping hidden directories, `bin`, and `obj`), while open-document text takes precedence. Navigation and completion resolve project symbols from that in-memory document set.
- The LSP uses stdio through `internal/lsp/transport.go` and `github.com/tliron/glsp`. Standard-function completion and offline hover/signature help use embedded metadata in `internal/lsp/cicode_functions.json` and `cicode_function_details.json`.
- `editors/vscode` associates `.ci` with Cicode, starts `cicode-lsp`, and runs `cicode-fmt` separately for formatting. The extension formats document text via a temporary file; tool paths can be overridden with `cicode.languageServer.path` and `cicode.formatter.path`.

## Build, test, and run
- Run Go tests from the repository root: `go test ./...`.
- Build the tools from the root: `go build -o cicode-lsp.exe ./cmd/cicode-lsp` and `go build -o cicode-fmt.exe ./cmd/cicode-fmt` (omit `.exe` outside Windows).
- Format to stdout with `go run ./cmd/cicode-fmt file.ci`; use `go run ./cmd/cicode-fmt -w file.ci` to update a file in place.
- For the VS Code extension, from `editors/vscode` run `npm install`, then `npm run compile`. To launch the Extension Development Host, open that folder in VS Code and press F5; see [editors/vscode/README.md](../editors/vscode/README.md).
- The extension uses `cicode-lsp` and `cicode-fmt` from `PATH` by default. When the expected executable is built in the repository root it is picked up automatically; otherwise configure the tool paths in VS Code.

## Cicode-specific conventions and limits
- Cicode keywords and symbol resolution are case-insensitive; preserve original identifier spelling in parsed symbols. Function-local typed variables are scoped to their containing function.
- Keep byte-based source spans internally and use the position conversion helpers in `internal/cicode` when mapping to LSP positions.
- The formatter normalizes line endings, indentation, and spacing while preserving string/comment contents; formatter tests also check idempotence.
- `.ci` syntax support is an initial subset shared by current Plant SCADA and legacy CitectSCADA projects. Do not treat diagnostics as a replacement for the vendor compiler; see the support boundaries in [README.md](../README.md).
- For Cicode language semantics, consult AVEVA's version-specific documentation
  - Plant SCADA 2023 R2: [About Cicode](https://docs.aveva.com/bundle/plant-scada/page/1130115.html)
  - Plant SCADA 2026: [About Cicode](https://docs.aveva.com/bundle/plant-scada-2026/page/1130115.html)

## Symbol-resolution guidance
- Treat an unresolved-name report as a triage signal, not proof of an invalid Cicode symbol. Before changing parsing or resolution, check whether the name is a language operator/keyword, a standard function missing from the offline catalog, a project/include function, a typed source declaration, or project metadata.
- Project metadata can supply symbols through `variable.DBF`, `locvar.DBF`, `labels.DBF`, `equip.DBF`, alarm tables, and equipment/item fields on variables. Keep metadata resolution scoped to the current project and its transitive includes; do not make a project symbol workspace-global.
- Interpret dotted references as complete chains. Equipment paths/items and tag or alarm properties can produce identifier-looking segments that are not independent symbols; resolve properties only when the base tag/equipment is supported by project metadata.
- The project named `Include` may be implicitly visible to other projects, and nested `include.DBF` relationships affect symbol visibility. Reuse the existing project-closure logic rather than resolving every indexed function across unrelated projects.
- When auditing corpus unknowns, group occurrences by likely source and inspect their source context and project DBFs. Corpus totals and candidate lists in old analyses are snapshot-specific; re-run the audit before relying on counts or assuming a listed gap remains.
- Confirm language and metadata assumptions against version-specific AVEVA documentation and representative project files. Add focused positive, negative, ambiguous, and incomplete-source tests for new recognition or resolution behavior, and preserve conservative behavior when a name cannot be resolved uniquely.