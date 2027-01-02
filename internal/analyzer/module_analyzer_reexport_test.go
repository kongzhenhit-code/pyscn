package analyzer

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCircularDependencyThroughReExport(t *testing.T) {
	dir := t.TempDir()

	// Create package structure:
	// pkg_a/__init__.py: from .module_x import SomeClass
	// pkg_a/module_x.py: from pkg_b.file import OtherClass
	// pkg_b/__init__.py: (empty)
	// pkg_b/file.py: from pkg_a import SomeClass
	//
	// Expected cycle: pkg_a.module_x -> pkg_b.file -> pkg_a.module_x

	// Create directories
	pkgADir := filepath.Join(dir, "pkg_a")
	pkgBDir := filepath.Join(dir, "pkg_b")
	if err := os.MkdirAll(pkgADir, 0o755); err != nil {
		t.Fatalf("failed to create pkg_a directory: %v", err)
	}
	if err := os.MkdirAll(pkgBDir, 0o755); err != nil {
		t.Fatalf("failed to create pkg_b directory: %v", err)
	}

	// pkg_a/__init__.py - re-exports SomeClass from module_x
	pkgAInit := `from .module_x import SomeClass
`
	if err := os.WriteFile(filepath.Join(pkgADir, "__init__.py"), []byte(pkgAInit), 0o644); err != nil {
		t.Fatalf("failed to write pkg_a/__init__.py: %v", err)
	}

	// pkg_a/module_x.py - imports from pkg_b.file
	moduleX := `from pkg_b.file import OtherClass

class SomeClass:
    pass
`
	if err := os.WriteFile(filepath.Join(pkgADir, "module_x.py"), []byte(moduleX), 0o644); err != nil {
		t.Fatalf("failed to write pkg_a/module_x.py: %v", err)
	}

	// pkg_b/__init__.py - empty
	if err := os.WriteFile(filepath.Join(pkgBDir, "__init__.py"), []byte(""), 0o644); err != nil {
		t.Fatalf("failed to write pkg_b/__init__.py: %v", err)
	}

	// pkg_b/file.py - imports SomeClass from pkg_a (should resolve to pkg_a.module_x)
	pkgBFile := `from pkg_a import SomeClass

class OtherClass:
    pass
`
	if err := os.WriteFile(filepath.Join(pkgBDir, "file.py"), []byte(pkgBFile), 0o644); err != nil {
		t.Fatalf("failed to write pkg_b/file.py: %v", err)
	}

	// Analyze the project
	analyzer, err := NewModuleAnalyzer(&ModuleAnalysisOptions{ProjectRoot: dir})
	if err != nil {
		t.Fatalf("failed to create analyzer: %v", err)
	}

	graph, err := analyzer.AnalyzeProject()
	if err != nil {
		t.Fatalf("AnalyzeProject failed: %v", err)
	}

	// Run circular dependency detection
	detector := NewCircularDependencyDetector(graph)
	result := detector.DetectCircularDependencies()

	// We expect to find a circular dependency
	if !result.HasCircularDependencies {
		t.Errorf("expected to detect circular dependency through re-export")
		t.Logf("Graph nodes: %v", getNodeNames(graph))
		t.Logf("Graph edges:")
		for _, edge := range graph.Edges {
			t.Logf("  %s -> %s", edge.From, edge.To)
		}
	}

	// The cycle should involve pkg_a.module_x and pkg_b.file
	foundExpectedCycle := false
	for _, cycle := range result.CircularDependencies {
		moduleXInCycle := false
		pkgBFileInCycle := false
		for _, module := range cycle.Modules {
			if module == "pkg_a.module_x" {
				moduleXInCycle = true
			}
			if module == "pkg_b.file" {
				pkgBFileInCycle = true
			}
		}
		if moduleXInCycle && pkgBFileInCycle {
			foundExpectedCycle = true
			break
		}
	}

	if !foundExpectedCycle {
		t.Errorf("expected cycle to contain pkg_a.module_x and pkg_b.file")
		for _, cycle := range result.CircularDependencies {
			t.Logf("  Cycle: %v", cycle.Modules)
		}
	}
}

