# CicodeTools

CicodeTools provides Cicode language support and command-line tooling for Plant SCADA and legacy CitectSCADA projects.

It includes:

**cicode-lsp** is a Go-based language server that uses the Language Server Protocol over standard input/output and currently provides document and workspace symbols, document highlights, go-to-definition, find-references, call hierarchy, safe rename, workspace-wide diagnostics, validated delimiter quick fixes, LSP document formatting, context-ranked completion with verified function-call snippets, hover and signature help for project-defined and documented standard functions, function-reference CodeLens, and folding ranges. The VS Code extension adds parameter-name inlay hints and commands for function documentation skeletons and standard-function help. Workspace symbol search lets VS Code find project-level Cicode functions, variables, and labels with **Go to Symbol in Workspace** (`Ctrl+T`).

## Quick start

### Use with VS Code

1. Install Go 1.27 or later and Node.js/npm if you will build from source.
2. Build the Go tools:

   ```powershell
   go build -o cicode-lsp.exe ./cmd/cicode-lsp
   go build -o cicode-mcp.exe ./cmd/cicode-mcp
   go build -o cicode-fmt.exe ./cmd/cicode-fmt
   ```

3. Open the repository or an individual Cicode project in VS Code.
4. Open `editors/vscode`, run `npm ci`, then press **F5** to launch the Extension Development Host.
5. Open a `.ci` file. The extension uses `cicode-lsp` from `PATH` by default, and looks for the executable in the repository root automatically.

See the [VS Code guide](editors/vscode/README.md) for settings, packaging, and troubleshooting.

### Format a file

Preview formatting:

```powershell
go run ./cmd/cicode-fmt file.ci
```

Write the result back to the file:

```powershell
go run ./cmd/cicode-fmt -w file.ci
```

Format multiple files in place:

```powershell
go run ./cmd/cicode-fmt -w Main.ci Library.ci
```

The executable can also be built once and reused:

```powershell
go build -o cicode-fmt.exe ./cmd/cicode-fmt
.\cicode-fmt.exe -w file.ci
```

### Check Cicode source

Check the current directory:

```powershell
go run ./cmd/cicode-vet
```

Check a project or selected files:

```powershell
go run ./cmd/cicode-vet path\to\project
go run ./cmd/cicode-vet Main.ci Library.ci
```

Directory scans find `.ci` files recursively while skipping hidden directories, `bin`, and `obj`.

The vet tool exits with a nonzero status when it finds diagnostics or cannot read an input.

### Apply safe fixes

Preview supported automatic fixes without changing files:

```powershell
go run ./cmd/cicode-fix path\to\project
```

Apply the fixes:

```powershell
go run ./cmd/cicode-fix -w path\to\project
```

The fixer currently replaces obsolete built-in calls when a replacement is known and the call is not shadowed by a project function or variable. It skips other diagnostics and does not replace occurrences in comments or strings.

## VS Code features

With Cicode Tools installed and `cicode-lsp` available, `.ci` files gain:

- Context-aware completion for project symbols, Cicode keywords/types, and documented standard functions
- Hover and signature help for project functions and standard functions
- Go to definition, find references, workspace symbols, and scoped rename
- Document and workspace diagnostics
- Quick fixes for supported unmatched delimiters
- Document formatting
- Semantic highlighting, folding, parameter-name inlay hints, and function reference CodeLens
- Commands for inserting function documentation comments and opening standard-function help

Open **Go to Symbol in Workspace** (`Ctrl+T`) to find project functions, variables, and labels across the indexed workspace.

## Project metadata

Open the project folder or the collection folder containing `MASTER.DBF` to get project-aware completion and navigation. CicodeTools recognizes:

- `MASTER.DBF` and nested `include.DBF` relationships
- Project variables in `variable.DBF` and `locvar.DBF`
- Labels in `labels.DBF`
- Alarm tags and supported alarm properties
- Equipment paths and equipment/item fields
- Project functions across the current project and its included projects

The project named `Include` is also considered when it is present in the same `MASTER.DBF` collection.

Project metadata applies only to the current project and its visible include closure. Workspace-symbol search remains workspace-wide. Without usable project metadata, symbol resolution falls back to indexed `.ci` files.

