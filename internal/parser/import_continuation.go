package parser

import (
	"bytes"
	"context"
	"regexp"

	sitter "github.com/smacker/go-tree-sitter"
)

// Only scan to the closing import parenthesis. Comments can contain ")".
// The ordinary syntax and import checks still validate every target.
var importAliasTail = regexp.MustCompile(`^(?:[ \t\f\r\n,\pL\pN\pM_]|#[^\n]*\n)*\)`)

func splitImportAs(n *sitter.Node, src []byte) *sitter.Node {
	// After another split import the second error can be confined to
	// "as alias" inside the still-recognizable from statement.
	if n.ChildCount() == 2 && n.Child(0).Type() == "as" && n.Child(1).Type() == "identifier" {
		stmt := n.Parent()
		if stmt.Type() == "import_from_statement" && firstChildOfType(stmt, "(") != nil {
			prev := beforeImport(stmt)
			if prev != nil && prev.IsError() && prev.ChildCount() > 0 && prev.Child(int(prev.ChildCount())-1).Content(src) == "lazy" {
				return n.Child(0)
			}
		}
	}

	if n.ChildCount() < 7 || n.Child(0).Type() != "identifier" || n.Child(0).Content(src) != "lazy" ||
		n.Child(1).Type() != "from" || n.Child(int(n.ChildCount())-1).Type() != "as" ||
		firstChildOfType(n, "import") == nil || firstChildOfType(n, "(") == nil {
		return nil
	}
	return n.Child(int(n.ChildCount()) - 1)
}

// The bundled scanner may emit a DEDENT after "as" inside an import list,
// leaving one ERROR ending at "as" and a second for the alias. Retry once,
// only on this shape. An implicit continuation inside parentheses separates
// tokens like a space regardless of the next physical line's indentation.
func (p *Parser) retryImportAlias(ctx context.Context, root *sitter.Node, src []byte) (*sitter.Tree, error) {
	if !bytes.Contains(src, []byte("lazy")) {
		return nil, nil
	}
	var input []byte
	var ranges []sitter.Range
	var part sitter.Range
	for _, problem := range p.FindNodes(root, "ERROR") {
		n := splitImportAs(problem, src)
		if n == nil || n.EndByte() < part.StartByte {
			continue
		}
		tail := importAliasTail.Find(src[n.EndByte():])
		if !bytes.ContainsRune(tail, '\n') {
			continue
		}
		if input == nil {
			input = bytes.Clone(src)
		}
		// Keep the byte offsets and restore the original point at each
		// physical line boundary. A fresh parser isolates the ranges.
		point := n.EndPoint()
		comment := false
		for offset, c := range tail {
			i := n.EndByte() + uint32(offset)
			if c == '#' {
				comment = true
			}
			if comment || c == '\n' || c == '\r' {
				input[i] = ' '
			}
			if c == '\n' {
				comment = false
				point = sitter.Point{Row: point.Row + 1}
				part.EndByte, part.EndPoint = i+1, point
				ranges = append(ranges, part)
				part = sitter.Range{StartByte: i + 1, StartPoint: point}
			}
		}
	}
	if input == nil {
		return nil, nil
	}
	part.EndByte, part.EndPoint = root.EndByte(), root.EndPoint()
	retry := New()
	defer retry.parser.Close()
	retry.parser.SetIncludedRanges(append(ranges, part))
	return retry.parser.ParseCtx(ctx, nil, input)
}
