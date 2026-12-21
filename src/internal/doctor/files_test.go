package doctor

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Count filesystem calls in the Go source blocks reached by a real lookup.
// The only Lstats in this fixture are the three checks for the .git marker.
func TestLookupFilesystemCallsOnMissingPaths(t *testing.T) {
	moduleDir := filepath.Join("..", "..")
	fixture := t.TempDir()
	home := filepath.Join(fixture, "home")
	coverage := filepath.Join(fixture, "coverage")
	repo := filepath.Join(fixture, "repo")
	cwd := filepath.Join(repo, "a", "b")
	for _, dir := range []string{home, coverage, filepath.Join(repo, ".git"), cwd} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	binary := filepath.Join(fixture, "gig")
	build := exec.Command("go", "build", "-cover", "-covermode=count", "-o", binary, "./cmd/gig")
	build.Dir = moduleDir
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build coverage binary: %v\n%s", err, out)
	}
	lookup := exec.Command(binary, "who", "session", "--json")
	lookup.Dir = cwd
	lookup.Env = []string{"HOME=" + home, "PATH=" + fixture, "GOCOVERDIR=" + coverage}
	if out, err := lookup.CombinedOutput(); err != nil {
		t.Fatalf("run lookup: %v\n%s", err, out)
	}
	profile := filepath.Join(fixture, "profile.out")
	if out, err := exec.Command("go", "tool", "covdata", "textfmt", "-i="+coverage, "-o="+profile).CombinedOutput(); err != nil {
		t.Fatalf("read lookup coverage: %v\n%s", err, out)
	}
	data, err := os.ReadFile(profile)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"ReadDir": 5, "ReadFile": 1, "Stat": 3, "Lstat": 3}
	if got := coveredFileCalls(t, moduleDir, string(data)); !maps.Equal(got, want) {
		t.Errorf("lookup filesystem calls = %v, want %v", got, want)
	}
}

type coveredBlock struct {
	startLine, startColumn, endLine, endColumn int
	count                                      int
}

func coveredFileCalls(t *testing.T, moduleDir, profile string) map[string]int {
	t.Helper()
	const modulePrefix = "github.com/sahil87/gig/"
	byFile := make(map[string][]coveredBlock)
	for line := range strings.Lines(profile) {
		file, span, _ := strings.Cut(line, ":")
		file, local := strings.CutPrefix(file, modulePrefix)
		if !local {
			continue
		}
		var block coveredBlock
		var statements int
		if _, err := fmt.Sscanf(span, "%d.%d,%d.%d %d %d", &block.startLine, &block.startColumn,
			&block.endLine, &block.endColumn, &statements, &block.count); err != nil {
			t.Fatalf("parse coverage block %q: %v", line, err)
		}
		if block.count > 0 {
			byFile[file] = append(byFile[file], block)
		}
	}
	calls := make(map[string]int)
	positions := token.NewFileSet()
	for file, blocks := range byFile {
		source, err := parser.ParseFile(positions, filepath.Join(moduleDir, file), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for node := range ast.Preorder(source) {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				continue
			}
			selector, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				continue
			}
			receiver, ok := selector.X.(*ast.Ident)
			if !ok || receiver.Name != "os" {
				continue
			}
			switch selector.Sel.Name {
			case "ReadDir", "ReadFile", "Stat", "Lstat", "Readlink", "Open", "OpenFile":
				filePositions := positions.File(call.Pos())
				for _, block := range blocks {
					start := filePositions.LineStart(block.startLine) + token.Pos(block.startColumn-1)
					end := filePositions.LineStart(block.endLine) + token.Pos(block.endColumn-1)
					if start <= call.Pos() && call.Pos() < end {
						calls[selector.Sel.Name] += block.count
					}
				}
			}
		}
	}
	return calls
}
