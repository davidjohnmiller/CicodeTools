package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunPreviewsAndAppliesSafeReplacements(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Main.ci")
	source := "// UserCreate();\r\nFUNCTION Main()\r\nSTRING text = \"UserCreate()\";\r\nUserCreate();\r\nEND\r\n"
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if status := run([]string{path}, false, &stdout, &stderr); status != 0 {
		t.Fatalf("run() returned %d; stderr: %q", status, stderr.String())
	}
	if got, want := stdout.String(), path+":4:1: UserCreate -> UserCreateByRole\n"; got != want {
		t.Fatalf("preview = %q, want %q", got, want)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != source {
		t.Fatalf("preview changed source: content %q, error %v", got, err)
	}

	stdout.Reset()
	stderr.Reset()
	if status := run([]string{path}, true, &stdout, &stderr); status != 0 {
		t.Fatalf("run(-w) returned %d; stderr: %q", status, stderr.String())
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(source, "\r\nUserCreate();\r\nEND\r\n", "\r\nUserCreateByRole();\r\nEND\r\n", 1)
	if string(got) != want {
		t.Fatalf("written source = %q, want %q", got, want)
	}
}

func TestRunDoesNotReplaceProjectDefinedFunction(t *testing.T) {
	directory := t.TempDir()
	library := filepath.Join(directory, "Library.ci")
	caller := filepath.Join(directory, "Caller.ci")
	for path, source := range map[string]string{
		library: "FUNCTION UserCreate()\nEND\n",
		caller:  "FUNCTION Main()\nUserCreate();\nEND\n",
	} {
		if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	var stdout, stderr bytes.Buffer
	if status := run([]string{directory}, true, &stdout, &stderr); status != 0 {
		t.Fatalf("run() returned %d; stderr: %q", status, stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("unexpected fix for project function: %q", stdout.String())
	}
	got, err := os.ReadFile(caller)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "FUNCTION Main()\nUserCreate();\nEND\n" {
		t.Fatalf("project call was modified: %q", got)
	}
}

func TestRunDoesNotApplyObsoleteFunctionWithoutReplacement(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Main.ci")
	source := "FUNCTION Main()\nReRead();\nEND\n"
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if status := run([]string{path}, true, &stdout, &stderr); status != 0 {
		t.Fatalf("run() returned %d; stderr: %q", status, stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("unexpected fix without explicit replacement: %q", stdout.String())
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != source {
		t.Fatalf("source changed without explicit replacement: %q", got)
	}
}