If project symbols are missing:

1. Open the project folder or collection root rather than only an individual file.
2. Confirm the collection contains `MASTER.DBF`.
3. Confirm project paths in `MASTER.DBF` and project names in `include.DBF` are correct.
4. Inspect **View → Output → Cicode Language Server** for malformed, unresolved, or cyclic metadata.

## Command-line tools

### cicode-fmt

```text
Usage: cicodefmt [-w] files...
```

`-w` writes formatted text in place. Without `-w`, formatted text is written to standard output.

### cicode-vet

```text
Usage: cicode-vet [-unmatched] [-style] [-strict-types] [files or directories...]
```

Default checks include selected syntax structure, expressions, declarations, duplicate functions, unused local variables, inaccessible `PRIVATE` project calls, obsolete built-ins, and supported cross-file call checks.

Optional checks:

| Option | Purpose |
| --- | --- |
| `-unmatched` | List references that do not match a parsed declaration, standard function, or visible project metadata |
| `-style` | Enable mixed-indentation, line-length, keyword-case, and nesting-depth warnings |
| `-strict-types` | Enable warnings for unrecognized declaration types |
| `-max-line-length` | Set the line-length limit used by `-style` (default: `120`) |
| `-max-nesting-depth` | Set the nesting-depth limit used by `-style` (default: `6`) |

Examples:

```powershell
go run ./cmd/cicode-vet -unmatched samples
go run ./cmd/cicode-vet -style -strict-types path\to\project
go run ./cmd/cicode-vet -undeclared path\to\project
go run ./cmd/cicode-vet -types path\to\project
```

Directory scans skip hidden directories, `bin`, and `obj`, matching workspace
indexing behavior. The optional `-unmatched` mode lists references without a
matching parsed declaration, grouped by name with occurrence counts and the
first location. It excludes documented standard functions and symbols found
in the current project's visible DBF metadata, including variables, labels,
equipment names, and equipment items. It remains an exploratory diagnostic,
not a validation failure; unmatched names may still be supplied by libraries
or runtime systems outside the indexed source and project metadata.
Unused local-variable warnings are enabled by default. `-undeclared` enables
conservative identifier diagnostics for names not resolved to source declarations,
standard functions, or visible project DBF metadata. Dotted chains are treated as
metadata/property paths and are not split into independent undeclared names.
`-types` enables conservative assignment-type warnings for clear mismatches such as
string literals assigned to numeric variables, plus typed project/standard call arguments.
`-style` enables optional
warnings for mixed indentation, overlong lines, keyword case, and nesting
depth; use `-max-line-length` and `-max-nesting-depth` to adjust their limits.
`-strict-types` opts into heuristic warnings for unrecognized declaration
types, which may include project-specific types. The LSP does not enable these
heuristic/style checks or undeclared-name analysis by default.

### cicode-mcp

`cicode-mcp` serves MCP over standard input/output. It indexes the configured
workspace at startup (the current directory by default) and provides tools to
parse and validate source text, format source text, and list project metadata
symbols visible from a `.ci` file:

```text
Usage: cicode-mcp [-workspace directory] [-instructions]
```

For example, configure an MCP client to launch `cicode-mcp` with
`-workspace path\to\project`. Its tools are `cicode_analyze_source`,
`cicode_format_source`, and `cicode_project_symbols`. The project-symbol tool
only accepts `.ci` files within the configured workspace. Source validation
reports the supported Cicode subset and is not a replacement for the vendor
compiler. Run `cicode-mcp -instructions` to print model-facing guidance and
exit without starting the MCP stdio server.

## Build and test

Build all executables:

```powershell
go build -o cicode-lsp.exe ./cmd/cicode-lsp
go build -o cicode-mcp.exe ./cmd/cicode-mcp
go build -o cicode-fmt.exe ./cmd/cicode-fmt
go build -o cicode-vet.exe ./cmd/cicode-vet
go build -o cicode-fix.exe ./cmd/cicode-fix
```

Run the Go test suite:

```powershell
go test ./...
```

Compile the VS Code extension:

```powershell
Push-Location editors/vscode
npm ci
npm run compile
Pop-Location
```

Package a VSIX:

