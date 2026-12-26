package analyzer

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSingleDispatchKeysAcrossConstantAssignments(t *testing.T) {
	const imported = "from functools import singledispatch\n"
	const generic = "@singledispatch\ndef render(x): return x\n"
	const registered = "@render.register(int)\ndef _(x): return x\n"
	for _, assignment := range []string{
		"LIMIT = 5", "LABEL = 'short'", "DEBUG = False", "DEFAULT = None", "LIMIT: int = 5", "LIMIT: 'int' = 5",
		"LIMIT: int", "render: 'Handler'",
	} {
		t.Run(assignment, func(t *testing.T) {
			source := imported + assignment + "\n" + generic + assignment + "\n" + registered
			graphs, err := NewCFGBuilder().BuildAll(parseSource(t, source))
			require.NoError(t, err)
			require.Equal(t, "render:int", SingleDispatchKeys(graphs)[requireCFG(t, graphs, "_")])
		})
	}
	for _, source := range []string{
		imported + "singledispatch = None\n" + generic,
		imported + "singledispatch: int = 0\n" + generic,
		imported + generic + "render = None\n",
		imported + generic + "render: int = 0\n",
		imported + generic + "LIMIT = configure()\n",
		imported + generic + "LIMIT: configure() = 5\n",
		imported + generic + "LIMIT: configure()\n",
		imported + generic + "LIMIT = render = 5\n",
		imported + generic + "registry.limit = 5\n",
	} {
		graphs, err := NewCFGBuilder().BuildAll(parseSource(t, source+registered))
		require.NoError(t, err)
		require.Empty(t, SingleDispatchKeys(graphs), source)
	}
}

func TestSingleDispatchKeysRejectAmbiguousRegistrations(t *testing.T) {
	const generic = "from functools import singledispatch\n@singledispatch\ndef render(x): return x\n"
	const registered = "@render.register(int)\ndef _(x): return x\n"
	for name, source := range map[string]string{
		"ordinary registry":   "from handlers import render\n" + registered,
		"custom decorator":    "from handlers import singledispatch\n@singledispatch\ndef render(x): return x\n" + registered,
		"relative import":     "from .functools import singledispatch\n@singledispatch\ndef render(x): return x\n" + registered,
		"rebound decorator":   "from functools import singledispatch\ndef singledispatch(f): return f\n@singledispatch\ndef render(x): return x\n" + registered,
		"rebound dispatcher":  generic + "render = another_registry\n" + registered,
		"conditional binding": generic + "if flag:\n    render = another_registry\n" + registered,
		"shadowing import":    generic + "from handlers import render\n" + registered,
		"foreign attribute":   generic + "@other.render.register(int)\ndef _(x): return x\n",
		"dynamic type":        generic + "@render.register(choose())\ndef _(x): return x\n",
		"union annotation":    generic + "@render.register\ndef _(x: int | str): return x\n",
		"missing annotation":  generic + "@render.register\ndef _(x): return x\n",
		"stacked":             generic + "@render.register(str)\n" + registered,
	} {
		t.Run(name, func(t *testing.T) {
			graphs, err := NewCFGBuilder().BuildAll(parseSource(t, source))
			require.NoError(t, err)
			require.Empty(t, SingleDispatchKeys(graphs))
		})
	}
}
