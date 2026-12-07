package main

import (
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"cicodetools/internal/cicode"
	"cicodetools/internal/lsp"
)

type sourceFile struct {
	path   string
	source string
}

type replacement struct {
	span cicode.Span
	text string
}

func main() {
	write := flag.Bool("w", false, "write fixes to source files")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "Usage: cicode-fix [-w] [files or directories...]")
		flag.PrintDefaults()
	}
	flag.Parse()
	os.Exit(run(flag.Args(), *write, os.Stdout, os.Stderr))
}

func run(paths []string, write bool, stdout, stderr io.Writer) int {
	files, failed := readSourceFiles(paths, stderr)
	if failed {
		return 1
	}
	functions := make([][]cicode.FunctionDeclaration, len(files))
	for index, file := range files {
		functions[index] = cicode.Parse(file.source).Functions
	}

	for index, file := range files {
		projectFunctions := make([]cicode.FunctionDeclaration, 0)
		for otherIndex, declarations := range functions {
			if otherIndex != index {
				projectFunctions = append(projectFunctions, declarations...)
			}
		}
		diagnostics := cicode.ValidateWithOptions(file.source, cicode.ValidationOptions{
			ProjectFunctions: projectFunctions,
			ObsoleteFunctions: lsp.ObsoleteStandardFunctions(),
		})
		replacements := make([]replacement, 0)
		for _, diagnostic := range diagnostics {
			if diagnostic.Code != "cicode.call.obsolete-built-in" ||
				diagnostic.Span.Start < 0 || diagnostic.Span.End > len(file.source) ||
				diagnostic.Span.Start >= diagnostic.Span.End {
				continue
			}
			oldName := file.source[diagnostic.Span.Start:diagnostic.Span.End]
			newName, ok := lsp.ObsoleteStandardFunctionReplacement(oldName)
			if !ok {
				continue
			}
			replacements = append(replacements, replacement{span: diagnostic.Span, text: newName})
		}
		if len(replacements) == 0 {
			continue
		}

		sort.Slice(replacements, func(i, j int) bool {
			return replacements[i].span.Start < replacements[j].span.Start
		})
		updated := file.source
		for replacementIndex := len(replacements) - 1; replacementIndex >= 0; replacementIndex-- {
			edit := replacements[replacementIndex]
			updated = updated[:edit.span.Start] + edit.text + updated[edit.span.End:]
		}

		if write {
			info, err := os.Stat(file.path)
			if err == nil {
				err = os.WriteFile(file.path, []byte(updated), info.Mode().Perm())
			}
			if err != nil {
				fmt.Fprintf(stderr, "cicode-fix: %s: %v\n", file.path, err)
				failed = true
				continue
			}
			fmt.Fprintf(stdout, "%s: applied %d fix(es)\n", file.path, len(replacements))
			continue
		}

		for _, edit := range replacements {
			line, column := sourcePosition(file.source, edit.span.Start)
			oldName := file.source[edit.span.Start:edit.span.End]
			fmt.Fprintf(stdout, "%s:%d:%d: %s -> %s\n", file.path, line, column, oldName, edit.text)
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
			fmt.Fprintf(stderr, "cicode-fix: %s: %v\n", path, err)
			failed = true
			return
		}
		key := filepath.Clean(absolutePath)
		if _, exists := seen[key]; exists {
			return
		}
		source, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintf(stderr, "cicode-fix: %s: %v\n", path, err)
			failed = true
			return
		}
		seen[key] = struct{}{}
		files = append(files, sourceFile{path: path, source: string(source)})
	}

	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			fmt.Fprintf(stderr, "cicode-fix: %s: %v\n", path, err)
			failed = true
			continue
		}
		if info.IsDir() {
			err := filepath.WalkDir(path, func(currentPath string, entry fs.DirEntry, walkErr error) error {
				if walkErr != nil {
					fmt.Fprintf(stderr, "cicode-fix: %s: %v\n", currentPath, walkErr)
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
				fmt.Fprintf(stderr, "cicode-fix: %s: %v\n", path, err)
				failed = true
			}
			continue
		}
		if !strings.EqualFold(filepath.Ext(path), ".ci") {
			fmt.Fprintf(stderr, "cicode-fix: %s: expected a .ci file or directory\n", path)
			failed = true
			continue
		}
		addFile(path)
	}
	return files, failed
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
