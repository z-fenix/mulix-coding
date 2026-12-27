package quality

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
)

// A suite that fails in the final run may only be unstable, so it runs once
// more in the same run (ADR 0019). A failure that may be the change's own
// stands at once: the instability may be what the change brought in.

// FirstAttempt is what the record keeps of a suite's failure in a final run
// in which its second attempt passed.
type FirstAttempt struct {
	// Failed are the tests that failed without a waiver.
	Failed       []string `yaml:"failed" json:"failed"`
	Seconds      float64  `yaml:"seconds" json:"seconds"`
	StdoutDigest string   `yaml:"stdout_sha256" json:"stdout_sha256"`
	StderrDigest string   `yaml:"stderr_sha256" json:"stderr_sha256"`
	// Shards are the numbers of the shards that ran again; none when the
	// whole suite did (ADR 0020).
	Shards []int `yaml:"shards,omitempty" json:"shards,omitempty"`
}

// changeFiles tells which tests are the change's own.
type changeFiles struct {
	root string
	// base is the commit where the change left the target branch, changed are
	// the files the change touched since, and all those and the project's.
	base         string
	all, changed []string
	// err says why they cannot be read.
	err error
}

func readChangeFiles(ctx context.Context, p Project, policy Policy) changeFiles {
	f := changeFiles{root: p.Root}
	if f.base, f.err = BaseCommit(ctx, p.Root, policy); f.err == nil {
		f.changed, f.err = changedFiles(ctx, p, f.base)
	}
	if f.err == nil {
		f.all, _, f.err = sourcePaths(p)
	}
	// A deleted file may have held what a test of its package relies on.
	f.all = append(f.all, f.changed...)
	slices.Sort(f.all)
	f.all = slices.Compact(f.all)
	return f
}

// standing says why the failure of suite s stands without another attempt, or
// returns "".
func (f changeFiles) standing(c Contract, s Suite, failed SuiteResult) string {
	if why := failed.broken(); why != "" {
		return "it gave no complete result: " + why
	}
	return f.standingTests(c, s, failed.unwaived(c.waivers))
}

// standingTests is standing for tests that failed in the suite.
func (f changeFiles) standingTests(c Contract, s Suite, failed []string) string {
	if f.err != nil {
		return f.err.Error()
	}
	if len(f.changed) == 0 {
		// The target branch has it already, so no file tells it any more.
		return "the change touched nothing since it left the target branch"
	}
	for _, test := range failed {
		why := unwaivable(c.Policy(), c.acceptance, s.ID, test)
		if why == "" {
			holding := f.holding(s, test)
			touched := slices.IndexFunc(holding, func(file string) bool { return slices.Contains(f.changed, file) })
			if len(holding) == 0 {
				why = "its name does not tell mulix which file holds it"
			} else if touched >= 0 {
				why = "the change touched " + holding[touched]
			}
		}
		if why != "" {
			return fmt.Sprintf("`%s`: %s", test, why)
		}
	}
	return ""
}

// holding lists the project's files that hold a test, by its name alone:
// PATH::NAME and PATH#NAME name a file, from the suite's cwd or the project's
// root, package.Class#method a class, and a go-json suite a package. When
// several fit, any of them may hold it.
func (f changeFiles) holding(s Suite, test string) []string {
	if s.Format == "go-json" {
		return f.goTestFiles(s, test)
	}
	var out []string
	for _, separator := range []string{"::", "#"} {
		file, _, ok := strings.Cut(test, separator)
		if !ok || file == "" {
			continue
		}
		for _, rel := range []string{path.Join(s.CWD, file), path.Clean(file)} {
			if slices.Contains(f.all, rel) && !slices.Contains(out, rel) {
				out = append(out, rel)
			}
		}
	}
	class, _, ok := strings.Cut(test, "#")
	class, _, _ = strings.Cut(class, "$") // a nested class
	if !ok || strings.Contains(class, "/") || !strings.Contains(class, ".") {
		return out
	}
	class = "/" + strings.ReplaceAll(class, ".", "/")
	for _, file := range f.all {
		if strings.HasSuffix("/"+strings.TrimSuffix(file, path.Ext(file)), class) {
			out = append(out, file)
		}
	}
	return out
}

var goModule = regexp.MustCompile(`(?m)^module[ \t]+"?([^\s"]+)`)

// goTestFiles lists the test files of the package a go-json test is in, by
// the module around the suite's cwd.
func (f changeFiles) goTestFiles(s Suite, test string) []string {
	pkg, _, _ := strings.Cut(test, "#")
	for dir := path.Clean(s.CWD); ; dir = path.Dir(dir) {
		data, err := ReadProjectFile(f.root, path.Join(dir, "go.mod"))
		if module := goModule.FindSubmatch(data); err == nil && module != nil {
			rel, ok := strings.CutPrefix(pkg+"/", string(module[1])+"/")
			if !ok {
				return nil
			}
			return slices.DeleteFunc(slices.Clone(f.all), func(file string) bool {
				return path.Dir(file) != path.Join(dir, rel) || !strings.HasSuffix(file, "_test.go")
			})
		}
		if dir == "." {
			return nil
		}
	}
}

// failedAgain says why a second attempt does not make up for the tests that
// failed in the first, or returns "".
func (s SuiteResult) failedAgain(before []string, waivers []BaselineWaiver) string {
	if s.Incomplete != "" {
		return "did not finish: " + s.Error
	}
	if failed := s.unwaived(waivers); s.Error == "" && len(failed) > 0 {
		return "failed again: " + quoteTests(failed)
	}
	if !s.passedWith(waivers) {
		return "gave no complete result: " + s.broken()
	}
	missing := slices.DeleteFunc(slices.Clone(before), func(test string) bool {
		return slices.Contains(s.Tests, TestResult{Name: test, Status: "pass"})
	})
	if len(missing) > 0 {
		return quoteTests(missing) + " did not run the second time"
	}
	return ""
}

// unstable says how a suite that passed had failed on the same content, or
// returns "".
func (s SuiteResult) unstable() string {
	var how []string
	if s.FirstAttempt != nil {
		again := "the suite"
		if shards := s.FirstAttempt.Shards; len(shards) > 0 {
			again = "shard " + strings.Join(strings.Fields(strings.Trim(fmt.Sprint(shards), "[]")), ", ") + " of the suite"
		}
		how = append(how, quoteTests(s.FirstAttempt.Failed)+" failed, then passed when "+again+" ran again in the same run")
	}
	if s.FailedBefore != "" {
		failed := "failed in run " + s.FailedBefore + " on the same content"
		if s.PassedSince {
			failed += " and passed since"
		}
		if s.WaiversChanged {
			failed += " (other tests were waived then, which alone can turn a gate green)"
		}
		how = append(how, failed)
	}
	return oneLine(strings.Join(how, "; "))
}

// UnstableSuites describes the suites of a run that failed on the same content
// before they passed, for whoever decides on the merge.
func UnstableSuites(r RunRecord) []string {
	var out []string
	for _, s := range r.Suites {
		if how := s.unstable(); how != "" {
			out = append(out, fmt.Sprintf("suite `%s`: %s", s.ID, how))
		}
	}
	return out
}

// quoteTests lists test names for a message, the first 20 by name.
func quoteTests(names []string) string {
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = "`" + name + "`"
	}
	return listFiles(quoted)
}