func TestNoFalsePositiveForInternalReExports(t *testing.T) {
	dir := t.TempDir()

	// Create package structure with internal re-exports only (no external cycle):
	// pkg_a/__init__.py: from .module_x import SomeClass
	// pkg_a/module_x.py: class SomeClass: pass
	//
	// This should NOT create a cycle (pkg_a -> pkg_a.module_x is internal structure)

	pkgADir := filepath.Join(dir, "pkg_a")
	if err := os.MkdirAll(pkgADir, 0o755); err != nil {
		t.Fatalf("failed to create pkg_a directory: %v", err)
	}

	pkgAInit := `from .module_x import SomeClass
`
	if err := os.WriteFile(filepath.Join(pkgADir, "__init__.py"), []byte(pkgAInit), 0o644); err != nil {
		t.Fatalf("failed to write pkg_a/__init__.py: %v", err)
	}

	moduleX := `class SomeClass:
    pass
`
	if err := os.WriteFile(filepath.Join(pkgADir, "module_x.py"), []byte(moduleX), 0o644); err != nil {
		t.Fatalf("failed to write pkg_a/module_x.py: %v", err)
	}

	analyzer, err := NewModuleAnalyzer(&ModuleAnalysisOptions{ProjectRoot: dir})
	if err != nil {
		t.Fatalf("failed to create analyzer: %v", err)
	}

	graph, err := analyzer.AnalyzeProject()
	if err != nil {
		t.Fatalf("AnalyzeProject failed: %v", err)
	}

	detector := NewCircularDependencyDetector(graph)
	result := detector.DetectCircularDependencies()

	// Should NOT find any circular dependencies
	if result.HasCircularDependencies {
		t.Errorf("unexpected circular dependency detected in internal re-export")
		for _, cycle := range result.CircularDependencies {
			t.Logf("  Cycle: %v", cycle.Modules)
		}
	}
}

func TestReExportResolutionInGraph(t *testing.T) {
	dir := t.TempDir()

	// Create a simple re-export scenario and verify the graph edges
	// pkg_a/__init__.py: from .module_x import SomeClass
	// pkg_a/module_x.py: class SomeClass: pass
	// consumer.py: from pkg_a import SomeClass

	pkgADir := filepath.Join(dir, "pkg_a")
	if err := os.MkdirAll(pkgADir, 0o755); err != nil {
		t.Fatalf("failed to create pkg_a directory: %v", err)
	}

	pkgAInit := `from .module_x import SomeClass
`
	if err := os.WriteFile(filepath.Join(pkgADir, "__init__.py"), []byte(pkgAInit), 0o644); err != nil {
		t.Fatalf("failed to write pkg_a/__init__.py: %v", err)
	}

	moduleX := `class SomeClass:
    pass
`
	if err := os.WriteFile(filepath.Join(pkgADir, "module_x.py"), []byte(moduleX), 0o644); err != nil {
		t.Fatalf("failed to write pkg_a/module_x.py: %v", err)
	}

	consumer := `from pkg_a import SomeClass
`
	if err := os.WriteFile(filepath.Join(dir, "consumer.py"), []byte(consumer), 0o644); err != nil {
		t.Fatalf("failed to write consumer.py: %v", err)
	}

	analyzer, err := NewModuleAnalyzer(&ModuleAnalysisOptions{ProjectRoot: dir})
	if err != nil {
		t.Fatalf("failed to create analyzer: %v", err)
	}

	graph, err := analyzer.AnalyzeProject()
	if err != nil {
		t.Fatalf("AnalyzeProject failed: %v", err)
	}

	// Verify that consumer.py has a dependency on pkg_a.module_x (resolved through re-export)
	consumerNode := graph.GetModule("consumer")
	if consumerNode == nil {
		t.Fatalf("consumer module not found in graph")
	}

	// The dependency should be resolved to pkg_a.module_x, not just pkg_a
	if !consumerNode.Dependencies["pkg_a.module_x"] {
		t.Errorf("expected consumer to depend on pkg_a.module_x (resolved through re-export)")
		t.Logf("Consumer dependencies: %v", consumerNode.Dependencies)
	}
}

func TestRelativePackageImportReExportResolutionInGraph(t *testing.T) {
	dir := t.TempDir()

	pkgADir := filepath.Join(dir, "pkg_a")
	if err := os.MkdirAll(pkgADir, 0o755); err != nil {
		t.Fatalf("failed to create pkg_a directory: %v", err)
	}

	pkgAInit := `from . import module_x
`
	if err := os.WriteFile(filepath.Join(pkgADir, "__init__.py"), []byte(pkgAInit), 0o644); err != nil {
		t.Fatalf("failed to write pkg_a/__init__.py: %v", err)
	}

	moduleX := `class SomeClass:
    pass
`
	if err := os.WriteFile(filepath.Join(pkgADir, "module_x.py"), []byte(moduleX), 0o644); err != nil {
		t.Fatalf("failed to write pkg_a/module_x.py: %v", err)
	}

	consumer := `from pkg_a import module_x
`
	if err := os.WriteFile(filepath.Join(dir, "consumer.py"), []byte(consumer), 0o644); err != nil {
		t.Fatalf("failed to write consumer.py: %v", err)
	}

	analyzer, err := NewModuleAnalyzer(&ModuleAnalysisOptions{ProjectRoot: dir})
	if err != nil {
		t.Fatalf("failed to create analyzer: %v", err)
	}

	graph, err := analyzer.AnalyzeProject()
	if err != nil {
		t.Fatalf("AnalyzeProject failed: %v", err)
	}

	consumerNode := graph.GetModule("consumer")
	if consumerNode == nil {
		t.Fatalf("consumer module not found in graph")
	}
	if !consumerNode.Dependencies["pkg_a.module_x"] {
		t.Errorf("expected consumer to depend on pkg_a.module_x")
		t.Logf("Consumer dependencies: %v", consumerNode.Dependencies)
	}
}

