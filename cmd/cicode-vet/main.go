package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/davidjohnmiller/CicodeTools/internal/cicode"
	"github.com/davidjohnmiller/CicodeTools/internal/lsp"
)

type sourceFile struct {
	path   string
	source string
}

func main() {
	unmatched := flag.Bool("unmatched", false, "list references without a matching parsed declaration")
	undeclared := flag.Bool("undeclared", false, "warn about references not resolved to declarations or project metadata")
	typeChecking := flag.Bool("types", false, "warn about clearly incompatible assignment types")
	styleChecks := flag.Bool("style", false, "enable optional style diagnostics")
	strictTypes := flag.Bool("strict-types", false, "warn about unrecognized declaration types")
	maxLineLength := flag.Int("max-line-length", 120, "maximum line length when -style is enabled")
	maxNestingDepth := flag.Int("max-nesting-depth", 6, "maximum nesting depth when -style is enabled")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "Usage: cicode-vet [-unmatched] [-style] [-strict-types] [files or directories...]")
		flag.PrintDefaults()
	}
	flag.Parse()
	if *unmatched {
		os.Exit(runUnmatched(flag.Args(), os.Stdout, os.Stderr))
	}
	os.Exit(runWithOptions(flag.Args(), os.Stdout, os.Stderr, cicode.ValidationOptions{
		StyleChecks:     *styleChecks,
		StrictTypes:     *strictTypes,
		UnusedVariables: true,
		UndeclaredNames: *undeclared,
		TypeChecking:    *typeChecking,
		MaxLineLength:   *maxLineLength,
		MaxNestingDepth: *maxNestingDepth,
	}))
}

func run(paths []string, stdout, stderr io.Writer) int {
	return runWithOptions(paths, stdout, stderr, cicode.ValidationOptions{UnusedVariables: true})
}

func runWithOptions(paths []string, stdout, stderr io.Writer, options cicode.ValidationOptions) int {
	files, failed := readSourceFiles(paths, stderr)
	server := lsp.NewServer()
	if options.UndeclaredNames {
		roots, err := workspaceRoots(files)
		if err != nil {
			fmt.Fprintf(stderr, "cicode-vet: %v\n", err)
			failed = true
		}
		for _, root := range roots {
			if err := server.IndexWorkspace(root); err != nil {
				fmt.Fprintf(stderr, "cicode-vet: indexing %s: %v\n", root, err)
				failed = true
			}
		}
	}
	functions := make([][]cicode.FunctionDeclaration, len(files))
	var allFunctions []cicode.FunctionDeclaration
	for index, file := range files {
		functions[index] = cicode.Parse(file.source).Functions
		allFunctions = append(allFunctions, functions[index]...)
	}

	for index, file := range files {
		projectFunctions := make([]cicode.FunctionDeclaration, 0, len(allFunctions)-len(functions[index]))
		for otherIndex, declarations := range functions {
			if otherIndex != index {
				projectFunctions = append(projectFunctions, declarations...)
			}
		}
		fileOptions := options
		fileOptions.ProjectFunctions = projectFunctions
		fileOptions.ObsoleteFunctions = lsp.ObsoleteStandardFunctions()
		if options.TypeChecking {
			fileOptions.StandardFunctionParameterTypes = make(map[string][]string)
			for name := range lsp.StandardFunctionNames() {
				if parameterTypes, ok := lsp.StandardFunctionParameterTypes(name); ok {
					fileOptions.StandardFunctionParameterTypes[name] = parameterTypes
				}
			}
		}
		if options.UndeclaredNames {
			fileOptions.KnownNames = lsp.StandardFunctionNames()
			for name := range server.ProjectSymbols(file.path) {
				fileOptions.KnownNames[name] = struct{}{}
			}
		}
		for _, diagnostic := range cicode.ValidateWithOptions(file.source, fileOptions) {
			line, column := sourcePosition(file.source, diagnostic.Span.Start)
			if diagnostic.Severity == cicode.DiagnosticWarning {
				fmt.Fprintf(stdout, "%s:%d:%d: warning: %s\n", file.path, line, column, diagnostic.Message)
			} else {
				fmt.Fprintf(stdout, "%s:%d:%d: %s\n", file.path, line, column, diagnostic.Message)
			}
			failed = true
		}
	}

	if failed {
		return 1
	}
	return 0
}

func readSourceFiles(paths []string, stderr io.Writer) ([]sourceFile, bool) {
	if len(paths) == 0 {
		paths = []string{"."}
	}

	files := make([]sourceFile, 0)
	seen := make(map[string]struct{})
	failed := false
	addFile := func(path string) {
		absolutePath, err := filepath.Abs(path)
		if err != nil {
			fmt.Fprintf(stderr, "cicode-vet: %s: %v\n", path, err)
			failed = true
			return
		}
		key := filepath.Clean(absolutePath)
		if _, exists := seen[key]; exists {
			return
		}
		source, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintf(stderr, "cicode-vet: %s: %v\n", path, err)
			failed = true
			return
		}
		seen[key] = struct{}{}
		files = append(files, sourceFile{path: path, source: string(source)})
	}

	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			fmt.Fprintf(stderr, "cicode-vet: %s: %v\n", path, err)
			failed = true
			continue
		}
		if info.IsDir() {
			err := filepath.WalkDir(path, func(currentPath string, entry fs.DirEntry, walkErr error) error {
				if walkErr != nil {
					fmt.Fprintf(stderr, "cicode-vet: %s: %v\n", currentPath, walkErr)
					failed = true
					return nil
				}
				if entry.IsDir() {
					name := entry.Name()
					if currentPath != path && (strings.HasPrefix(name, ".") ||
						strings.EqualFold(name, "bin") || strings.EqualFold(name, "obj")) {
						return filepath.SkipDir
					}
					return nil
				}
				if strings.EqualFold(filepath.Ext(currentPath), ".ci") {
					addFile(currentPath)
				}
				return nil
			})
			if err != nil {
				fmt.Fprintf(stderr, "cicode-vet: %s: %v\n", path, err)
				failed = true
			}
			continue
		}
		if !strings.EqualFold(filepath.Ext(path), ".ci") {
			fmt.Fprintf(stderr, "cicode-vet: %s: expected a .ci file or directory\n", path)
			failed = true
			continue
		}
		addFile(path)
	}

	return files, failed
}

