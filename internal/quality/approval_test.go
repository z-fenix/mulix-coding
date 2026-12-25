package quality

import (
	"slices"
	"strings"
	"testing"
)

// The standing approval is the text under its heading, in either language, up
// to the next heading of that level (AC-034).
func TestStandingApproval(t *testing.T) {
	for name, tc := range map[string]struct{ text, want string }{
		"none":             {"# C\n\n## Governance\n\nBe good.\n", ""},
		"chinese":          {"# C\n\n## 长期合入授权\n\n验证通过就合入。\n\n## Governance\n\nBe good.\n", "验证通过就合入。"},
		"english":          {"# C\n\n### standing merge approval ###\r\n\r\nMerge what passed.\r\n#### Limits\r\nNot on Fridays.\r\n### Else\r\nx\r\n", "Merge what passed.\n#### Limits\nNot on Fridays."},
		"last section":     {"## Standing merge approval\nMerge what passed.", "Merge what passed."},
		"empty":            {"## 长期合入授权\n\n## Governance\n\nBe good.\n", ""},
		"only a comment":   {"## 长期合入授权\n\n<!-- Example:\nMerge what passed. -->\n\n## Governance\nx\n", ""},
		"in a comment":     {"<!--\n## 长期合入授权\n\nMerge what passed.\n-->\n## Governance\nx\n", ""},
		"open comment":     {"## 长期合入授权\n<!-- Merge what passed.\n", ""},
		"in a code block":  {"## Governance\n```\n## 长期合入授权\nMerge what passed.\n```\n", ""},
		"other heading":    {"## 长期合入授权的例外\n\nMerge nothing.\n", ""},
		"not a heading":    {"#长期合入授权\n\nMerge what passed.\n", ""},
		"the second one":   {"## 长期合入授权\n\n## Standing merge approval\n\nMerge what passed.\n", "Merge what passed."},
		"only a rule":      {"## 长期合入授权\n\n---\n", ""},
		"a placeholder":    {"## 长期合入授权\n\n[什么可以直接合入]\n", ""},
		"nothing yet":      {"## 长期合入授权\n\nTODO\n", ""},
		"nothing at all":   {"## 长期合入授权\n\n- 无。\n", ""},
		"only headings":    {"## 长期合入授权\n\n### 条件\n\n### 例外\n", ""},
		"only an example":  {"## 长期合入授权\n\n```text\nMerge what passed.\n```\n\n    Merge what passed.\n", ""},
		"below a heading":  {"## 长期合入授权\n\n### 条件\n\n- 验证通过。\n", "### 条件\n\n- 验证通过。"},
		"a longer fence":   {"````md\n```\nx\n```\n## 长期合入授权\nMerge what passed.\n````\n", ""},
		"an indented one":  {"Like this:\n\n    ## 长期合入授权\n    Merge what passed.\n\nNo more.\n", ""},
		"a higher heading": {"### 长期合入授权\nYes.\n## Governance\nNo.\n", "Yes."},
	} {
		if got := standingApproval(tc.text); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

// A change needs an approval of its own for what the target branch's policy
// calls sensitive, for what the project is judged by, and for what it left open
// (AC-032).
func TestApprovalReasons(t *testing.T) {
	f := newSearchFixture(t, nil)
	target := Policy{
		Sensitive: []string{"migrations/**", "*.lock"},
		Prepare:   &Preflight{Command: []string{"scripts/prepare.sh"}, CWD: "."},
		Suites: []Suite{{ID: "web", CWD: "web", Command: []string{"sh", "-c", "./run.sh --config=gate.toml && echo ok"}, List: []string{"scripts/list.py"},
			Preflight: &Preflight{Command: []string{"scripts/ready.sh"}, CWD: "."}}},
		Places: map[string]Place{"server": {Command: []string{"scripts/server.sh"}, Preflight: &Preflight{Command: []string{"scripts/reach.sh"}, CWD: "."}}},
	}
	reasons := func(files map[string]string, message string, final *RunRecord) []string {
		t.Helper()
		f.git("checkout", "-q", "-B", "change", f.base)
		f.write(files)
		got, err := ApprovalReasons(t.Context(), f.root, target, f.base, f.commit(message), final)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := reasons(map[string]string{"src/a.go": "a\n", "web/other.sh": "x\n", "docs/migrations.md": "x\n"}, "plain", &RunRecord{Waivers: []BaselineWaiver{{Baseline: BaselineResult{Suite: "unit", Test: "old"}}}}); len(got) != 0 {
		t.Fatalf("reasons = %q", got)
	}
	got := reasons(map[string]string{
		"migrations/2/up.sql": "x\n", "go.lock": "x\n",
		PolicyPath: "schema: other\n", PolicyDir + "/more.yaml": "suites: []\n", ConstitutionPath: "# C\n",
		"scripts/prepare.sh": "x\n", "web/run.sh": "x\n", "web/gate.toml": "x\n", "scripts/list.py": "x\n", "scripts/ready.sh": "x\n", "scripts/server.sh": "x\n", "scripts/reach.sh": "x\n", "scripts/other.sh": "x\n",
	}, "deliver\n\nProvisional: cents, not euros; instead: euros; to undo: one constant\n", nil)
	want := []string{
		reasonSensitive + ": go.lock", reasonSensitive + ": migrations/2/up.sql",
		reasonPolicy + ": " + ConstitutionPath, reasonPolicy + ": " + PolicyDir + "/more.yaml", reasonPolicy + ": " + PolicyPath,
		reasonPolicy + ": scripts/list.py", reasonPolicy + ": scripts/prepare.sh", reasonPolicy + ": scripts/reach.sh", reasonPolicy + ": scripts/ready.sh", reasonPolicy + ": scripts/server.sh",
		reasonPolicy + ": web/gate.toml", reasonPolicy + ": web/run.sh",
		reasonProvisional + ": cents, not euros; instead: euros; to undo: one constant",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("reasons:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if lines := DescribeReasons(got); len(lines) != 3 || lines[0] != reasonSensitive+": go.lock, migrations/2/up.sql" {
		t.Fatalf("lines = %q", lines)
	}
	failed := &RunRecord{Waivers: []BaselineWaiver{{Baseline: BaselineResult{Suite: "unit", Test: "old"}}}, Suites: []SuiteResult{{ID: "unit", ExitCode: 1, Failed: 1, Tests: []TestResult{{Name: "old", Status: "fail"}}}}}
	if got := reasons(map[string]string{"src/a.go": "a\n"}, "plain", failed); !slices.Equal(got, []string{reasonWaived + ": `unit` `old`"}) {
		t.Fatalf("reasons = %q", got)
	}

	// A project below the repository's top reads its paths from its own root,
	// and a command may name a file above it.
	target.Suites[0].Command = []string{"../tools/run.sh"}
	target.Suites[0].CWD = "."
	f.git("checkout", "-q", "-B", "nested", f.base)
	f.write(map[string]string{"app/migrations/1.sql": "x\n", "migrations/1.sql": "x\n", "tools/run.sh": "x\n"})
	got, err := ApprovalReasons(t.Context(), f.root+"/app", target, f.base, f.commit("nested"), nil)
	if err != nil || !slices.Equal(got, []string{reasonSensitive + ": migrations/1.sql", reasonPolicy + ": ../tools/run.sh"}) {
		t.Fatalf("reasons = %q, %v", got, err)
	}
}

// The commands of a policy name files in many ways; each asks for an approval
// when the file changes, and nothing else does (AC-032).
func TestFilesThatThePolicyNames(t *testing.T) {
	for _, tc := range []struct {
		command string
		names   bool
	}{
		{"./web/run.sh", true},
		{"cd web && ./run.sh", true},
		{"$PWD/web/run.sh", true},
		{`"${ROOT}/web/run.sh" --fast`, true},
		{"sh <web/run.sh", true},
		{"./web/run.sh>out", true},
		{"echo `web/run.sh`", true},
		{"/home/ci/project/web/run.sh", true},
		{"../project/web/run.sh", true},
		{"web/run.sh.old", false},
		{"other/run.sh", false},
		{"run", false},
		{"pytest web", false},
		{". ./...", false},
	} {
		p := Policy{Suites: []Suite{{ID: "web", CWD: ".", Command: []string{"sh", "-c", tc.command}}}}
		if got := p.namesFile("web/run.sh"); got != tc.names {
			t.Errorf("%s names web/run.sh: %v", tc.command, got)
		}
	}
	// A submodule that holds the file changes as a path of its own.
	p := Policy{Suites: []Suite{{ID: "web", CWD: "web", Command: []string{"../tools/run.sh"}}}}
	if !p.namesFile("tools") || p.namesFile("tool") || p.namesFile("web") {
		t.Error("the submodule tools holds the runner")
	}
}

// What a change takes back counts too: it merges as a change of the file once
// the change it took that from has merged (AC-032).
func TestAFileThatIsPutBack(t *testing.T) {
	f := newSearchFixture(t, map[string]string{"secrets/key.txt": "one\n"})
	target := Policy{Sensitive: []string{"secrets/**"}}
	reasons := func(tip, candidate string) string {
		t.Helper()
		got, err := ApprovalReasons(t.Context(), f.root, target, tip, candidate, nil)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(got, "\n")
	}
	const want = reasonSensitive + ": secrets/key.txt"
	f.git("checkout", "-q", "-b", "lower")
	f.write(map[string]string{"secrets/key.txt": "two\n"})
	f.commit("lower")
	f.git("checkout", "-q", "main")
	f.write(map[string]string{"other.txt": "x\n"})
	main := f.commit("main goes on")
	f.git("checkout", "-q", "-b", "upper", "lower")
	f.git("merge", "-q", "--no-ff", "-m", "take main in", "main")
	f.write(map[string]string{"secrets/key.txt": "one\n"})
	upper := f.commit("put it back")
	if got := reasons(main, upper); got != want {
		t.Fatalf("before the lower change merged: %q", got)
	}
	f.git("checkout", "-q", "main")
	f.git("merge", "-q", "--no-ff", "-m", "merge lower", "lower")
	if got := reasons(f.git("rev-parse", "HEAD"), upper); got != want {
		t.Fatalf("after the lower change merged: %q", got)
	}

	// So does a merge that kept the file as it was against the target branch.
	f.git("checkout", "-q", "-b", "keeps", main)
	f.git("merge", "-q", "--no-ff", "--no-commit", "lower")
	f.git("checkout", "-q", main, "--", "secrets/key.txt")
	kept := f.commit("take lower in without its key")
	if got := reasons(f.git("rev-parse", "main"), kept); got != want {
		t.Fatalf("a merge that kept its own: %q", got)
	}
}

// The constitution counts as the target branch has it, not the checkout, and a
// branch without one approves nothing (AC-034). A merge that defines a suite
// anew is told from one that does not (AC-018).
func TestWhatARevisionSays(t *testing.T) {
	p := fixture(t)
	policy, err := LoadPolicy(p.Root)
	if err != nil {
		t.Fatal(err)
	}
	id := policy.Suites[0].ID
	fixtureGit(t, p, "init", "-q", "-b", "main")
	carryCommit(t, p, "base")
	fixtureGit(t, p, "switch", "-q", "-c", "feature")
	put(t, p.Root, "value_note.txt", "a note\n")
	carryCommit(t, p, "the change")
	fixtureGit(t, p, "switch", "-q", "main")
	put(t, p.Root, ConstitutionPath, "# Constitution\n\n## Standing merge approval\n\nOrdinary changes merge.\n")
	carryCommit(t, p, "the rules")
	for revision, want := range map[string]string{"main": "Ordinary changes merge.", "main~1": ""} {
		if got, err := StandingApproval(t.Context(), p.Root, revision); err != nil || got != want {
			t.Errorf("%s approves %q, %v", revision, got, err)
		}
	}
	if _, err := StandingApproval(t.Context(), p.Root, "nowhere"); err == nil {
		t.Error("a revision that does not exist approves nothing, but says nothing either")
	}

	fixtureGit(t, p, "merge", "-q", "--no-ff", "-m", "merge the change", "feature")
	same, err := DefinesAnew(t.Context(), p.Root, carryRevision(t, p, "HEAD"), id)
	if err != nil || same {
		t.Errorf("a merge that leaves the policy alone defines %s anew: %v, %v", id, same, err)
	}
	fixtureGit(t, p, "switch", "-q", "feature")
	put(t, p.Root, PolicyPath, strings.Replace(policyFixture, "timeout_seconds: 30", "timeout_seconds: 60", 1))
	carryCommit(t, p, "more time")
	fixtureGit(t, p, "switch", "-q", "main")
	fixtureGit(t, p, "merge", "-q", "--no-ff", "-m", "merge the policy", "feature")
	if anew, err := DefinesAnew(t.Context(), p.Root, carryRevision(t, p, "HEAD"), id); err != nil || !anew {
		t.Errorf("a merge with another definition of %s: %v, %v", id, anew, err)
	}
	if _, err := DefinesAnew(t.Context(), p.Root, carryRevision(t, p, "main~3"), id); err == nil {
		t.Error("a commit without a parent has no definition before it")
	}
}