```powershell
Push-Location editors/vscode
npm ci
npm run compile
npx --yes @vscode/vsce package --allow-missing-repository
Pop-Location
```

The VSIX contains the extension client but not the Go executables. Build and distribute `cicode-lsp` and `cicode-fmt` for the target platform, put them on `PATH`, or configure the executable path in VS Code.

## Support boundaries

CicodeTools uses an intentionally tolerant, navigation-focused parser rather than a complete Cicode grammar or compiler.

This is not a complete Cicode parser or compiler. Syntax diagnostics check unterminated strings/comments, delimiter matching, control-block structure and required headers, plus supported expressions in `IF`/`WHILE`, `ELSIF`, assignment, and `RETURN` statements. The LSP additionally warns about unused local variables, duplicate functions, calls to inaccessible project `PRIVATE` functions, obsolete built-ins, and argument-count mismatches for unambiguous complete signatures. Call hierarchy prepare, incoming, and outgoing results are limited to the current project's visible include closure and do not expose file-local `PRIVATE` functions across source files. Obsolete built-in data comes from embedded Plant SCADA metadata, and a replacement quick fix is offered only when that metadata names one explicitly. Incomplete and ambiguous declarations are not guessed. The command-line vet tool also offers opt-in style and strict-type heuristics; undeclared-name analysis remains opt-in via `-unmatched` because project tags, external libraries, and runtime symbols may not be indexed. When project metadata is available, project features resolve declarations only in the current project and its transitively included projects, plus the system `Include` project when present in the same `MASTER.DBF` collection. `MASTER.DBF` supplies project names and paths; each project's `include.DBF` supplies included project names. Deleted DBF records are ignored, project names are matched case-insensitively, and unresolved or cyclic includes are reported in the language-server log. Project variables are loaded from `variable.DBF` and `locvar.DBF` records with valid Cicode identifiers; their type, address, unit, format, and comment are shown when available. Project alarm tags are loaded from the `TAG` fields of `advalm.DBF`, `anaalm.DBF`, `digalm.DBF`, `hresalm.DBF`, `dbptalm.DBF`, and `hardalm.DBF`; supported alarm-property suffixes such as `.High`, `.L`, and `.LL` resolve to their base alarm tag for hover, references, and DBF navigation. Project labels are loaded from `labels.DBF` records with valid Cicode identifiers; their compile-time expression and comment are shown when available. Equipment paths and `EQUIP`/`ITEM` variable metadata from `equip.DBF` and `variable.DBF` support dotted equipment completion, hover, references, and DBF navigation; tag element suffixes such as `.v`, `.vt`, `.q`, `.raw`, and `.status` resolve to their base tag and are identified in hover. Variables and labels participate in completion, hover, references, and workspace-symbol search, but do not support go-to-definition or rename because the DBF row is not a Cicode source declaration. Ambiguous same-name project metadata symbols are not assigned arbitrary hover or reference results. Without usable project metadata, symbol resolution retains workspace-wide behavior. Workspace-symbol search always remains workspace-wide. Semantic highlighting classifies supported lexical and parsed symbol categories; unresolved identifiers and unsupported syntax are left unclassified. Project-function signatures and call snippets are provided only when the complete parameter list has reliably parsed typed parameter names. Standard-function snippets use the embedded documented signatures. Quick fixes remove a uniquely diagnosed unmatched closing delimiter or insert a matching closer for a sole trailing opening delimiter; mismatched, nested, and ambiguous delimiters are not auto-fixed. Rename is limited to uniquely resolved source project symbols, respects function-local scope and case-insensitive names, and rejects invalid, reserved, ambiguous, or colliding targets. The formatter uppercases recognized Cicode keywords and built-in types, separates top-level functions with one blank line, normalizes line endings and spacing, and preserves identifier spelling and string/comment contents. These checks are regression-tested against the included `.ci` samples, but statement and expression grammar is not fully validated, so this is not a replacement for the Plant SCADA/Citect compiler. Standard-function metadata follows Plant SCADA 2023 R2; legacy-specific signatures are not included. The VS Code extension is in `editors/vscode`. Navigation and project-symbol completion use declarations found in open documents and indexed `.ci` workspace files.
