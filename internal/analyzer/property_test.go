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

func TestPropertyRolesAcrossModuleSetup(t *testing.T) {
	const src = `class Document:
    @property
    def status(self): return self.data
    @status.setter
    def status(self, value): self.data = value
`
	const imports = "import logging\nfrom typing import TYPE_CHECKING\n"
	const logger = "log = logging.getLogger(__name__)\n"
	const guard = "if TYPE_CHECKING:\n    from .models import Item as Record\n"
	for name, prefix := range map[string]string{
		"logger":       imports + logger,
		"type imports": imports + guard,
		"both":         imports + logger + guard,
		"guard first":  imports + guard + logger,
		"aliases":      "import logging as lg\nimport typing as t\n_log = lg.getLogger(__name__)\nif t.TYPE_CHECKING:\n    import models\n",
		"flag alias":   "from typing import TYPE_CHECKING as checking\nif checking:\n    import models\n",
		"local walrus": imports + logger + "def f(): return (property := 1)\n",
		"non-logger":   "__name__ = 'example'\n",
	} {
		t.Run(name, func(t *testing.T) {
			graphs, err := NewCFGBuilder().BuildAll(parseSource(t, prefix+src))
			require.NoError(t, err)
			roles := PropertyRoles(graphs)
			require.Len(t, roles, 2)
			require.Equal(t, "getter", roles[graphs[len(graphs)-2].Graph])
			require.Equal(t, "setter", roles[graphs[len(graphs)-1].Graph])
		})
	}
	for name, prefix := range map[string]string{
		"custom logger":         "from custom import logging\n" + logger,
		"relative logger":       "from . import logging\n" + logger,
		"duplicate binding":     "import logging, custom as logging\n" + logger,
		"reimported logger":     imports + "import custom as logging\n" + logger,
		"redefined logger":      imports + "@wrap\ndef logging(): pass\n" + logger,
		"reassigned logger":     imports + "logging = None\n" + logger,
		"dynamic argument":      imports + "log = logging.getLogger(configure())\n",
		"logger keyword":        imports + "log = logging.getLogger(name=__name__)\n",
		"attribute assignment":  imports + "obj.log = logging.getLogger(__name__)\n",
		"property reassigned":   imports + "property = logging.getLogger(__name__)\n",
		"custom property":       imports + logger + guard + "from custom import field as property\n",
		"decorator binding":     imports + logger + "@(property := custom)\ndef f(): pass\n",
		"base binding":          imports + logger + "class Base((property := Custom)): pass\n",
		"default binding":       imports + logger + "def f(v=(property := custom)): pass\n",
		"shadowed module name":  imports + "__name__ = 'example'\n" + logger,
		"custom guard":          "from custom import TYPE_CHECKING\n" + guard,
		"reassigned guard":      imports + "TYPE_CHECKING = True\n" + guard,
		"guard alias rebound":   imports + "from custom import flag as TYPE_CHECKING\n" + guard,
		"guard else":            imports + guard + "else:\n    import models\n",
		"guard call":            imports + "if TYPE_CHECKING:\n    configure()\n",
		"guard wildcard":        imports + "if TYPE_CHECKING:\n    from custom import *\n",
		"guard shadows builtin": imports + "if TYPE_CHECKING:\n    import custom as property\n",
		"guard shadows logger":  imports + "if TYPE_CHECKING:\n    from custom import logging\n" + logger,
		"guard shadows flag":    imports + "if TYPE_CHECKING:\n    from custom import flag as TYPE_CHECKING\n",
	} {
		t.Run(name, func(t *testing.T) {
			graphs, err := NewCFGBuilder().BuildAll(parseSource(t, prefix+src))
			require.NoError(t, err)
			require.Empty(t, PropertyRoles(graphs))
		})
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