type unmatchedSymbol struct {
	name   string
	count  int
	path   string
	line   int
	column int
}

func runUnmatched(paths []string, stdout, stderr io.Writer) int {
	files, failed := readSourceFiles(paths, stderr)
	server := lsp.NewServer()
	roots, err := workspaceRoots(files)
	if err != nil {
		fmt.Fprintf(stderr, "cicode-vet: %v\n", err)
		failed = true
	}
	for _, root := range roots {
		if err := server.IndexWorkspace(root); err != nil {
			fmt.Fprintf(stderr, "cicode-vet: indexing %s: %v\n", root, err)
			failed = true
		}
	}

	documents := make([]cicode.Document, len(files))
	globals := make(map[string]struct{})
	locals := make([]map[string]struct{}, len(files))
	for index, file := range files {
		documents[index] = cicode.Parse(file.source)
		locals[index] = make(map[string]struct{})
		for _, symbol := range documents[index].Symbols {
			name := strings.ToUpper(symbol.Name)
			if symbol.Scope == "" {
				globals[name] = struct{}{}
			} else {
				locals[index][strings.ToUpper(symbol.Scope)+"\x00"+name] = struct{}{}
			}
		}
	}

	unmatched := make(map[string]*unmatchedSymbol)
	for index, file := range files {
		projectSymbols := server.ProjectSymbols(file.path)
		dottedTags := make(map[int]string)
		for _, dotted := range cicode.DottedIdentifiers(file.source) {
			if len(dotted.Segments) < 2 {
				continue
			}
			dottedTags[dotted.SegmentSpans[len(dotted.SegmentSpans)-1].Start] =
				strings.Join(dotted.Segments[:len(dotted.Segments)-1], ".")
		}
		for _, reference := range documents[index].References {
			name := strings.ToUpper(reference.Name)
			if tag, ok := dottedTags[reference.Span.Start]; ok {
				if server.HasProjectTagExtension(tag, reference.Name, file.path) ||
					server.HasAlarmProperty(tag, reference.Name, file.path) {
					continue
				}
			}
			if lsp.IsStandardFunction(name) {
				continue
			}
			if _, found := projectSymbols[name]; found {
				continue
			}
			if _, found := globals[name]; found {
				continue
			}
			if reference.Scope != "" {
				if _, found := locals[index][strings.ToUpper(reference.Scope)+"\x00"+name]; found {
					continue
				}
			}
			symbol := unmatched[name]
			if symbol == nil {
				line, column := sourcePosition(file.source, reference.Span.Start)
				symbol = &unmatchedSymbol{
					name: reference.Name, path: file.path, line: line, column: column,
				}
				unmatched[name] = symbol
			}
			symbol.count++
		}
	}

	symbols := make([]unmatchedSymbol, 0, len(unmatched))
	for _, symbol := range unmatched {
		symbols = append(symbols, *symbol)
	}
	sort.Slice(symbols, func(i, j int) bool {
		left, right := strings.ToUpper(symbols[i].name), strings.ToUpper(symbols[j].name)
		if left == right {
			return symbols[i].name < symbols[j].name
		}
		return left < right
	})
	for _, symbol := range symbols {
		fmt.Fprintf(stdout, "%s: %d reference(s), first at %s:%d:%d\n",
			symbol.name, symbol.count, symbol.path, symbol.line, symbol.column)
	}

	if failed {
		return 1
	}
	return 0
}

func workspaceRoots(files []sourceFile) ([]string, error) {
	roots := make([]string, 0)
	seen := make(map[string]struct{})
	for _, file := range files {
		root := filepath.Dir(file.path)
		for candidate := root; ; candidate = filepath.Dir(candidate) {
			_, err := os.Stat(filepath.Join(candidate, "MASTER.DBF"))
			if err == nil {
				root = candidate
				break
			}
			if !errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("%s: %w", candidate, err)
			}
			parent := filepath.Dir(candidate)
			if parent == candidate {
				break
			}
		}
		absolute, err := filepath.Abs(root)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", root, err)
		}
		key := filepath.Clean(absolute)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		roots = append(roots, root)
	}
	sort.Strings(roots)
	return roots, nil
}

func sourcePosition(source string, offset int) (int, int) {
	if offset < 0 {
		offset = 0
	}
	if offset > len(source) {
		offset = len(source)
	}
	line, column := 1, 1
	for index := 0; index < offset; {
		switch source[index] {
		case '\r':
			line++
			column = 1
			index++
			if index < offset && source[index] == '\n' {
				index++
			}
		case '\n':
			line++
			column = 1
			index++
		default:
			_, size := utf8.DecodeRuneInString(source[index:offset])
			index += size
			column++
		}
	}
	return line, column
}
