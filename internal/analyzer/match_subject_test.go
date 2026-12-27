package analyzer

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTupleMatchSubjectComplexity(t *testing.T) {
	for _, tt := range []struct {
		subject              string
		cc, depth, cognitive int
	}{
		{"a, b if flag else c", 3, 2, 2},
		{"a, f(b if flag else c, extra=d if ready else e)", 4, 2, 3},
		{"a, [x for x in xs if x if ready]", 5, 2, 1},
		{"a, *collect([x for x in xs if x])", 4, 2, 1},
		{"a, [[[x for x in rows] for rows in batch] for batch in batches]", 5, 3, 1},
		{"a, (b if flag else c), (d if ready else e)", 4, 2, 3},
		{"a, (pick(v) for v in xs if v)", 4, 2, 1},
		{"a, b, c", 2, 2, 1},
	} {
		t.Run(tt.subject, func(t *testing.T) {
			for _, subject := range []string{tt.subject, "(" + tt.subject + ")"} {
				src := "def classify():\n    match " + subject + ":\n        case _: pass\n"
				m := calculateFunctionComplexityForSource(t, src, "classify")
				require.Equal(t, 1, m.SwitchCases, subject)
				require.Equal(t, tt.cc, m.Complexity, subject)
				require.Equal(t, tt.depth, m.NestingDepth, subject)
				require.Equal(t, tt.cognitive, m.CognitiveComplexity, subject)
			}
		})
	}
}