func TestMultipleNamesReExportResolution(t *testing.T) {
	dir := t.TempDir()

	// Create package structure where multiple names come from different modules:
	// pkg_a/__init__.py: from .module_x import ClassA; from .module_y import ClassB
	// pkg_a/module_x.py: class ClassA: pass
	// pkg_a/module_y.py: class ClassB: pass
	// consumer.py: from pkg_a import ClassA, ClassB
	//
	// Expected: consumer should have dependencies on both pkg_a.module_x AND pkg_a.module_y

	pkgADir := filepath.Join(dir, "pkg_a")
	if err := os.MkdirAll(pkgADir, 0o755); err != nil {
		t.Fatalf("failed to create pkg_a directory: %v", err)
	}

	pkgAInit := `from .module_x import ClassA
from .module_y import ClassB
`
	if err := os.WriteFile(filepath.Join(pkgADir, "__init__.py"), []byte(pkgAInit), 0o644); err != nil {
		t.Fatalf("failed to write pkg_a/__init__.py: %v", err)
	}

	if err := os.WriteFile(filepath.Join(pkgADir, "module_x.py"), []byte("class ClassA: pass\n"), 0o644); err != nil {
		t.Fatalf("failed to write module_x.py: %v", err)
	}

	if err := os.WriteFile(filepath.Join(pkgADir, "module_y.py"), []byte("class ClassB: pass\n"), 0o644); err != nil {
		t.Fatalf("failed to write module_y.py: %v", err)
	}

	consumer := `from pkg_a import ClassA, ClassB
`
	if err := os.WriteFile(filepath.Join(dir, "consumer.py"), []byte(consumer), 0o644); err != nil {
		t.Fatalf("failed to write consumer.py: %v", err)
	}

	analyzer, err := NewModuleAnalyzer(&ModuleAnalysisOptions{ProjectRoot: dir})
	if err != nil {
		t.Fatalf("failed to create analyzer: %v", err)
	}

	graph, err := analyzer.AnalyzeProject()
	if err != nil {
		t.Fatalf("AnalyzeProject failed: %v", err)
	}

	consumerNode := graph.GetModule("consumer")
	if consumerNode == nil {
		t.Fatalf("consumer module not found in graph")
	}

	// Should have dependencies on BOTH module_x and module_y
	if !consumerNode.Dependencies["pkg_a.module_x"] {
		t.Errorf("expected consumer to depend on pkg_a.module_x")
	}
	if !consumerNode.Dependencies["pkg_a.module_y"] {
		t.Errorf("expected consumer to depend on pkg_a.module_y")
	}

	t.Logf("Consumer dependencies: %v", consumerNode.Dependencies)
}

func TestPackageReExportTargets(t *testing.T) {
	// A module named "quote" also exists, but the package exports a function
	// with that name. Only a back edge from the actual source forms a cycle.
	for _, tc := range []struct {
		name, consumer, backEdge string
		wantCycle, lazy          bool
	}{
		{"relative", "from .api import quote", "quote", false, false},
		{"absolute", "from shop.api import quote", "quote", false, false},
		{"relative alias", "from .api import quote as price", "prices", true, false},
		{"lazy", "def compute():\n    from .api import quote", "prices", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			shop := filepath.Join(root, "shop")
			api := filepath.Join(shop, "api")
			if err := os.MkdirAll(api, 0o755); err != nil {
				t.Fatal(err)
			}
			sources := map[string]string{
				filepath.Join(shop, "__init__.py"): "",
				filepath.Join(shop, "checkout.py"): tc.consumer + "\n",
				filepath.Join(api, "__init__.py"):  "from .prices import compute as quote\n",
				filepath.Join(api, "quote.py"):     "pass\n",
				filepath.Join(api, "prices.py"):    "def compute(): return 1\n",
			}
			sources[filepath.Join(api, tc.backEdge+".py")] += "import shop.checkout\n"
			modules := parseModuleSources(t, sources)
			analyzer, err := NewModuleAnalyzer(&ModuleAnalysisOptions{ProjectRoot: root})
			if err != nil {
				t.Fatal(err)
			}
			graph, err := analyzer.AnalyzeParsedModules(t.Context(), modules)
			if err != nil {
				t.Fatal(err)
			}
			consumer := graph.GetModule("shop.checkout")
			if len(consumer.Dependencies) != 1 || !consumer.Dependencies["shop.api.prices"] ||
				consumer.LazyDependencies["shop.api.prices"] != tc.lazy {
				t.Errorf("dependencies = %v, lazy = %v", consumer.Dependencies, consumer.LazyDependencies)
			}
			cycles := NewCircularDependencyDetector(graph).DetectCircularDependencies()
			if cycles.HasCircularDependencies != tc.wantCycle {
				t.Errorf("want cycle = %t, got %t", tc.wantCycle, cycles.HasCircularDependencies)
			}
		})
	}
}

