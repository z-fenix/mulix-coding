package quality

import (
	"context"
	"slices"
	"strings"

	"github.com/z-fenix/mulix-coding/internal/gitread"
)

// Go can compile ignored source alongside tracked files. Treat known Go build
// inputs as source even when Git's normal untracked inventory hides them.
func ignoredGoInputs(ctx context.Context, p Project, c Contract) ([]string, error) {
	if !slices.ContainsFunc(c.Policy().Suites, func(s Suite) bool { return s.Format == "go-json" }) {
		return nil, nil
	}
	args := []string{"ls-files", "--others", "--ignored", "--exclude-standard", "-z", "--"}
	for _, name := range []string{"*.go", "*.c", "*.cc", "*.cpp", "*.cxx", "*.h", "*.hh", "*.hpp", "*.hxx", "*.m", "*.[fFsS]", "*.for", "*.f90", "*.swig", "*.swigcxx", "*.syso", "go.mod", "go.sum", "go.work", "go.work.sum"} {
		args = append(args, ":(glob)**/"+name)
	}
	out, err := gitread.Output(ctx, p.Root, args...)
	if err != nil {
		return nil, err
	}
	var paths []string
	for rel := range strings.SplitSeq(string(out), "\x00") {
		if rel != "" && !excluded(rel) {
			paths = append(paths, rel)
		}
	}
	return paths, nil
}
