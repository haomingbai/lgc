package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
)

type position struct {
	line int
	col  int
}

func (p position) less(q position) bool {
	return p.line < q.line || (p.line == q.line && p.col < q.col)
}

func (p position) lessEqual(q position) bool {
	return p.less(q) || p == q
}

// block is one coverage basic block. Start and end are 1-based positions from
// the profile; end is the closing position of the block.
type block struct {
	start position
	end   position
	count int64
}

// branch is one syntactic branch outcome with its measured state.
type branch struct {
	file    string
	line    int
	kind    string
	label   string
	covered bool
}

func (b branch) String() string {
	return fmt.Sprintf("%s:%d %s %s", b.file, b.line, b.kind, b.label)
}

func measureFile(path, relative string, blocks []block) ([]branch, error) {
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, path, nil, 0)
	if err != nil {
		return nil, err
	}
	index := blockIndex{fileSet: fileSet, blocks: blocks}
	var branches []branch
	ast.Inspect(file, func(node ast.Node) bool {
		switch statement := node.(type) {
		case *ast.IfStmt:
			branches = append(branches, index.ifBranches(relative, statement)...)
		case *ast.ForStmt:
			if item, ok := index.loopBranch(relative, statement.Body); ok {
				branches = append(branches, item)
			}
		case *ast.RangeStmt:
			if item, ok := index.loopBranch(relative, statement.Body); ok {
				branches = append(branches, item)
			}
		case *ast.SwitchStmt:
			branches = append(branches, index.clauseBranches(relative, statement.Body)...)
		case *ast.TypeSwitchStmt:
			branches = append(branches, index.clauseBranches(relative, statement.Body)...)
		case *ast.SelectStmt:
			branches = append(branches, index.commBranches(relative, statement.Body)...)
		}
		return true
	})
	return branches, nil
}

type blockIndex struct {
	fileSet *token.FileSet
	blocks  []block
}

func (i blockIndex) position(pos token.Pos) position {
	resolved := i.fileSet.Position(pos)
	return position{line: resolved.Line, col: resolved.Column}
}

// bodyEntry returns the execution count of the first block inside body. The
// first block by position is the branch entry because a basic block never
// starts at the opening brace.
func (i blockIndex) bodyEntry(body *ast.BlockStmt) (int64, bool) {
	if body == nil {
		return 0, false
	}
	low := i.position(body.Lbrace)
	high := i.position(body.Rbrace)
	best := position{line: 1 << 30, col: 1 << 30}
	var count int64
	found := false
	for _, item := range i.blocks {
		start := item.start
		if !low.less(start) || !start.less(high) {
			continue
		}
		if !start.less(best) {
			continue
		}
		best = start
		count = item.count
		found = true
	}
	return count, found
}

// spanEntry reports whether any executed block starts inside [low, high).
func (i blockIndex) spanEntry(low, high position) bool {
	for _, item := range i.blocks {
		if low.lessEqual(item.start) && item.start.less(high) && item.count > 0 {
			return true
		}
	}
	return false
}

// conditionCount returns the number of times a decision condition was
// evaluated. Go's instrumenter places the condition in a block that starts at
// the if keyword.
func (i blockIndex) conditionCount(start, limit token.Pos) (int64, bool) {
	low := i.position(start)
	high := i.position(limit)
	var best int64
	found := false
	for _, item := range i.blocks {
		if item.start == low {
			return item.count, true
		}
		if low.lessEqual(item.start) && item.start.less(high) {
			if !found || item.count > best {
				best = item.count
			}
			found = true
		}
	}
	if found {
		return best, true
	}
	// The instrumenter may fold short preceding statements into the same
	// block as the condition, so the block can start before the if keyword.
	// The tightest enclosing block is the best available estimate.
	var enclosing *block
	for index := range i.blocks {
		item := &i.blocks[index]
		if item.start.lessEqual(low) && low.lessEqual(item.end) {
			if enclosing == nil || enclosing.start.less(item.start) {
				enclosing = item
			}
		}
	}
	if enclosing != nil {
		return enclosing.count, true
	}
	return 0, false
}

