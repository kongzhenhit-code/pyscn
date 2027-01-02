package parser

import (
	"bytes"
	"context"
	"testing"
)

func TestTemplateStringSyntax(t *testing.T) {
	p := New()
	for _, text := range []string{
		`t""`, `T"plain"`, `TR'{name}'`, `rT"""{value = }"""`,
		`t"{a}" t"{b}"`, `t"{t'{v}'}"`, `f"{t'{v}'}"`,
		`t"{{literal}} {a if ok else b!r:>{width}}"`,
		"t'''{\n  x + 1 # comment\n}'''",
		"t\"a\" \\\n t'b'",
	} {
		t.Run(text, func(t *testing.T) {
			result, err := p.Parse(context.Background(), []byte("value = "+text+"\n"))
			if err != nil {
				t.Fatal(err)
			}
			if got := result.AST.FindByType(NodeTemplateStr); len(got) == 0 || !got[0].IsExpression() {
				t.Fatalf("missing template expression in %q", text)
			}
		})
	}
}

func TestTemplateOriginalSourceAndExpressions(t *testing.T) {
	const text = `# t"ignored"
note = "t'also ignored'"
def render(value, ok, other, width):
    return (t"汉字 {value if ok else other!r:>{width}}" # t'no'
            rt' tail')
`
	src := []byte(text)
	p := New()
	result, err := p.Parse(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	if string(src) != text || !bytes.Equal(result.SourceCode, src) || result.RootNode.Content(src) != text {
		t.Fatal("source changed")
	}
	for kind, want := range map[NodeType]int{NodeTemplateStr: 1, NodeInterpolation: 1, NodeIfExp: 1, NodeJoinedStr: 0, NodeFormattedValue: 0} {
		if got := len(result.AST.FindByType(kind)); got != want {
			t.Errorf("%s count = %d, want %d", kind, got, want)
		}
	}
	for _, name := range []string{"value", "other", "ok", "width"} {
		if got := result.AST.Find(func(n *Node) bool { return n.Type == NodeName && n.Name == name && n.Location.StartLine == 4 }); len(got) != 1 {
			t.Errorf("expected %s once on line 4, got %d", name, len(got))
		}
	}
	starts := p.FindNodes(result.RootNode, "string_start")
	if len(starts) != 3 || starts[1].Content(src) != `t"` || starts[2].Content(src) != "rt'" {
		t.Fatal("wrong prefix or source range")
	}
}

func TestRejectMalformedTemplateStrings(t *testing.T) {
	p := New()
	for _, text := range []string{
		`t"{"`, `t"}"`, `t"{}"`, `t"{x!z}"`, `tt"{x}"`, `bt"{x}"`,
		`tf"a"`, `ft"a"`, `t "a"`, `rt "a"`, `other_t"a"`,
		`t"{x}" "end"`, `'start' t'a'`, `T'x' r'tail'`, `t"a" b"b"`, `f"a" t"b"`,
		`t"a" t"b" f"c"`, "t'a'\nraise Error, other", "t'{x}'\nif : pass",
	} {
		if _, err := p.Parse(context.Background(), []byte("v = "+text+"\n")); err == nil {
			t.Errorf("accepted %q", text)
		}
	}
}

func TestTemplateBoundaries(t *testing.T) {
	p := New()
	for _, src := range []string{
		`t"{(lambda x:x)}"`, `t"\x20\u00E9\U0010ffff"`, `T"\\xzz"`, `rt"\xzz"`, `Tr"\uZZZZ"`,
		`t"{x:\u3000>{width}}"`, `T"{x:{w:\x20}}"`, `t"{x:>{w}\U0001F600}"`,
		`t"{x:\\x2}"`, `rt"{x:\x2}"`, `Tr"{x:{w:\u0}}"`, `t"{x:{r'\x2'}}"`,
		`del table[t"{key}"]`, `del t"{key}".value`, `x = not"quoted" and t"yes"`,
		"match x:\n    case 'name' if t'ok': pass", "match t'x':\n    case 'name': pass",
		`f"{x!a}" "suffix"`, `b"left" br"right"`, `t"one"t"two"`,
	} {
		if _, err := p.Parse(context.Background(), []byte(src+"\n")); err != nil {
			t.Errorf("rejected %q: %v", src, err)
		}
	}
	for _, src := range []string{
		`del t"abc"`, `del item,(t"a" t"b")`, `del [t"abc"]`,
		"match x:\n    case t'hi': pass", "match x:\n    case A(k=t'hi'): pass",
		"match x:\n    case {t'key': value}: pass", "match x:\n    case 'text' | t'hi': pass",
		`t"\xzz"`, `t"\u123"`, `t"\U00110000"`, `t"{lambda x: x}"`,
		`t"{x:\x2}"`, `T"{x:\u12{w}22}"`, `t"{x:>{width}\U00110000}"`,
		`t"{x:{width:\x2}}"`, `t"{x:{w}\uZZZZ{p}}"`,
		`t"{x:>{w!z}}"`, `f"{x!z}"`, `b"abc" "def"`,
	} {
		if _, err := p.Parse(context.Background(), []byte(src+"\n")); err == nil {
			t.Errorf("accepted %q", src)
		}
	}
}

func TestTemplateFormatNewlines(t *testing.T) {
	p := New()
	for _, prefix := range []string{"t", "rt", "Tr"} {
		for _, lines := range []string{"\n", "\r\n"} {
			for _, source := range []string{
				"'{x:" + lines + ">8}'",
				"'{x:\\\\" + lines + ">8}'",
				"'{x:{w:" + lines + "}}'",
			} {
				if _, err := p.Parse(context.Background(), []byte(prefix+source+"\n")); err == nil {
					t.Errorf("accepted %q", prefix+source)
				}
			}
			for _, source := range []string{
				"'{x:\\" + lines + ">8}'",
				"'{x:{" + lines + "w}}'",
				"'''{x:" + lines + ">8}'''",
			} {
				if _, err := p.Parse(context.Background(), []byte(prefix+source+"\n")); err != nil {
					t.Errorf("rejected %q: %v", prefix+source, err)
				}
			}
		}
	}
}
