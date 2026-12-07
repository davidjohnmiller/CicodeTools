# Cicode Tools for VS Code

The extension associates `.ci` files with Cicode, starts `cicode-lsp`, and
uses LSP document formatting backed by the shared Cicode formatter. Language
features include workspace symbols, navigation and references, scoped rename,
workspace diagnostics and safe quick fixes, context-ranked completion, hover
and signature help, parameter-name inlay hints, function reference CodeLens,
folding for supported blocks and comment groups, and semantic highlighting.
Commands can insert a function documentation skeleton or open the online help
page for a documented standard function.

## Requirements

- VS Code 1.90 or later.
- Go 1.27 or later to build the command-line tools.
- Node.js and npm to compile or package the extension.
- The `cicode-lsp` and `cicode-fmt` executables available on `PATH`, or
  configured executable paths.

## Build from source

From the repository root, build both tools:

```powershell
go build -o cicode-lsp.exe ./cmd/cicode-lsp
go build -o cicode-fmt.exe ./cmd/cicode-fmt
```

From this directory, install the locked extension dependencies and compile:

```powershell
npm ci
npm run compile
```

Open `editors/vscode` in VS Code and press **F5** to launch an Extension
Development Host. Open a workspace containing more than one `.ci` file to
exercise project indexing and navigation.

## Configuration

| Setting | Default | Description |
| --- | --- | --- |
| `cicode.languageServer.path` | `cicode-lsp` | Executable path or command on `PATH`. If the executable is built in the repository root, the extension looks for it there first. |
| `cicode.languageServer.args` | `[]` | Arguments passed to the language server. |
| `cicode.inlayHints.enabled` | `true` | Show parameter-name hints for calls with an unambiguous parsed project signature. Hints use currently open Cicode documents. |
| `cicode.documentation.template` | `/**\n * ${function}\n *\n * ${parameters}\n */` | Template used by **Cicode: Insert Function Documentation Comment**. Supports `${function}` and `${parameters}` placeholders. |
| `cicode.diagnostics.undeclaredNames` | `false` | Warn about identifiers that cannot be resolved to source declarations, standard functions, or visible project metadata. |
| `cicode.diagnostics.typeChecking` | `false` | Warn about clear assignment-type mismatches between declarations and literals. |

Use an absolute path for `cicode.languageServer.path` when the language server
is not on `PATH`. The `cicode-fmt` executable remains available as a standalone
command-line formatter; editor formatting is provided by `cicode-lsp`.

## Feature boundaries

- Rename requires a uniquely resolved project symbol. It refuses ambiguous or
  unresolved symbols, invalid/reserved names, and declaration collisions.
- Quick fixes remove a diagnosed unmatched closing delimiter or insert a
  matching closer for a sole trailing opening delimiter. They do not repair
  mismatched, nested, or otherwise ambiguous delimiters.
- Project-function hover, signature help, and call snippets require a complete
  function parameter list with reliably parsed typed parameter names.
- Inlay hints require a unique project function declaration with completely
  parsed typed parameter names. The provider considers currently open Cicode
  documents and suppresses hints for calls that appear shadowed by typed
  variables.
- Function reference CodeLens is shown only when the function declaration is
  unique in the visible project documents. Folding covers recognized function
  and control-flow blocks plus adjacent multiline comment blocks.
- Documentation comments can be customized with the
  `cicode.documentation.template` setting. `${parameters}` expands to `@param`
  lines; `${function}` expands to the declaration name.
- Standard-function help opens the Plant SCADA reference page when the
  embedded metadata provides one; this command requires an internet connection.
- Unresolved identifiers and unsupported syntax are intentionally omitted from
  semantic highlighting.
- Diagnostics cover a supported syntax subset and are not a replacement for
  the AVEVA compiler. They include unused local variables, duplicate functions,
  calls to inaccessible project `PRIVATE` functions, obsolete built-ins, and
  cross-file argument-count warnings for one complete, unambiguous declaration.
  Obsolete built-in diagnostics use the embedded Plant SCADA metadata and offer
  a quick fix only when it specifies an explicit replacement. Style, strict-type,
  and undeclared-name heuristics remain opt-in in `cicode-vet` to avoid noisy LSP
  results when project or runtime metadata is incomplete. When `MASTER.DBF` and
  project `include.DBF` files are
  available, project navigation and analysis follow nested includes; unresolved
  or cyclic include metadata is reported in the language-server log. Without
  project metadata, resolution falls back to the workspace. Workspace-symbol
  search remains workspace-wide. External functions and legacy-only metadata
  are not inferred.

The repository root README has additional language-server and formatter
details when working from source.

## Troubleshooting

1. **The language server does not start:** verify `cicode-lsp` runs from a
   terminal, then set `cicode.languageServer.path` to its absolute path.
   Check **View → Output → Cicode Language Server** for startup errors.
2. **Formatting does not run:** verify `cicode-lsp` starts successfully and
   select **Cicode Tools** as the default formatter for Cicode if another
   extension owns the command.
3. **Workspace symbols are missing:** open the project root (not only a single
   file), ensure source files use the `.ci` extension, and wait for indexing.
   Hidden folders, `bin`, and `obj` are excluded from indexing.
4. **Project symbols are missing:** open the project folder or its collection
   folder containing `MASTER.DBF`. Check `MASTER.DBF` project paths and project
   `include.DBF` names, then inspect the language-server output for malformed,
   unresolved, or cyclic include metadata. Without usable project metadata,
   symbol resolution falls back to the workspace.
5. **A diagnostic or semantic token seems missing:** the server intentionally
   handles only supported syntax. Confirm the source is saved/open in the
   active workspace and consult the feature boundaries above.
6. **The extension does not activate:** confirm the document is recognized as
   Cicode (`.ci`) and that the installed VS Code version meets the minimum.

## Release smoke-test checklist

In an Extension Development Host with two or more `.ci` files open:

- Confirm server startup, completion in code, and no completion inside
  comments or strings.
- Confirm project symbols appear in **Go to Symbol in Workspace** (`Ctrl+T`),
  and verify definition and references across files.
- Verify hover/signature help for a project function with typed parameters and
  for an embedded standard function; check active argument tracking.
- Verify semantic highlighting for keywords, types, declarations/references,
  comments, and strings, including incomplete source.
- Rename a unique project function and a local variable; confirm an ambiguous
  rename is rejected and shadowed locals are not changed.
- Add an unmatched closing delimiter and a sole trailing opening delimiter,
  apply their offered quick fixes, and verify the resulting source. Confirm
  mismatched and nested delimiters are not auto-fixed.
- Edit and save a file, create a `.ci` file, and delete one; confirm workspace
  symbols refresh. Close a document with diagnostics and confirm they clear.
- Open the sample project collection with `MASTER.DBF`; verify completion and
  navigation in `Example` resolve through its nested `include.DBF` projects.
  Change an include entry and confirm visible project symbols refresh.
- Run **Format Document** and verify its output matches `cicode-fmt`.

## Packaging

From this directory, compile and package the versioned extension:

```powershell
npm ci
npm run compile
npx --yes @vscode/vsce package --allow-missing-repository
```

The VSIX contains the extension client, compiled JavaScript, grammar, language
configuration, and runtime dependencies. It does not contain the Go
executables: build `cicode-lsp` and `cicode-fmt` for each target platform and
distribute them alongside the VSIX. Put the executables on `PATH` or configure
`cicode.languageServer.path`. The standard-function JSON metadata is embedded
in the `cicode-lsp` executable, so its completion, hover, and signature help
work offline.
