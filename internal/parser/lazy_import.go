package parser

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
)

const lazySpace = `(?:[ \t\f]|\\\r?\n)`

var lazyRelativeHead = regexp.MustCompile("^lazy" + lazySpace + "+from" + lazySpace + "*\\." + lazySpace + "*import" + lazySpace + "*$")

// The pinned grammar produces an ERROR containing just the soft keyword
// before an otherwise ordinary import. Only accept this exact recovery shape.
// An escaped newline may separate the tokens, a logical newline may not.
var lazyImportGap = regexp.MustCompile("^" + lazySpace + "+$")

// checkLazyImport only diagnoses a lazy import after recognizing its full
// shape. Malformed statements keep the parser's ordinary syntax diagnostic.
func checkLazyImport(prefix *sitter.Node, source []byte) error {
	if stmt := lazyRelativeStatement(prefix, source); stmt != nil {
		// A continuation can put the recovered "from" below the keyword.
		return checkLazyScope(stmt)
	}
	if prefix.Content(source) != "lazy" || prefix.ChildCount() != 1 || prefix.Child(0).Type() != "identifier" {
		return errSyntax
	}
	stmt := prefix.NextSibling()
	for stmt != nil && stmt.Type() == "line_continuation" {
		stmt = stmt.NextSibling()
	}
	// At the start of a suite the recovery node precedes the block itself.
	if stmt != nil && stmt.Type() == "block" {
		stmt = stmt.Child(0)
	}
	if stmt == nil || stmt.HasError() || !lazyImportGap.Match(source[prefix.EndByte():stmt.StartByte()]) ||
		!validLazyPlacement(prefix, source) || !validLazyEnd(stmt, source) {
		return errSyntax
	}
	switch stmt.Type() {
	case "future_import_statement":
		return fmt.Errorf("line %d: lazy __future__ import is not allowed", prefix.StartPoint().Row+1)
	case "import_statement", "import_from_statement":
		if firstChildOfType(stmt, "wildcard_import") != nil {
			return fmt.Errorf("line %d: lazy wildcard import is not allowed", prefix.StartPoint().Row+1)
		}
		if !validLazyTargets(stmt, source) {
			return errSyntax
		}
		return checkLazyScope(prefix)
	}
	return errSyntax
}

func checkLazyScope(start *sitter.Node) error {
	for scope := start.Parent(); scope != nil; scope = scope.Parent() {
		var where string
		switch scope.Type() {
		case "function_definition":
			where = "a function"
		case "class_definition":
			where = "a class"
		case "try_statement":
			where = "a try statement"
		default:
			continue
		}
		return fmt.Errorf("line %d: lazy import inside %s is not allowed", start.StartPoint().Row+1, where)
	}
	return nil
}

// In a block the parser may put the first lazy prefix outside the
// block itself. Subsequent statements must align with that prefix.
func validLazyPlacement(prefix *sitter.Node, source []byte) bool {
	prev := beforeImport(prefix)
	if prev != nil && prev.Type() == ";" && (prev.EndPoint().Row == prefix.StartPoint().Row || lazyImportGap.Match(source[prev.EndByte():prefix.StartByte()])) {
		return true
	}
	parent := prefix.Parent()
	if parent.Type() != "module" && parent.Type() != "block" {
		return true
	}
	for prev != nil && prev.Type() == "comment" {
		prev = prev.PrevSibling()
	}
	if prev != nil && prev.NamedChildCount() > 0 {
		last := prev.NamedChild(int(prev.NamedChildCount()) - 1)
		if last.Type() == "block" && last.NamedChildCount() == 0 {
			return false
		}
	}
	return prefix.StartPoint().Column == suiteColumn(parent)
}

// A missing newline may be invisible to Child(). Require a separator or
// a new logical line at the same indentation as this suite.
func validLazyEnd(stmt *sitter.Node, source []byte) bool {
	next := stmt.NextSibling()
	line := stmt.EndPoint().Row
	for next != nil && next.Type() == "line_continuation" {
		line = next.EndPoint().Row
		next = next.NextSibling()
	}
	if next != nil && next.Type() == ";" {
		return true
	}
	if next != nil && next.Type() != "comment" && next.StartPoint().Row == line {
		return false
	}
	// A dedent after the last import can end several nested suites. The
	// next statement must still align with the suite it was assigned to.
	for {
		for next != nil && next.Type() == "comment" {
			next = next.NextSibling()
		}
		suite := stmt.Parent()
		if next != nil {
			// A form feed at the start of a physical line resets indentation.
			col := next.StartPoint().Column
			indent := source[next.StartByte()-col:next.StartByte()]
			if reset := bytes.LastIndexByte(indent, '\f'); reset >= 0 {
				col -= uint32(reset+1)
			}
			return col == suiteColumn(suite)
		}
		if suite.Type() != "block" {
			return true
		}
		stmt = suite.Parent()
		if stmt.Parent().Type() != "module" && stmt.Parent().Type() != "block" {
			return true
		}
		next = stmt.NextSibling()
	}
}

func suiteColumn(parent *sitter.Node) uint32 {
	if parent.Type() == "module" {
		return 0
	}
	start := parent.StartPoint()
	if before := beforeImport(parent); before != nil && before.IsError() {
		start = before.StartPoint()
	}
	return start.Column
}

func beforeImport(node *sitter.Node) *sitter.Node {
	prev := node.PrevSibling()
	for prev != nil && prev.Type() == "line_continuation" {
		prev = prev.PrevSibling()
	}
	return prev
}

