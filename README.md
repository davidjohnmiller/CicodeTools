# CicodeTools

CicodeTools provides Cicode language support and command-line tooling for Plant SCADA and legacy CitectSCADA projects.

It includes:

- **cicode-lsp**: completion, hover, signature help, navigation, diagnostics, formatting, rename, and workspace symbols for editors that support the Language Server Protocol
- **cicode-fmt**: a command-line Cicode formatter
- **cicode-vet**: structural and cross-file checks for Cicode source
- **Cicode Tools for VS Code**: a ready-to-use VS Code extension

## Quick start

### Use with VS Code

1. Install Go 1.27 or later and Node.js/npm if you will build from source.
2. Build the Go tools:

   ```powershell
   go build -o cicode-lsp.exe ./cmd/cicode-lsp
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
```

`-unmatched` is exploratory: a name may be supplied by a library or runtime system that is not present in the indexed source or project DBFs.

## Build and test

Build all executables:

```powershell
go build -o cicode-lsp.exe ./cmd/cicode-lsp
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

- It does not cover every Cicode statement and expression.
- Diagnostics, rename, quick fixes, and call checks are conservative.
- Project metadata must be readable and unambiguous for a symbol to be resolved uniquely.
- Standard-function help is based on embedded Plant SCADA metadata and works offline. Standard-function links may require an internet connection.
- Legacy-only signatures and external runtime symbols are not inferred.
- Optional vet heuristics can report project-specific types or external symbols.

These checks and formatting behavior are useful development aids, but they do not replace the AVEVA/Plant SCADA or CitectSCADA compiler.

## Troubleshooting

| Problem | Check |
| --- | --- |
| The language server does not start | Run `cicode-lsp.exe` from a terminal. Set `cicode.languageServer.path` to the executable's absolute path if it is not on `PATH`. |
| The extension does not activate | Confirm the file uses `.ci` and VS Code 1.90 or later is installed. |
| Formatting does not run | Confirm `cicode-lsp` starts and Cicode Tools is the default formatter for Cicode files. |
| Workspace symbols are missing | Open the workspace/project root, save `.ci` files, and wait for indexing. Hidden directories, `bin`, and `obj` are skipped. |
| Project symbols are missing | Open the collection or project root, verify `MASTER.DBF`/`include.DBF`, and inspect the language-server output. |
| Completion appears inside comments or strings | Completion should be suppressed inside comments and quoted strings; report a reproducible example if it occurs elsewhere. |

Server startup and metadata messages appear under **View → Output → Cicode Language Server**.

## Repository layout

- `internal/cicode`: lexer, parser, validator, and formatter shared by the tools
- `internal/lsp`: language-server implementation and project metadata handling
- `cmd/cicode-lsp`: language-server executable
- `cmd/cicode-fmt`: command-line formatter
- `cmd/cicode-vet`: command-line vet tool
- `editors/vscode`: VS Code extension source
- `samples`: example Cicode project files

Release history is available in [CHANGELOG.md](CHANGELOG.md). Documentation for the VS Code extension is in [editors/vscode/README.md](editors/vscode/README.md).
