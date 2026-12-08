# Changelog

## Unreleased

## 0.4.0 - 2026-12-08

- Added `cicode-fix` for previewing and applying conservative replacements for
  obsolete built-in Cicode calls with explicit replacement metadata.
- Added opt-in assignment-type checking for clearly incompatible Cicode
  declarations and literal assignments through `cicode-vet -types` and
  `cicode.diagnostics.typeChecking`, including project and typed standard-function
  call arguments.
- Added opt-in undeclared-name diagnostics for Cicode source in `cicode-vet`
  (`-undeclared`) and the VS Code language server
  (`cicode.diagnostics.undeclaredNames`). Resolution includes source
  declarations, standard functions, and visible project DBF metadata while
  preserving dotted equipment/tag chains.
- Added LSP call hierarchy for prepared function declarations, incoming callers,
  and outgoing callee groups based on parsed project source references. Call
  results are scoped to the current project's visible include closure and
  respect file-local `PRIVATE` functions.
- Added the standalone `cicode-mcp` stdio server with Cicode analysis,
  formatting, and project-symbol tools, plus model guidance via `-instructions`.

## 0.3.0 - 2026-11-06

- Added project-specific symbol resolution from `MASTER.DBF` and nested
  `include.DBF` relationships, including refreshes when project metadata
  changes.
- Scoped navigation, completion, references, rename, function help, semantic
  classification, and cross-file diagnostics to the current project and its
  included projects. Workspace-symbol search remains workspace-wide.
- Added workspace-wide diagnostics, including conservative cross-file function
  argument-count checks and refreshes for indexed file changes.
- Added a safe quick fix for a sole trailing opening delimiter.
- Added LSP document formatting and routed the VS Code formatter through the
  language server; `cicode-fmt` remains available on the command line.
- Made formatting more opinionated by normalizing recognized keywords and
  built-in types to uppercase and separating top-level functions.

## 0.2.0

- Added workspace-aware safe rename and a validated unmatched-delimiter quick
  fix.
- Improved completion ranking and added conservative project and standard
  function call snippets.
- Added hover and signature help for supported project-defined functions.
- Added semantic highlighting for supported Cicode lexical and symbol
  categories.
- Improved workspace indexing freshness, parser tolerance, and selected
  diagnostics.
- Documented supported features, boundaries, configuration, troubleshooting,
  and release smoke testing.

## 0.1.0

- Initial Cicode formatter and VS Code language-server integration.
- Added project symbols, navigation, completion, offline standard-function
  help, and structural diagnostics.
