package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"testing"
)

func writeSample(t *testing.T, source string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sample.go")
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatalf("write sample: %v", err)
	}
	return path
}

func parseSample(t *testing.T, path, source string) (*ast.File, *token.FileSet) {
	t.Helper()
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, path, source, 0)
	if err != nil {
		t.Fatalf("parse sample: %v", err)
	}
	return file, fileSet
}

func toPosition(fileSet *token.FileSet, pos token.Pos) position {
	resolved := fileSet.Position(pos)
	return position{line: resolved.Line, col: resolved.Column}
}

func sampleFunction(t *testing.T, file *ast.File) *ast.FuncDecl {
	t.Helper()
	for _, declaration := range file.Decls {
		if function, ok := declaration.(*ast.FuncDecl); ok {
			return function
		}
	}
	t.Fatal("sample has no function")
	return nil
}

func TestMeasureIfBranches(t *testing.T) {
	source := `package sample

func f(x int) int {
	if x > 0 {
		return 1
	}
	return 0
}
`
	path := writeSample(t, source)
	file, fileSet := parseSample(t, path, source)
	statement := sampleFunction(t, file).Body.List[0].(*ast.IfStmt)
	condition := toPosition(fileSet, statement.If)
	thenEntry := toPosition(fileSet, statement.Body.List[0].Pos())
	blocks := []block{
		{start: condition, end: condition, count: 2},
		{start: thenEntry, end: thenEntry, count: 1},
	}
	branches, err := measureFile(path, "sample.go", blocks)
	if err != nil {
		t.Fatalf("measureFile: %v", err)
	}
	if len(branches) != 2 {
		t.Fatalf("branches = %d, want 2: %+v", len(branches), branches)
	}
	if !branches[0].covered || branches[0].label != "then" {
		t.Fatalf("then branch = %+v", branches[0])
	}
	if !branches[1].covered || branches[1].label != "else (implicit)" {
		t.Fatalf("implicit else = %+v", branches[1])
	}

	// All condition evaluations took the true path.
	blocks[1].count = 2
	branches, err = measureFile(path, "sample.go", blocks)
	if err != nil {
		t.Fatalf("measureFile: %v", err)
	}
	if branches[1].covered {
		t.Fatalf("implicit else should be uncovered: %+v", branches[1])
	}
}

func TestMeasureIfElseBranches(t *testing.T) {
	source := `package sample

func f(x int) int {
	if x > 0 {
		return 1
	} else {
		return 0
	}
}
`
	path := writeSample(t, source)
	file, fileSet := parseSample(t, path, source)
	statement := sampleFunction(t, file).Body.List[0].(*ast.IfStmt)
	alternative := statement.Else.(*ast.BlockStmt)
	blocks := []block{
		{start: toPosition(fileSet, statement.If), count: 3},
		{start: toPosition(fileSet, statement.Body.List[0].Pos()), count: 2},
		{start: toPosition(fileSet, alternative.List[0].Pos()), count: 1},
	}
	branches, err := measureFile(path, "sample.go", blocks)
	if err != nil {
		t.Fatalf("measureFile: %v", err)
	}
	if len(branches) != 2 || !branches[0].covered || !branches[1].covered {
		t.Fatalf("branches = %+v", branches)
	}
	if branches[1].label != "else" {
		t.Fatalf("else label = %q", branches[1].label)
	}
}

func TestMeasureSwitchAndLoopBranches(t *testing.T) {
	source := `package sample

func f(x int) int {
	total := 0
	for i := 0; i < x; i++ {
		total += i
	}
	switch total {
	case 1:
		return 1
	default:
		return 0
	}
}
`
	path := writeSample(t, source)
	file, fileSet := parseSample(t, path, source)
	body := sampleFunction(t, file).Body
	loop := body.List[1].(*ast.ForStmt)
	statement := body.List[2].(*ast.SwitchStmt)
	caseClause := statement.Body.List[0].(*ast.CaseClause)
	defaultClause := statement.Body.List[1].(*ast.CaseClause)
	blocks := []block{
		{start: toPosition(fileSet, loop.Body.List[0].Pos()), count: 4},
		{start: toPosition(fileSet, caseClause.Body[0].Pos()), count: 0},
		{start: toPosition(fileSet, defaultClause.Body[0].Pos()), count: 1},
	}
	branches, err := measureFile(path, "sample.go", blocks)
	if err != nil {
		t.Fatalf("measureFile: %v", err)
	}
	var loopBranch, caseBranch, defaultBranch *branch
	for index := range branches {
		switch {
		case branches[index].kind == "loop":
			loopBranch = &branches[index]
		case branches[index].kind == "switch" && branches[index].label == "case":
			caseBranch = &branches[index]
		case branches[index].kind == "switch" && branches[index].label == "default":
			defaultBranch = &branches[index]
		}
	}
	if loopBranch == nil || !loopBranch.covered {
		t.Fatalf("loop branch = %+v", loopBranch)
	}
	if caseBranch == nil || caseBranch.covered {
		t.Fatalf("case branch = %+v", caseBranch)
	}
	if defaultBranch == nil || !defaultBranch.covered {
		t.Fatalf("default branch = %+v", defaultBranch)
	}
}

func TestReadProfileMergesTestBinaries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "coverage.out")
	content := "mode: count\n" +
		"example.com/m/sample.go:1.1,1.2 1 0\n" +
		"example.com/m/sample.go:1.1,1.2 1 3\n" +
		"example.com/m/sample.go:2.1,2.2 1 4\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write profile: %v", err)
	}
	blocks, err := readProfile(path)
	if err != nil {
		t.Fatalf("readProfile: %v", err)
	}
	items := blocks["example.com/m/sample.go"]
	if len(items) != 2 {
		t.Fatalf("blocks = %d, want 2", len(items))
	}
	total := int64(0)
	for _, item := range items {
		total += item.count
	}
	if total != 7 {
		t.Fatalf("counts = %d, want 7 (3+4)", total)
	}
}

func TestReadProfileRejectsMalformedLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "coverage.out")
	if err := os.WriteFile(path, []byte("mode: count\nnot a profile line\n"), 0o600); err != nil {
		t.Fatalf("write profile: %v", err)
	}
	if _, err := readProfile(path); err == nil {
		t.Fatal("expected an error for a malformed line")
	}
}

func TestLocalPath(t *testing.T) {
	tests := []struct {
		file   string
		module string
		want   string
		ok     bool
	}{
		{file: "example.com/m/lib/x.go", module: "example.com/m", want: "lib/x.go", ok: true},
		{file: "example.com/m", module: "example.com/m", ok: false},
		{file: "example.com/other/x.go", module: "example.com/m", ok: false},
		{file: "./x.go", module: "example.com/m", want: "x.go", ok: true},
	}
	for _, test := range tests {
		got, ok := localPath(test.file, test.module)
		if got != test.want || ok != test.ok {
			t.Fatalf("localPath(%q) = %q, %v; want %q, %v",
				test.file, got, ok, test.want, test.ok)
		}
	}
}

func TestSplitPrefixesAndExclusion(t *testing.T) {
	prefixes := splitPrefixes(" tools/ , vendor/, ")
	if len(prefixes) != 2 {
		t.Fatalf("prefixes = %v", prefixes)
	}
	if !excludedBy("tools/branchcover/main.go", prefixes) {
		t.Fatal("tools path should be excluded")
	}
	if excludedBy("lib/judge/judge.go", prefixes) {
		t.Fatal("lib path should not be excluded")
	}
}
