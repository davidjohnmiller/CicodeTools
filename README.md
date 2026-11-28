# CicodeTools

CicodeTools is a collection of tools for Cicode source files.

## Language Server

**cicode-lsp** is a Go-based language server that uses the Language Server Protocol over standard input/output and currently provides document and workspace symbols, document highlights, go-to-definition, find-references, call hierarchy, safe rename, workspace-wide diagnostics, validated delimiter quick fixes, LSP document formatting, context-ranked completion with verified function-call snippets, hover and signature help for project-defined and documented standard functions, function-reference CodeLens, and folding ranges. The VS Code extension adds parameter-name inlay hints and commands for function documentation skeletons and standard-function help. Workspace symbol search lets VS Code find project-level Cicode functions, variables, and labels with **Go to Symbol in Workspace** (`Ctrl+T`).

```powershell
go build -o cicode-lsp.exe ./cmd/cicode-lsp
./cicode-lsp.exe
```

The executable is intended to be launched by an LSP-compatible editor, which communicates with it over stdio. The server indexes `.ci` files under workspace roots, refreshes the index from supported workspace file-change notifications, keeps open-document text authoritative over disk contents, and publishes diagnostics for indexed files including closed documents. When a project collection contains `MASTER.DBF` and project `include.DBF` files, project symbols and cross-file analysis are limited to the current project and its nested includes. Project variables from each included project's `variable.DBF` and labels from the collection's project `labels.DBF` tables are available in completion, hover, references, and workspace-symbol search. Alarm tags from project alarm DBFs are matched for documented alarm properties such as `.High`, `.L`, and `.LL` ([AVEVA alarm properties](https://docs.aveva.com/bundle/plant-scada/page/1068486.html)). Label hover and completion show the compile-time `EXPR` value. Workspace-symbol search remains workspace-wide across indexed projects. Opening either the collection root or an individual project directory discovers the project metadata.

### VS Code configuration and troubleshooting

The extension uses `cicode-lsp` and `cicode-fmt` from `PATH` by default. Set
`cicode.languageServer.path` to an absolute path or command name when the
language server is installed elsewhere; `cicode.languageServer.args` passes
additional arguments to it. The complete extension settings and setup guide
are in [editors/vscode/README.md](editors/vscode/README.md).

For missing project symbols, open the project directory or the collection
directory containing `MASTER.DBF`, check that each `include.DBF` entry names a
project in the master table, and inspect **View → Output → Cicode Language
Server** for malformed, unresolved, or cyclic project metadata. Project
metadata tables `variable.DBF`, `labels.DBF`, and the alarm DBFs are read from project folders;
malformed or unreadable tables are also reported there. Without usable project metadata, symbol
resolution falls back to the indexed workspace.

## Format Cicode

`cicode-fmt` formats named files to standard output by default. Pass `-w` to update the files in place:

```powershell
go run ./cmd/cicode-fmt file.ci
go run ./cmd/cicode-fmt -w file.ci
```

The VS Code extension uses LSP document formatting backed by the same shared
formatter; `cicode-fmt` remains available for command-line use.

## Vet Cicode

`cicode-vet` checks Cicode files for the supported lexical, structural,
expression, declaration, and project function-call diagnostics. It reports
unused local variables, duplicate functions, inaccessible calls to project
`PRIVATE` functions, and calls to obsolete built-ins documented in the embedded
Plant SCADA metadata. Pass `.ci` files or directories; directories are searched
recursively. With no arguments, it checks the current directory. Diagnostics
include file, line, and column, and the command exits nonzero if it finds a
diagnostic or cannot read an input.

```powershell
go run ./cmd/cicode-vet
go run ./cmd/cicode-vet path\to\project
go run ./cmd/cicode-vet Main.ci Library.ci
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

## Validate and package

Run the Go checks from the repository root and compile the VS Code extension
using the committed npm lockfile:

```powershell
go test ./...
go vet ./...
go build -o cicode-lsp.exe ./cmd/cicode-lsp
go build -o cicode-fmt.exe ./cmd/cicode-fmt
go build -o cicode-vet.exe ./cmd/cicode-vet
Push-Location editors/vscode
npm ci
npm run compile
npx --yes @vscode/vsce package --allow-missing-repository
Pop-Location
```

The VSIX contains the extension client and embedded standard-function metadata
is compiled into the separately distributed `cicode-lsp` executable. The VSIX
does not bundle either Go executable; provide binaries for the target platform
separately or configure executable paths in VS Code. See the [VS Code guide](editors/vscode/README.md)
for configuration, troubleshooting, and a release smoke-test checklist.
Release notes are in [CHANGELOG.md](CHANGELOG.md).

## Current support

The parser recognizes `FUNCTION` declarations (including return types and `PRIVATE`/`PUBLIC`/`GLOBAL`/`MODULE` modifiers) and typed variables (`BOOL`, `INT`, `LONG`, `OBJECT`, `QUALITY`, `REAL`, `STRING`, `TIME`, `TIMESTAMP`, `UINT`, `ULONG`, and `WORD`). Completion offers those types, Cicode keywords, visible project symbols, and the 1,154 unique standard functions linked from AVEVA's [Cicode Function Categories](https://docs.aveva.com/bundle/plant-scada/page/1060491.html). Standard-function suggestions include their category and a direct reference link. Hover shows official syntax, summary, and return-value information; signature help tracks the active argument, including nested calls. Function metadata is embedded from the current Plant SCADA reference pages, so help works offline. Completion filters by the current identifier prefix, respects function-local scope, and is suppressed inside comments and quoted strings. Both current Plant SCADA and legacy CitectSCADA files use the same initial syntax subset.

This is not a complete Cicode parser or compiler. Syntax diagnostics check unterminated strings/comments, delimiter matching, control-block structure and required headers, plus supported expressions in `IF`/`WHILE`, `ELSIF`, assignment, and `RETURN` statements. The LSP additionally warns about unused local variables, duplicate functions, calls to inaccessible project `PRIVATE` functions, obsolete built-ins, and argument-count mismatches for unambiguous complete signatures. Call hierarchy prepare, incoming, and outgoing results are limited to the current project's visible include closure and do not expose file-local `PRIVATE` functions across source files. Obsolete built-in data comes from embedded Plant SCADA metadata, and a replacement quick fix is offered only when that metadata names one explicitly. Incomplete and ambiguous declarations are not guessed. The command-line vet tool also offers opt-in style and strict-type heuristics; undeclared-name analysis remains opt-in via `-unmatched` because project tags, external libraries, and runtime symbols may not be indexed. When project metadata is available, project features resolve declarations only in the current project and its transitively included projects, plus the system `Include` project when present in the same `MASTER.DBF` collection. `MASTER.DBF` supplies project names and paths; each project's `include.DBF` supplies included project names. Deleted DBF records are ignored, project names are matched case-insensitively, and unresolved or cyclic includes are reported in the language-server log. Project variables are loaded from `variable.DBF` and `locvar.DBF` records with valid Cicode identifiers; their type, address, unit, format, and comment are shown when available. Project alarm tags are loaded from the `TAG` fields of `advalm.DBF`, `anaalm.DBF`, `digalm.DBF`, `hresalm.DBF`, `dbptalm.DBF`, and `hardalm.DBF`; supported alarm-property suffixes such as `.High`, `.L`, and `.LL` resolve to their base alarm tag for hover, references, and DBF navigation. Project labels are loaded from `labels.DBF` records with valid Cicode identifiers; their compile-time expression and comment are shown when available. Equipment paths and `EQUIP`/`ITEM` variable metadata from `equip.DBF` and `variable.DBF` support dotted equipment completion, hover, references, and DBF navigation; tag element suffixes such as `.v`, `.vt`, `.q`, `.raw`, and `.status` resolve to their base tag and are identified in hover. Variables and labels participate in completion, hover, references, and workspace-symbol search, but do not support go-to-definition or rename because the DBF row is not a Cicode source declaration. Ambiguous same-name project metadata symbols are not assigned arbitrary hover or reference results. Without usable project metadata, symbol resolution retains workspace-wide behavior. Workspace-symbol search always remains workspace-wide. Semantic highlighting classifies supported lexical and parsed symbol categories; unresolved identifiers and unsupported syntax are left unclassified. Project-function signatures and call snippets are provided only when the complete parameter list has reliably parsed typed parameter names. Standard-function snippets use the embedded documented signatures. Quick fixes remove a uniquely diagnosed unmatched closing delimiter or insert a matching closer for a sole trailing opening delimiter; mismatched, nested, and ambiguous delimiters are not auto-fixed. Rename is limited to uniquely resolved source project symbols, respects function-local scope and case-insensitive names, and rejects invalid, reserved, ambiguous, or colliding targets. The formatter uppercases recognized Cicode keywords and built-in types, separates top-level functions with one blank line, normalizes line endings and spacing, and preserves identifier spelling and string/comment contents. These checks are regression-tested against the included `.ci` samples, but statement and expression grammar is not fully validated, so this is not a replacement for the Plant SCADA/Citect compiler. Standard-function metadata follows Plant SCADA 2023 R2; legacy-specific signatures are not included. The VS Code extension is in `editors/vscode`. Navigation and project-symbol completion use declarations found in open documents and indexed `.ci` workspace files.