func getNodeNames(graph *DependencyGraph) []string {
	var names []string
	for name := range graph.Nodes {
		names = append(names, name)
	}
	return names
}

func TestReExportKeepsPackageWhenSourceIsOutsideSnapshot(t *testing.T) {
	root := t.TempDir()
	shop := filepath.Join(root, "shop")
	api := filepath.Join(shop, "api")
	if err := os.MkdirAll(api, 0o755); err != nil {
		t.Fatal(err)
	}
	// A partial scan includes the API and its consumers, but not prices.py.
	modules := parseModuleSources(t, map[string]string{
		filepath.Join(shop, "__init__.py"): "",
		filepath.Join(shop, "checkout.py"): "from .api import quote\n",
		filepath.Join(shop, "receipt.py"):  "from shop.api import quote\n",
		filepath.Join(api, "__init__.py"):  "from .prices import compute as quote\n",
		filepath.Join(api, "quote.py"):     "pass\n",
	})
	analyzer, err := NewModuleAnalyzer(&ModuleAnalysisOptions{ProjectRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	graph, err := analyzer.AnalyzeParsedModules(t.Context(), modules)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"shop.checkout", "shop.receipt"} {
		if deps := graph.GetModule(name).Dependencies; len(deps) != 1 || !deps["shop.api"] {
			t.Errorf("%s should retain the package, got %v", name, deps)
		}
	}
	if graph.ResolvedImports != 2 || graph.UnresolvedImports != 1 {
		t.Errorf("resolved %d, unresolved %d", graph.ResolvedImports, graph.UnresolvedImports)
	}
}

func TestExplicitImportsOutsidePackageAll(t *testing.T) {
	for _, tc := range []struct {
		name, statement, backEdge, target string
		cycle                             bool
	}{
		{"absolute", "from shop.api import quote", "quote", "shop.api.prices", false},
		{"relative alias", "from .api import quote as cost", "prices", "shop.api.prices", true},
		{"wildcard", "from .api import *", "quote", "shop.api", false},
		{"explicit child", "import shop.api.quote", "quote", "shop.api.quote", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			shop := filepath.Join(root, "shop")
			api := filepath.Join(shop, "api")
			if err := os.MkdirAll(api, 0o755); err != nil {
				t.Fatal(err)
			}
			sources := map[string]string{
				filepath.Join(shop, "__init__.py"): "",
				filepath.Join(shop, "checkout.py"): tc.statement + "\n",
				filepath.Join(api, "__init__.py"):  "from .prices import compute as quote\nversion = 1\n__all__ = ['version']\n",
				filepath.Join(api, "quote.py"):     "pass\n",
				filepath.Join(api, "prices.py"):    "def compute(): return 1\n",
			}
			sources[filepath.Join(api, tc.backEdge+".py")] += "import shop.checkout\n"
			analyzer, err := NewModuleAnalyzer(&ModuleAnalysisOptions{ProjectRoot: root})
			if err != nil {
				t.Fatal(err)
			}
			graph, err := analyzer.AnalyzeParsedModules(t.Context(), parseModuleSources(t, sources))
			if err != nil {
				t.Fatal(err)
			}
			deps := graph.GetModule("shop.checkout").Dependencies
			if len(deps) != 1 || !deps[tc.target] {
				t.Errorf("dependencies = %v, want only %s", deps, tc.target)
			}
			cycles := NewCircularDependencyDetector(graph).DetectCircularDependencies()
			if cycles.HasCircularDependencies != tc.cycle {
				t.Errorf("cycle = %t, want %t", cycles.HasCircularDependencies, tc.cycle)
			}
		})
	}
}