func (i blockIndex) ifBranches(relative string, statement *ast.IfStmt) []branch {
	line := i.position(statement.If).line
	thenCount, thenFound := i.bodyEntry(statement.Body)
	condition, conditionFound := i.conditionCount(statement.If, statement.Body.Lbrace)
	if !thenFound && conditionFound {
		// An empty body has no block; the condition is the only evidence.
		thenCount = condition
	}
	branches := []branch{{
		file: relative, line: line, kind: "if",
		label: "then", covered: thenCount > 0,
	}}

	switch alternative := statement.Else.(type) {
	case nil:
		falseCount := int64(0)
		if conditionFound {
			falseCount = condition - thenCount
		}
		branches = append(branches, branch{
			file: relative, line: line, kind: "if",
			label: "else (implicit)", covered: falseCount > 0,
		})
	case *ast.IfStmt:
		nestedCount, nestedFound := i.conditionCount(alternative.If, alternative.Body.Lbrace)
		branches = append(branches, branch{
			file: relative, line: line, kind: "if",
			label: "else if", covered: nestedFound && nestedCount > 0,
		})
	case *ast.BlockStmt:
		elseCount, elseFound := i.bodyEntry(alternative)
		if !elseFound && conditionFound {
			elseCount = condition - thenCount
		}
		branches = append(branches, branch{
			file: relative, line: line, kind: "if",
			label: "else", covered: elseCount > 0,
		})
	}
	return branches
}

func (i blockIndex) loopBranch(relative string, body *ast.BlockStmt) (branch, bool) {
	count, found := i.bodyEntry(body)
	if !found {
		// An empty loop body has no observable execution evidence.
		return branch{}, false
	}
	return branch{
		file:    relative,
		line:    i.position(body.Lbrace).line,
		kind:    "loop",
		label:   "body",
		covered: count > 0,
	}, true
}

func (i blockIndex) clauseBranches(relative string, body *ast.BlockStmt) []branch {
	var branches []branch
	if body == nil {
		return branches
	}
	clauses := make([]*ast.CaseClause, 0, len(body.List))
	for _, item := range body.List {
		if clause, ok := item.(*ast.CaseClause); ok {
			clauses = append(clauses, clause)
		}
	}
	for index, clause := range clauses {
		next := i.position(body.Rbrace)
		if index+1 < len(clauses) {
			next = i.position(clauses[index+1].Pos())
		}
		covered := i.clauseCovered(clause, next)
		label := "case"
		if clause.List == nil {
			label = "default"
		}
		branches = append(branches, branch{
			file: relative, line: i.position(clause.Pos()).line,
			kind: "switch", label: label, covered: covered,
		})
	}
	return branches
}

func (i blockIndex) commBranches(relative string, body *ast.BlockStmt) []branch {
	var branches []branch
	if body == nil {
		return branches
	}
	clauses := make([]*ast.CommClause, 0, len(body.List))
	for _, item := range body.List {
		if clause, ok := item.(*ast.CommClause); ok {
			clauses = append(clauses, clause)
		}
	}
	for index, clause := range clauses {
		next := i.position(body.Rbrace)
		if index+1 < len(clauses) {
			next = i.position(clauses[index+1].Pos())
		}
		covered := i.commClauseCovered(clause, next)
		label := "case"
		if clause.Comm == nil {
			label = "default"
		}
		branches = append(branches, branch{
			file: relative, line: i.position(clause.Pos()).line,
			kind: "select", label: label, covered: covered,
		})
	}
	return branches
}

// clauseCovered measures a switch clause. A non-empty body is covered when one
// of its basic blocks executed; an empty clause is covered by the zero-length
// block the instrumenter emits at the colon.
func (i blockIndex) clauseCovered(clause *ast.CaseClause, next position) bool {
	if len(clause.Body) > 0 {
		low := i.position(clause.Body[0].Pos())
		high := i.position(clause.Body[len(clause.Body)-1].End())
		return i.spanEntry(low, high)
	}
	colon := i.position(clause.Colon)
	return i.emptyClauseCovered(colon, next)
}

func (i blockIndex) commClauseCovered(clause *ast.CommClause, next position) bool {
	if len(clause.Body) > 0 {
		low := i.position(clause.Body[0].Pos())
		high := i.position(clause.Body[len(clause.Body)-1].End())
		return i.spanEntry(low, high)
	}
	colon := i.position(clause.Colon)
	return i.emptyClauseCovered(colon, next)
}

func (i blockIndex) emptyClauseCovered(colon, next position) bool {
	for _, item := range i.blocks {
		if item.count == 0 {
			continue
		}
		if !colon.lessEqual(item.start) || !item.start.less(next) {
			continue
		}
		// The zero-length marker sits at the colon or immediately after it; a
		// later block belongs to the next clause or to a case expression.
		if item.start.line == colon.line && item.start.col <= colon.col+1 {
			return true
		}
	}
	return false
}
