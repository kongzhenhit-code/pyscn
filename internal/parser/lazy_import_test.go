package parser

import (
	"bytes"
	"context"
	"reflect"
	"testing"
)

func TestExplicitLazyImports(t *testing.T) {
	src := []byte("lazy import pkg.net as api, os\r\nif ready:\r\n    lazy from ..data import (\r\n        load as fetch,\r\n        dump,\r\n    )\r\nlazy \\\n    import lazy as lazy\n")
	p := New()
	original := bytes.Clone(src)
	r, err := p.Parse(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Tree.Close()
	if !bytes.Equal(src, original) || !bytes.Equal(r.SourceCode, original) || r.RootNode.Content(src) != string(original) {
		t.Fatal("source changed")
	}
	if len(r.AST.Body) != 3 {
		t.Fatalf("unexpected statements: %d", len(r.AST.Body))
	}
	plain := r.AST.Body[0]
	if plain.Type != NodeImport || !plain.IsLazy || !reflect.DeepEqual(plain.Names, []string{"pkg.net", "os"}) || plain.Location.StartCol != 0 || plain.Location.StartLine != 1 {
		t.Fatalf("plain: %+v", plain)
	}
	if len(plain.Children) != 1 || plain.Children[0].Name != "pkg.net" || plain.Children[0].Value != "api" || plain.Children[0].Location.StartCol != 12 {
		t.Fatalf("bad alias: %+v", plain.Children)
	}
	from := r.AST.FindByType(NodeImportFrom)
	if len(from) != 1 || len(from[0].Children) != 1 || !from[0].IsLazy || from[0].Level != 2 || from[0].Module != "data" || !reflect.DeepEqual(from[0].Names, []string{"load", "dump"}) || from[0].Children[0].Value != "fetch" {
		t.Fatalf("from: %+v", from)
	}
	if loc := from[0].Location; loc.StartLine != 3 || loc.StartCol != 4 || loc.EndLine != 6 || loc.EndCol != 5 {
		t.Fatalf("location: %+v", loc)
	}
	last := r.AST.Body[2]
	if !last.IsLazy || last.Location.StartLine != 7 || last.Location.EndLine != 8 || !last.Copy().IsLazy || !CloneNode(last).IsLazy {
		t.Fatalf("continued: %+v", last)
	}
}

func TestLazyImportContexts(t *testing.T) {
	p := New()
	for _, src := range []string{
		"lazy\timport a # text", "if ready: lazy import x", "ok=True; lazy from . import item",
		"if ready:\n    import b\n    lazy import x\n    import c", "for item in data: lazy import x",
		"lazy import lazy as lazy", "lazy from .__future__ import value",
		"if ready:\n    # before\n    lazy import a # after\n    # note\n    import b",
		"lazy from x import (\n    item as unit, # trailing comma\n    value,\n)",
		"import a; \\\n    lazy import b", "lazy import a;", "lazy import a # lazy import b",
		"from __future__ import annotations\nlazy import a", "lazy import x\\\n, y",
		"lazy from . import a, b", "if enabled:\n    # leading comment\n    lazy import x",
	} {
		r, err := p.Parse(context.Background(), []byte(src+"\n"))
		if err != nil {
			t.Errorf("rejected %q: %v", src, err)
			continue
		}
		if got := r.AST.Find(func(n *Node) bool { return n.IsLazy }); len(got) != 1 {
			t.Errorf("missing or duplicate lazy flag in %q", src)
		}
		r.Tree.Close()
	}
	src := []byte("lazy = 1\n# lazy import fake\nnote = '''doc\nlazy import fake\n'''\nlazy\nimport math\nlazy # ordinary name\nimport json\nfrom pkg import lazy as lazy\n")
	r, err := p.Parse(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Tree.Close()
	if len(r.AST.FindByType(NodeImport)) != 2 || len(r.AST.FindByType(NodeImportFrom)) != 1 || len(r.AST.Find(func(n *Node) bool { return n.IsLazy })) != 0 {
		t.Fatal("ordinary lazy identifier or literal became an import")
	}
}

func TestRejectInvalidLazyImports(t *testing.T) {
	p := New()
	for _, src := range []string{
		"Lazy import x", "notlazy import x", "lazy importlib", "lazy from pkg import ()",
		"lazy import a;; lazy import b", "lazy import ;", "lazy import x import y", "lazy from p import fun()",
		"if ok:\nlazy import x", "if ok:\n    # empty suite\nlazy import x", "lazy import x\n    import y",
		"return lazy from a import b", "global lazy import sub", "lazy import x\nfrom __future__ import annotations",
		"lazy import x \\\n import y", "if True:\n    pass\n        lazy import x",
		"def f(): lazy import x", "async def f(): lazy import x", "class C: lazy import x",
		"try: lazy import x\nexcept: pass", "try: pass\nexcept ImportError: lazy import x",
		"try: pass\nexcept: pass\nelse: lazy import x", "try: pass\nfinally: lazy import x",
		"lazy from __future__ import annotations", "lazy from pkg import *", "lazy from pkg import x.y",
		"lazy import x,", "lazy from pkg import a,", "lazy import x as if", "lazy import try",
		"lazy import x as __debug__", "lazy import", "lazy from math import", "lazy lazy import a",
		"x = lazy import a", "late import x", "lazy import x\nif ? broken", "lazy import mod as",
		"  lazy import x", "lazy import os; lazy from foo import *", "lazy from x import y.z as a",
	} {
		if _, err := p.Parse(context.Background(), []byte(src+"\n")); err == nil {
			t.Errorf("accepted %q", src)
		}
	}
}

func TestLazyImportConservativeRecovery(t *testing.T) {
	p := New()
	// Valid in CPython 3.15, but recovered as a call by the pinned grammar.
	// Never invent an import or turn its targets into ordinary variables.
	if _, err := p.Parse(context.Background(), []byte("lazy from . import (a, b)\n")); err == nil {
		t.Fatal("ambiguous grammar recovery must be reported")
	}
	r, err := p.Parse(context.Background(), []byte("lazy import pkg . services as svc\n"))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Tree.Close()
	n := r.AST.Body[0]
	if !reflect.DeepEqual(n.Names, []string{"pkg.services"}) || n.Children[0].Name != "pkg.services" || n.Children[0].Value != "svc" {
		t.Fatalf("dotted target: %+v", n)
	}
}
