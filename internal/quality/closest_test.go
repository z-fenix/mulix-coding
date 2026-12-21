package quality

import (
	"slices"
	"testing"
)

func TestClosestTests(t *testing.T) {
	var ran []TestResult
	for _, name := range []string{
		"tests/test_pages.py::test_count",
		"tests/test_pages.py::test_count[empty]",
		"tests/test_pages.py::test_order[9-10]",
		"tests/test_pages.py::test_order[1-2]",
		"tests/test_pages.py::test_order[3-4]",
		"tests/test_pages.py::test_order[5-6]",
		"e2e/发票.cy.ts#提交后显示识别进度",
		"app#TestSave",
	} {
		ran = append(ran, TestResult{Name: name, Status: "pass"})
	}
	for _, tc := range []struct {
		name string
		want []string
	}{
		// A parametrised test reports one identity per case.
		{"tests/test_pages.py::test_order", []string{"tests/test_pages.py::test_order[1-2]", "tests/test_pages.py::test_order[3-4]", "tests/test_pages.py::test_order[5-6]"}},
		// The mapping names a case the test does not have.
		{"tests/test_pages.py::test_count[one]", []string{"tests/test_pages.py::test_count"}},
		{"app#TestSvae", []string{"app#TestSave"}},
		{"e2e/发票.cy.ts#提交后显示识别的进度", []string{"e2e/发票.cy.ts#提交后显示识别进度"}},
		{"app#TestDelete", nil},
		{"tests/test_other.py::test_rejects_an_empty_file", nil},
	} {
		if got := closestTests(tc.name, ran); !slices.Equal(got, tc.want) {
			t.Errorf("closestTests(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}
	if got := closestTests("app#TestSave", nil); got != nil {
		t.Errorf("a suite that ran nothing suggested %q", got)
	}
}

func TestEditDistanceStopsAtItsLimit(t *testing.T) {
	for _, tc := range []struct {
		a, b        string
		limit, want int
	}{
		{"kitten", "sitting", 5, 3},
		{"kitten", "sitting", 2, 3},
		{"abc", "abc", 2, 0},
		{"", "ab", 2, 2},
		{"ab", "", 1, 2},
		{"TestVlaue", "TestValue", 2, 2},
	} {
		if got := editDistance([]rune(tc.a), []rune(tc.b), tc.limit); got != tc.want {
			t.Errorf("editDistance(%q, %q, %d) = %d, want %d", tc.a, tc.b, tc.limit, got, tc.want)
		}
	}
}