func validLazyTargets(stmt *sitter.Node, source []byte) bool {
	if stmt.Child(int(stmt.ChildCount())-1).Type() == "," {
		return false
	}
	for i := 0; i < int(stmt.ChildCount()); i++ {
		child := stmt.Child(i)
		if !validImportNames(child, source) {
			return false
		}
		if stmt.FieldNameForChild(i) != "name" || child.Type() == "line_continuation" || child.Type() == "comment" {
			continue
		}
		name, bound := child, child.NamedChild(0)
		if child.Type() == "aliased_import" {
			name = child.ChildByFieldName("name")
			bound = child.ChildByFieldName("alias")
		}
		if name == nil || bound == nil || bound.Content(source) == "__debug__" {
			return false
		}
		if stmt.Type() == "import_from_statement" && firstChildOfType(name, ".") != nil {
			return false
		}
	}
	return true
}

// The grammar treats reserved words as identifiers in dotted names.
func validImportNames(n *sitter.Node, source []byte) bool {
	if n.Type() == "identifier" {
		switch n.Content(source) {
		case "False", "None", "True", "and", "as", "assert", "async", "await", "break",
			"class", "continue", "def", "del", "elif", "else", "except", "finally",
			"for", "from", "global", "if", "import", "in", "is", "lambda", "nonlocal",
			"not", "or", "pass", "raise", "return", "try", "while", "with", "yield":
			return false
		}
	}
	for i := 0; i < int(n.NamedChildCount()); i++ {
		if !validImportNames(n.NamedChild(i), source) {
			return false
		}
	}
	return true
}

// CheckSyntax already validated any adjacent recovery node. Preserve the
// keyword's byte column and line without moving the import's targets.
func (b *ASTBuilder) newImport(stmt *sitter.Node, kind NodeType) *Node {
	node := NewNode(kind)
	node.Location = b.getLocation(stmt)
	prev := beforeImport(stmt)
	if prev == nil && stmt.Parent().Type() == "block" {
		prev = beforeImport(stmt.Parent())
	}
	if prev != nil && prev.IsError() && prev.Content(b.source) == "lazy" {
		node.IsLazy = true
		node.Location.StartLine = int(prev.StartPoint().Row) + 1
		node.Location.StartCol = int(prev.StartPoint().Column)
	}
	return node
}

// A dotted_name spans the original separators as well as its identifiers.
// Ignore whitespace and explicit continuations for dependency resolution.
func normalizeLazyNames(node *Node) *Node {
	if !node.IsLazy {
		return node
	}
	compact := func(name string) string {
		return strings.Map(func(r rune) rune {
			switch r {
			case ' ', '\t', '\f', '\n', '\r', '\\':
				return -1
			}
			return r
		}, name)
	}
	node.Module = compact(node.Module)
	for i, name := range node.Names {
		node.Names[i] = compact(name)
	}
	for _, alias := range node.Children {
		alias.Name = compact(alias.Name)
	}
	return node
}

// At the end of a suite the pinned grammar can recover "lazy from . import
// (name)" as a call, with the single error "from" inside its attribute.
// Only that error can be ignored. The entire statement must be an import.
func lazyRelativeStatement(n *sitter.Node, source []byte) *sitter.Node {
	if n.Content(source) != "from" || n.ChildCount() != 1 || n.Child(0).Type() != "identifier" {
		return nil
	}
	attr := n.Parent()
	if attr == nil || attr.Type() != "attribute" {
		return nil
	}
	call := attr.Parent()
	if call == nil || call.Type() != "call" {
		return nil
	}
	stmt := call.Parent()
	if stmt == nil || stmt.Type() != "expression_statement" || NewASTBuilder(source).lazyRelativeCall(stmt) == nil {
		return nil
	}
	return stmt
}

// Use the original argument nodes for locations. Accept only names and
// simple name-as-name pairs, never general Python call arguments.
func (b *ASTBuilder) lazyRelativeCall(stmt *sitter.Node) *Node {
	if stmt.ChildCount() != 1 || stmt.Child(0).Type() != "call" {
		return nil
	}
	args := stmt.Child(0).ChildByFieldName("arguments")
	if args == nil || args.Type() != "argument_list" || args.HasError() ||
		!lazyRelativeHead.Match(b.source[stmt.StartByte():args.StartByte()]) ||
		!validLazyPlacement(stmt, b.source) || !validLazyEnd(stmt, b.source) {
		return nil
	}
	node := NewNode(NodeImportFrom)
	node.Location = b.getLocation(stmt)
	node.IsLazy = true
	node.Level = 1
	for i := 0; i < int(args.NamedChildCount()); i++ {
		arg := args.NamedChild(i)
		if b.isTrivia(arg) {
			continue
		}
		name, bound := arg, arg
		if arg.Type() == "as_pattern" {
			name = arg.Child(0)
			alias := arg.ChildByFieldName("alias")
			if alias == nil || alias.NamedChildCount() != 1 {
				return nil
			}
			bound = alias.NamedChild(0)
		}
		if name.Type() != "identifier" || bound.Type() != "identifier" ||
			!validImportNames(name, b.source) || !validImportNames(bound, b.source) || bound.Content(b.source) == "__debug__" {
			return nil
		}
		node.Names = append(node.Names, name.Content(b.source))
		if arg.Type() == "as_pattern" {
			target := NewNode(NodeAlias)
			target.Location = b.getLocation(arg)
			target.Name = name.Content(b.source)
			target.Value = bound.Content(b.source)
			node.AddChild(target)
		}
	}
	if len(node.Names) == 0 {
		return nil
	}
	return node
}
