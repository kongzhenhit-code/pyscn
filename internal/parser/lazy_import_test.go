package parser

import (
	"bytes"
	"context"
	"reflect"
	"strings"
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

func TestLazyRelativeImportAtEndOfSuite(t *testing.T) {
	p := New()
	for _, source := range []string{
		"lazy from . import (abc)",
		"lazy from . import (x, # comment\n y)",
		"lazy from . import (x as y, # comment\n a)",
		"lazy from . import (\n x  # comment\n )",
		"if ready: lazy from . import (a, b)",
		"if ready:\n    lazy from . import (x as y,)",
		"flag = True; lazy from . import (name)",
		"lazy from . import (x \\\n as y,)",
	} {
		t.Run(source, func(t *testing.T) {
			r, err := p.Parse(t.Context(), []byte(source+"\n"))
			if err != nil {
				t.Fatal(err)
			}
			defer r.Tree.Close()
			imports := r.AST.FindByType(NodeImportFrom)
			if len(imports) != 1 || !imports[0].IsLazy || imports[0].Level != 1 || imports[0].Module != "" || len(imports[0].Names) == 0 || len(r.AST.FindByType(NodeCall)) != 0 {
				t.Fatalf("expected a single lazy relative import, got %+v", imports)
			}
		})
	}
}

func TestLazyRelativeImportPositions(t *testing.T) {
	src := []byte("ok = 1; lazy from . import (a as b, # text\r\n  c as d, e,)\r\n")
	original := bytes.Clone(src)
	r, err := New().Parse(t.Context(), src)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Tree.Close()
	if !bytes.Equal(src, original) || !bytes.Equal(r.SourceCode, original) || r.RootNode.Content(src) != string(original) {
		t.Fatal("source changed")
	}
	imports := r.AST.FindByType(NodeImportFrom)
	if len(imports) != 1 || len(r.AST.FindByType(NodeAssign)) != 1 {
		t.Fatal("statement boundaries changed")
	}
	imp := imports[0]
	if !reflect.DeepEqual(imp.Names, []string{"a", "c", "e"}) || len(imp.Children) != 2 ||
		imp.Location != (Location{StartLine: 1, StartCol: 8, EndLine: 2, EndCol: 13}) {
		t.Fatalf("wrong targets or position: %+v", imp)
	}
	for i, loc := range []Location{{StartLine: 1, StartCol: 28, EndLine: 1, EndCol: 34}, {StartLine: 2, StartCol: 2, EndLine: 2, EndCol: 8}} {
		child := imp.Children[i]
		if child.Type != NodeAlias || child.Parent != imp || child.Location != loc || child.Name != imp.Names[i] || child.Value != []string{"b", "d"}[i] {
			t.Errorf("bad alias %d: %+v", i, child)
		}
	}
}

func TestRejectLazyRelativeCallLookalikes(t *testing.T) {
	p := New()
	for _, src := range []string{
		"lazy from . import ()", "lazy from . import (x.y)", "lazy from . import (a as (b))",
		"lazy from . import (a + b)", "lazy from . import (*parts)", "lazy from . import (a=1)",
		"lazy from . import (a as b as c)", "lazy from . import (a as __debug__)", "lazy from . import (class)",
		"lazy from . import (a, b)(c)", "z = lazy from . import (a)", "lazy from . import (a),",
		"def f(): lazy from . import (a)", "class C: lazy from . import (a)",
		"try: pass\nexcept: lazy from . import (a)", "notlazy from . import (a)",
		"lazy from . import (a,, b)", "  lazy from . import (a)", "if ok:\nlazy from . import (a)",
	} {
		if r, err := p.Parse(t.Context(), []byte(src+"\n")); err == nil {
			r.Tree.Close()
			t.Errorf("accepted %q", src)
		}
	}
}

func TestLazyImportDottedName(t *testing.T) {
	p := New()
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

func TestImportStatementSeparators(t *testing.T) {
	p := New()
	for _, src := range []string{
		"lazy # ordinary expression\n import pkg",
		"lazy # ordinary expression\n\tfrom pkg import item",
		"return lazy \\\n  from . import (a)",
		"x = lazy \\\n  import sys",
		"x = 1 \\\r\n  \\\r\n  import math",
	} {
		if r, err := p.Parse(t.Context(), []byte(src+"\n")); err == nil {
			r.Tree.Close()
			t.Errorf("accepted %q", src)
		}
	}
	for _, src := range []string{
		"lazy # ordinary expression\nimport pkg", "x = 1; \\\n    import math",
		"x=1\n\\\n   import math", "x=1\\\n\nimport math", "if ok:\n    # c\n    import math",
		"lazy \\\n  from . import (a)", "from x import a; \\\n   lazy import math",
		"x=1\n\fimport math",
	} {
		r, err := p.Parse(t.Context(), []byte(src+"\n"))
		if err != nil {
			t.Errorf("rejected %q: %v", src, err)
			continue
		}
		r.Tree.Close()
	}
}

func TestLazyImportDiagnostics(t *testing.T) {
	p := New()
	for _, tc := range []struct {
		source, want string
	}{
		{"def compute():\n    lazy import math", "line 2: lazy import inside a function"},
		{"async def compute():\n    lazy from . import (value)", "line 2: lazy import inside a function"},
		{"async def compute():\n    lazy \\\n        from . import (value)", "line 2: lazy import inside a function"},
		{"class Cart:\n    if enabled:\n        lazy import totals", "line 3: lazy import inside a class"},
		{"try:\n    pass\nexcept ImportError:\n    lazy import fallback", "line 4: lazy import inside a try statement"},
		{"try: pass\nfinally: lazy from . import (notify)", "line 2: lazy import inside a try statement"},
		{"# first\nlazy from reports import *", "line 2: lazy wildcard import"},
		{"lazy from __future__ import annotations", "line 1: lazy __future__ import"},
		{"lazy import math\nfrom __future__ import annotations", "line 2: __future__ import after a lazy import"},
		{"lazy lazy import math", "syntax errors found in source code"},
		{"x = lazy import math", "syntax errors found in source code"},
		{"def f(): lazy from . import (call())", "syntax errors found in source code"},
	} {
		t.Run(tc.source, func(t *testing.T) {
			_, err := p.Parse(t.Context(), []byte(tc.source+"\n"))
			if err == nil || !strings.HasPrefix(err.Error(), tc.want) {
				t.Fatalf("got %v, expected %q", err, tc.want)
			}
		})
	}
}

func TestContinuedLazyImportAlias(t *testing.T) {
	p := New()
	for _, tc := range []struct {
		prefix, stmt, gap string
	}{
		{"if ready:\n    ", "lazy from . import ", "\n "},
		{"for i in seq:\n    ", "lazy from . import ", "\n "},
		{"if ready:\n    x=1\n    ", "lazy from . import ", "\n "},
		{"if ready:\n    ", "lazy from .pkg import ", "\r\n"},
		{"if ready:\n    ", "lazy from pkg import ", " # note\n "},
	} {
		src := []byte(tc.prefix + tc.stmt + "(a as z, b as" + tc.gap + "y)\n")
		original := bytes.Clone(src)
		r, err := p.Parse(t.Context(), src)
		if err != nil {
			t.Errorf("rejected %q: %v", src, err)
			continue
		}
		defer r.Tree.Close()
		if !bytes.Equal(src, original) || r.RootNode.Content(src) != string(original) {
			t.Fatal("source changed")
		}
		imports := r.AST.FindByType(NodeImportFrom)
		if len(imports) != 1 || !imports[0].IsLazy || !reflect.DeepEqual(imports[0].Names, []string{"a", "b"}) || len(imports[0].Children) != 2 {
			t.Fatalf("bad import in %q: %+v", src, imports)
		}
		last := imports[0].Children[1]
		line := bytes.Count(src, []byte("\n"))
		column := len(tc.gap) - strings.LastIndex(tc.gap, "\n")
		if last.Name != "b" || last.Value != "y" || last.Location.EndLine != line || last.Location.EndCol != column || imports[0].Location.EndLine != line || imports[0].Location.EndCol != column+1 {
			t.Errorf("bad alias in %q: %+v %+v", src, last, imports[0].Location)
		}
	}
	for _, src := range []string{
		"if ready:\n    lazy from . import (x as\n y.z)",
		"if ready:\n    lazy from . import (x as # note\n __debug__)",
		"if ready:\n    lazy from . import (x as\n for)",
		"if ready:\n    lazy from . import (x as\n y, z as\n )",
		"if ready:\n    lazy from . import (x as\n y)\n  pass",
		"if ready:\n    lazy from . import x as\n y",
		"def f():\n    lazy from . import (x as\n y)",
		"if ready:\n    lazy from . import (x as\n y)\nif ? broken",
	} {
		if r, err := p.Parse(t.Context(), []byte(src+"\n")); err == nil {
			r.Tree.Close()
			t.Errorf("accepted %q", src)
		}
	}
}

func TestContinuedLazyAliasBoundaries(t *testing.T) {
	p := New()
	for _, tc := range []struct {
		src   string
		count int
	}{
		{"if ready:\n    lazy from . import (b as\n y)\n    lazy from . import (c as\n z)\n", 2},
		{"if ready:\n    lazy from . import (b as\n y)\n\fpass\n", 1},
		{"if ready:\n    lazy import x\n\fpass\n", 1},
		{"if ready:\n    lazy from . import (b as\n y)\npass\n", 1},
	} {
		r, err := p.Parse(t.Context(), []byte(tc.src))
		if err != nil {
			t.Errorf("rejected %q: %v", tc.src, err)
			continue
		}
		defer r.Tree.Close()
		if imports := r.AST.Find(func(n *Node) bool { return n.IsLazy }); len(imports) != tc.count {
			t.Errorf("expected %d imports in %q, got %d", tc.count, tc.src, len(imports))
		}
	}
}
