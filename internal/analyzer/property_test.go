package analyzer

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPropertyRolesAcrossDeclarations(t *testing.T) {
	const getter = "    @property\n    def status(self): return self.data\n"
	const setter = "    @status.setter\n    def status(self, value): self.data = value\n"
	for _, prefix := range []string{"", "from __future__ import annotations\n", "from __future__ import (annotations,)\n"} {
		source := prefix + "class Doc:\n    data: int\n" + getter + "    status: 'int'\n" + setter
		graphs, err := NewCFGBuilder().BuildAll(parseSource(t, source))
		require.NoError(t, err)
		roles := PropertyRoles(graphs)
		require.Len(t, roles, 2)
		require.Equal(t, "getter", roles[graphs[2].Graph])
		require.Equal(t, "setter", roles[graphs[3].Graph])
	}
}

func TestPropertyRolesRequireAnUnshadowedProperty(t *testing.T) {
	const getter = "    @property\n    def status(self): return 1\n"
	const setter = "    @status.setter\n    def status(self, value): pass\n"
	const class = "class Document:\n"
	for name, source := range map[string]string{
		"plain method":       class + "    def status(self): pass\n" + setter,
		"module function":    "@property\ndef status(self): return 1\n",
		"module shadow":      "def property(fn): return fn\n" + class + getter + setter,
		"class shadow":       class + "    property = custom\n" + getter + setter,
		"import alias":       "from lib import field as property\n" + class + getter + setter,
		"future alias":       "from __future__ import annotations as property\n" + class + getter + setter,
		"dynamic annotation": class + "    value: configure()\n" + getter + setter,
		"complex annotation": class + "    value: Wrapper[configure()]\n" + getter + setter,
		"attribute target":   class + "    other.value: int\n" + getter + setter,
		"wildcard":           "from lib import *\n" + class + getter + setter,
		"custom descriptor":  class + "    @custom.property\n    def status(self): return 1\n" + setter,
		"stacked decorators": class + "    @property\n    @wrapper\n    def status(self): return 1\n" + setter,
		"conditional shadow": "if flag:\n    property = custom\n" + class + getter + setter,
	} {
		t.Run(name, func(t *testing.T) {
			graphs, err := NewCFGBuilder().BuildAll(parseSource(t, source))
			require.NoError(t, err)
			require.Empty(t, PropertyRoles(graphs))
		})
	}
}

func TestPropertyRolesRequireALiveMatchingOwner(t *testing.T) {
	const getter = "class Document:\n    @property\n    def status(self): return 1\n"
	const setter = "    @status.setter\n    def status(self, value): pass\n"
	for name, following := range map[string]string{
		"different class":  "class Other:\n" + setter,
		"reassignment":     "    status = None\n" + setter,
		"ordinary method":  "    def status(self): pass\n" + setter,
		"import":           "    import other as status\n" + setter,
		"dynamic binding":  "    if flag:\n        status = custom\n" + setter,
		"unrelated owner":  "    @other.setter\n    def status(self, value): pass\n",
		"different target": "    @status.setter\n    def other(self, value): pass\n",
		"factory":          "    @status.setter()\n    def status(self, value): pass\n",
	} {
		t.Run(name, func(t *testing.T) {
			graphs, err := NewCFGBuilder().BuildAll(parseSource(t, getter+following))
			require.NoError(t, err)
			roles := PropertyRoles(graphs)
			require.Len(t, roles, 1)
			require.Equal(t, "getter", roles[requireCFG(t, graphs, "Document.status")])
		})
	}
}
