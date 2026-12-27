package parser

import (
	"bytes"
	"context"
	"regexp"
	"strconv"
	"unicode/utf8"

	sitter "github.com/smacker/go-tree-sitter"
)

// PEP 750 uses the formatted-string grammar with a different prefix. Our
// pinned scanner predates t-strings. Only retry a failed parse, keeping the
// caller's bytes for locations, text, syntax checks and the AST.
var possibleTemplate = regexp.MustCompile(`\b(?:[rR]?[tT]|[tT][rR])['"]`)

// Only the t changes. In rt literals the raw marker precedes it.
func templateOffset(source []byte, start int) int {
	if start < len(source) && (source[start] == 'r' || source[start] == 'R') {
		return start + 1
	}
	return start
}

func isTemplate(n *sitter.Node, source []byte) bool {
	pos := templateOffset(source, int(n.StartByte()))
	return pos < int(n.EndByte()) && (source[pos] == 't' || source[pos] == 'T')
}

func (p *Parser) parseTree(ctx context.Context, source []byte) (*sitter.Tree, error) {
	tree, err := p.parser.ParseCtx(ctx, nil, source)
	if err != nil || !tree.RootNode().HasError() {
		return tree, err
	}
	hits := possibleTemplate.FindAllIndex(source, -1)
	if len(hits) == 0 {
		return tree, nil
	}

	// A lexical probe can also hit text inside a comment or a literal.
	// Retain only offsets that the grammar recognizes as prefix tokens.
	masked := bytes.Clone(source)
	for _, hit := range hits {
		masked[templateOffset(source, hit[0])] = 'f'
	}
	probe, err := p.parser.ParseCtx(ctx, nil, masked)
	if err != nil {
		tree.Close()
		return nil, err
	}
	copy(masked, source)
	count := 0
	for _, n := range p.FindNodes(probe.RootNode(), "string_start") {
		if !isTemplate(n, source) {
			continue
		}
		masked[templateOffset(source, int(n.StartByte()))] = 'f'
		count++
	}
	if count == 0 {
		probe.Close()
		return tree, nil
	}
	tree.Close()
	if count == len(hits) {
		return probe, nil
	}
	probe.Close()
	return p.parser.ParseCtx(ctx, nil, masked)
}

func invalidStringGroup(n *sitter.Node, source []byte) string {
	var template, plain, binary bool
	for i := 0; i < int(n.NamedChildCount()); i++ {
		child := n.NamedChild(i)
		if child.Type() != "string" {
			continue
		}
		if isTemplate(child, source) {
			template = true
			continue
		}
		token := child.Child(0)
		if token != nil && bytes.ContainsAny(source[token.StartByte():token.EndByte()], "bB") {
			binary = true
		} else {
			plain = true
		}
	}
	if template && (plain || binary) {
		return "a template concatenated with a non-template literal"
	}
	if plain && binary {
		return "bytes concatenated with a text literal"
	}
	return ""
}

// A template can occur in a match subject or a guard, but cannot itself
// be a literal pattern or a deletion target. Stop at a real expression:
// deleting table[t"key"] deletes a subscript, not the template.
func invalidTemplate(n *sitter.Node, source []byte) string {
	for parent := n.Parent(); parent != nil; parent = parent.Parent() {
		switch parent.Type() {
		case "case_pattern", "dict_pattern", "keyword_pattern", "union_pattern":
			return "a template literal in a match pattern"
		case "delete_statement":
			return "a template literal as a deletion target"
		case "concatenated_string", "parenthesized_expression", "expression_list", "list", "tuple":
			continue
		}
		break
	}
	start := n.Child(0)
	if start == nil {
		return ""
	}
	prefix := source[start.StartByte():start.EndByte()]
	mode := templateMode{
		raw:    bytes.ContainsAny(prefix, "rR"),
		triple: len(prefix) >= 4, // t or rt/tr followed by one or three quotes
	}
	for i := 0; i < int(n.NamedChildCount()); i++ {
		part := n.NamedChild(i)
		if part.Type() == "string_content" && !mode.raw && invalidNumericEscape(part.Content(source)) {
			return "an invalid numeric escape in a template literal"
		}
		if part.Type() == "interpolation" && mode.invalidFormat(part, source) {
			return "an invalid escape or newline in a template format specifier"
		}
	}
	return ""
}

type templateMode struct {
	raw, triple bool
}

// Format specifier text lives between replacement fields, without its own
// string_content nodes. Skip each expression but check its nested specifier.
func (m templateMode) invalidFormat(field *sitter.Node, source []byte) bool {
	spec := field.ChildByFieldName("format_specifier")
	if spec == nil {
		return false
	}
	cursor := spec.StartByte()
	for i := 0; i < int(spec.NamedChildCount()); i++ {
		child := spec.NamedChild(i)
		if child.Type() != "format_expression" {
			continue
		}
		if m.invalidText(source[cursor:child.StartByte()]) || m.invalidFormat(child, source) {
			return true
		}
		cursor = child.EndByte()
	}
	// The parser can leave trailing whitespace outside the specifier node.
	end := spec.EndByte()
	if close := field.EndByte(); close > end && source[close-1] == '}' {
		end = close - 1
	}
	return m.invalidText(source[cursor:end])
}

func (m templateMode) invalidText(text []byte) bool {
	if !m.raw && invalidNumericEscape(string(text)) {
		return true
	}
	if m.triple {
		return false
	}
	// Only an odd run of backslashes continues a single-quoted literal
	// across a physical line break, including in a raw template.
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '\r', '\n':
			return true
		case '\\':
			i++
			if i+1 < len(text) && text[i] == '\r' && text[i+1] == '\n' {
				i++
			}
		}
	}
	return false
}

// The legacy scanner treats truncated escapes as ordinary content.
// Skip escaped backslashes and avoid inspecting interpolation expressions.
func invalidNumericEscape(text string) bool {
	for i := 0; i+1 < len(text); i++ {
		if text[i] != '\\' {
			continue
		}
		i++
		var width int
		switch text[i] {
		case 'x':
			width = 2
		case 'u':
			width = 4
		case 'U':
			width = 8
		default:
			continue
		}
		if i+width >= len(text) {
			return true
		}
		value, err := strconv.ParseUint(text[i+1:i+1+width], 16, 32)
		if err != nil || value > utf8.MaxRune {
			return true
		}
		i += width
	}
	return false
}
