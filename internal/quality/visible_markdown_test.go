package quality

import (
	"slices"
	"strings"
	"testing"
)

func TestVisibleMarkdownKeepsDecisionsOutsideCommentsAndExampleFences(t *testing.T) {
	for _, marker := range []string{"````", "~~~~"} {
		t.Run(marker, func(t *testing.T) {
			md := strings.Join([]string{
				"# Clarifications",
				"Keep <!-- template -->the approved<!-- stale version --> answer.",
				"<!-- Archived discussion",
				marker + "markdown",
				"## Superseded decision",
				"-->## Current decision",
				marker + "markdown",
				"<!-- This is part of the example, not an open comment.",
				marker[:3],
				"## Still quoted after a shorter delimiter",
				marker + "not a closing fence",
				"## Still quoted after a delimiter with trailing text",
				marker + marker[:1],
				"## Visible after the closing fence",
				"<!-- sample -->" + marker + "text",
				"## Also quoted after stripping the inline comment",
				marker,
				"## Next live decision",
			}, "\n")
			var got []string
			for line := range strings.SplitSeq(VisibleMarkdown(md), "\n") {
				if line != "" {
					got = append(got, line)
				}
			}
			want := []string{"# Clarifications", "Keep the approved answer.", "## Current decision", "## Visible after the closing fence", "## Next live decision"}
			if !slices.Equal(got, want) {
				t.Fatalf("visible decisions = %q, want %q", got, want)
			}
		})
	}
}
