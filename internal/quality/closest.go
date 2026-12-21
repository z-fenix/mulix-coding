package quality

import (
	"cmp"
	"slices"
	"strings"
)

const (
	// maxClosest bounds how many names a missing test is compared to.
	maxClosest = 3
	// maxClosestNames bounds the work a mistyped name may cost.
	maxClosestNames = 20000
)

// closestTests are the names in ran most like name, which is not one of them:
// those that only add or lack an ending, such as a parameter, and otherwise
// the few with the smallest edit distance (ADR 0017). It returns nothing when
// none is close, so that a test that is really missing is not explained away.
func closestTests(name string, ran []TestResult) []string {
	var extended []string
	for _, t := range ran {
		if strings.HasPrefix(t.Name, name) || strings.HasPrefix(name, t.Name) {
			extended = append(extended, t.Name)
		}
	}
	if len(extended) > 0 {
		// The longest shared part first: a suite may list a test's parents.
		slices.SortStableFunc(extended, func(a, b string) int {
			return cmp.Or(cmp.Compare(min(len(b), len(name)), min(len(a), len(name))), cmp.Compare(len(a), len(b)), strings.Compare(a, b))
		})
		return extended[:min(len(extended), maxClosest)]
	}
	type candidate struct {
		name     string
		distance int
	}
	want := []rune(name)
	limit := max(2, len(want)/8)
	var near []candidate
	for _, t := range ran[:min(len(ran), maxClosestNames)] {
		if d := editDistance(want, []rune(t.Name), limit); d <= limit {
			near = append(near, candidate{t.Name, d})
		}
	}
	slices.SortFunc(near, func(a, b candidate) int {
		return cmp.Or(cmp.Compare(a.distance, b.distance), strings.Compare(a.name, b.name))
	})
	var out []string
	for _, c := range near[:min(len(near), maxClosest)] {
		out = append(out, c.name)
	}
	return out
}

// editDistance counts the edits that turn a into b, or returns more than
// limit as soon as it is known to exceed it.
func editDistance(a, b []rune, limit int) int {
	if d := len(a) - len(b); d > limit || -d > limit {
		return limit + 1
	}
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		a, b = a[1:], b[1:]
	}
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := range a {
		diagonal, best := row[0], i+1
		row[0] = i + 1
		for j := range b {
			substitute := diagonal
			if a[i] != b[j] {
				substitute++
			}
			diagonal = row[j+1]
			row[j+1] = min(substitute, row[j]+1, diagonal+1)
			best = min(best, row[j+1])
		}
		if best > limit {
			return limit + 1
		}
	}
	return row[len(b)]
}
