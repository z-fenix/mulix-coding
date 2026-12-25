package quality

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// carryProject is a project on branch feature, cut from main, whose content is
// committed; its record is not.
func carryProject(t *testing.T) Project {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git is required to tell a merge from the change's own work")
	}
	p := fixture(t)
	p.Target = "refs/heads/main"
	put(t, p.Root, ".gitignore", "/.mulix/.runtime/\n")
	put(t, p.Root, "shared.txt", "one\ntwo\nthree\nfour\nfive\nsix\nseven\n")
	fixtureGit(t, p, "init", "-q", "-b", "main")
	fixtureGit(t, p, "config", "user.name", "Mulix Fixture")
	fixtureGit(t, p, "config", "user.email", "fixture@example.invalid")
	fixtureGit(t, p, "config", "core.autocrlf", "false")
	carryCommit(t, p, "baseline")
	fixtureGit(t, p, "switch", "-qc", "feature")
	put(t, p.Root, "own.go", "package fixture\n")
	carryCommit(t, p, "the change's own work")
	if err := exec.Command("git", "-C", p.Root, "merge-tree", "--write-tree", "HEAD", "HEAD").Run(); err != nil {
		t.Skip("this Git cannot repeat a merge")
	}
	return p
}

func carryCommit(t *testing.T, p Project, message string) {
	t.Helper()
	fixtureGit(t, p, "add", "-A")
	fixtureGit(t, p, "commit", "-qm", message)
}

// onMain commits files to the target branch and returns to the change's.
func onMain(t *testing.T, p Project, files map[string]string) {
	t.Helper()
	fixtureGit(t, p, "switch", "-q", "main")
	for name, text := range files {
		put(t, p.Root, name, text)
	}
	carryCommit(t, p, "others' work")
	fixtureGit(t, p, "switch", "-q", "feature")
}

func carryRevision(t *testing.T, p Project, rev string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", p.Root, "rev-parse", rev).Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

// A clean merge of the target branch is not the change's own work; a resolved
// conflict, an edited merge result and any other merge are (AC-016, AC-017).
func TestChangesSinceCountsOnlyTheChangesOwnWork(t *testing.T) {
	const cleanEdit = "one\ntwo\nthree\nfour\nfive\nsix\nseven, from main\n"
	for _, tc := range []struct {
		name string
		do   func(t *testing.T, p Project)
		// noTarget leaves the target branch unrecorded.
		noTarget bool
		base     string
		want     []string
		note     string
	}{
		{name: "nothing", do: func(*testing.T, Project) {}},
		{name: "a clean merge", do: func(t *testing.T, p Project) {
			put(t, p.Root, "shared.txt", "one, from the change\ntwo\nthree\nfour\nfive\nsix\nseven\n")
			carryCommit(t, p, "own edit")
			onMain(t, p, map[string]string{"shared.txt": cleanEdit, "other.go": "package fixture\n"})
			fixtureGit(t, p, "merge", "-q", "--no-edit", "main")
		}, want: []string{"shared.txt"}},
		{name: "two clean merges and more of main since", do: func(t *testing.T, p Project) {
			for _, name := range []string{"a.go", "b.go"} {
				onMain(t, p, map[string]string{name: "package fixture\n"})
				fixtureGit(t, p, "merge", "-q", "--no-edit", "main")
			}
			onMain(t, p, map[string]string{"c.go": "package fixture\n"})
		}},
		{name: "a resolved conflict", do: func(t *testing.T, p Project) {
			put(t, p.Root, "note.txt", "ours\n")
			carryCommit(t, p, "own note")
			fixtureGit(t, p, "tag", "reviewed")
			onMain(t, p, map[string]string{"note.txt": "theirs\n", "other.go": "package fixture\n"})
			if err := exec.Command("git", "-C", p.Root, "merge", "-q", "main").Run(); err == nil {
				t.Fatal("the fixture's merge has no conflict")
			}
			if _, err := ChangesSince(t.Context(), p, "", carryRevision(t, p, "reviewed")); err == nil || !strings.Contains(err.Error(), "a merge is in progress") {
				t.Fatalf("an unfinished merge: %v", err)
			}
			put(t, p.Root, "note.txt", "ours\n") // even when one side is kept
			carryCommit(t, p, "merge main")
		}, want: []string{"note.txt"}},
		{name: "an edited merge result", do: func(t *testing.T, p Project) {
			onMain(t, p, map[string]string{"other.go": "package fixture\n"})
			fixtureGit(t, p, "merge", "-q", "--no-commit", "--no-ff", "main")
			put(t, p.Root, "own.go", "package fixture\n\n// smuggled into the merge\n")
			carryCommit(t, p, "merge main")
		}, want: []string{"own.go"}},
		{name: "a merge of another branch", do: func(t *testing.T, p Project) {
			fixtureGit(t, p, "switch", "-qc", "side")
			put(t, p.Root, "side.go", "package fixture\n")
			carryCommit(t, p, "side work")
			fixtureGit(t, p, "switch", "-q", "feature")
			fixtureGit(t, p, "merge", "-q", "--no-ff", "--no-edit", "side")
		}, want: []string{"side.go"}, note: "not on the target branch"},
		{name: "a merge of another branch, once main has the change", do: func(t *testing.T, p Project) {
			fixtureGit(t, p, "switch", "-qc", "side")
			put(t, p.Root, "side.go", "package fixture\n")
			carryCommit(t, p, "side work")
			fixtureGit(t, p, "switch", "-q", "feature")
			fixtureGit(t, p, "merge", "-q", "--no-ff", "--no-edit", "side")
			fixtureGit(t, p, "switch", "-q", "main")
			fixtureGit(t, p, "merge", "-q", "--no-ff", "--no-edit", "feature")
		}, want: []string{"side.go"}, note: "not on the target branch"},
		{name: "main took in the change", do: func(t *testing.T, p Project) {
			onMain(t, p, map[string]string{"other.go": "package fixture\n"})
			fixtureGit(t, p, "merge", "-q", "--no-edit", "main")
			fixtureGit(t, p, "switch", "-q", "main")
			fixtureGit(t, p, "merge", "-q", "--no-ff", "--no-edit", "feature")
		}},
		{name: "main took in the change next to other work", do: func(t *testing.T, p Project) {
			onMain(t, p, map[string]string{"other.go": "package fixture\n"})
			fixtureGit(t, p, "switch", "-q", "main")
			fixtureGit(t, p, "merge", "-q", "--no-ff", "--no-edit", "feature")
		}, want: []string{"other.go"}},
		{name: "a commit, an edit and a new file", do: func(t *testing.T, p Project) {
			put(t, p.Root, "committed.go", "package fixture\n")
			carryCommit(t, p, "a fix")
			put(t, p.Root, "own.go", "package fixture\n\n// edited\n")
			put(t, p.Root, "new.go", "package fixture\n")
			put(t, p.Root, p.ReportPath, "the record is not the change's content\n")
		}, want: []string{"committed.go", "new.go", "own.go"}},
		{name: "an unknown target", noTarget: true, do: func(t *testing.T, p Project) {
			onMain(t, p, map[string]string{"other.go": "package fixture\n"})
			fixtureGit(t, p, "merge", "-q", "--no-edit", "main")
		}, want: []string{"other.go"}, note: "name it as base in " + PolicyPath},
		{name: "the policy's base", noTarget: true, base: "main", do: func(t *testing.T, p Project) {
			onMain(t, p, map[string]string{"other.go": "package fixture\n"})
			fixtureGit(t, p, "merge", "-q", "--no-edit", "main")
		}},
		{name: "a base that is gone", noTarget: true, base: "gone", do: func(t *testing.T, p Project) {
			onMain(t, p, map[string]string{"other.go": "package fixture\n"})
			fixtureGit(t, p, "merge", "-q", "--no-edit", "main")
		}, want: []string{"other.go"}, note: `base "gone" is not a commit`},
		{name: "the remote's default branch", noTarget: true, do: func(t *testing.T, p Project) {
			onMain(t, p, map[string]string{"other.go": "package fixture\n"})
			fixtureGit(t, p, "merge", "-q", "--no-edit", "main")
			fixtureGit(t, p, "update-ref", "refs/remotes/origin/main", "main")
			fixtureGit(t, p, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := carryProject(t)
			if tc.noTarget {
				p.Target = ""
			}
			reviewed := carryRevision(t, p, "HEAD")
			tc.do(t, p)
			if out, err := exec.Command("git", "-C", p.Root, "rev-parse", "--verify", "-q", "refs/tags/reviewed").Output(); err == nil {
				reviewed = strings.TrimSpace(string(out))
			}
			got, err := ChangesSince(t.Context(), p, tc.base, reviewed)
			if err != nil || !slices.Equal(got.Files, tc.want) {
				t.Fatalf("changes = %+v, %v; want %q", got, err, tc.want)
			}
			if notes := strings.Join(got.Notes, "\n"); (tc.note == "") != (notes == "") || !strings.Contains(notes, tc.note) {
				t.Fatalf("notes %q lack %q", notes, tc.note)
			}
		})
	}

	t.Run("a rebased branch", func(t *testing.T) {
		p := carryProject(t)
		reviewed := carryRevision(t, p, "HEAD")
		fixtureGit(t, p, "commit", "-q", "--amend", "-m", "rewritten")
		if _, err := ChangesSince(t.Context(), p, "", reviewed); err == nil || !strings.Contains(err.Error(), "no longer contains revision "+reviewed) {
			t.Fatalf("a rewritten branch: %v", err)
		}
	})
}

// A fast-forward puts the target branch on the change's own line; where it was
// before says that the merge was one of the target branch.
func TestChangesSinceKnowsTheTargetBeforeAFastForward(t *testing.T) {
	p := carryProject(t)
	reviewed := carryRevision(t, p, "HEAD")
	onMain(t, p, map[string]string{"other.go": "package fixture\n"})
	before := carryRevision(t, p, "main")
	fixtureGit(t, p, "merge", "-q", "--no-edit", "main")
	fixtureGit(t, p, "switch", "-q", "main")
	fixtureGit(t, p, "merge", "-q", "--ff-only", "feature")
	if got, err := ChangesSince(t.Context(), p, "", reviewed); err != nil || !slices.Equal(got.Files, []string{"other.go"}) {
		t.Fatalf("without the earlier target: %+v, %v", got, err)
	}
	p.TargetBefore = before
	if got, err := ChangesSince(t.Context(), p, "", reviewed); err != nil || len(got.Files) != 0 {
		t.Fatalf("with the earlier target: %+v, %v", got, err)
	}
}

// The project may be a directory of its repository: only what lies in it
// counts, by its path there.
func TestChangesSinceInASubdirectory(t *testing.T) {
	p := carryProject(t)
	top := p
	put(t, top.Root, "app/value.txt", "ours\n")
	put(t, top.Root, "outside.txt", "ours\n")
	carryCommit(t, top, "two places")
	reviewed := carryRevision(t, top, "HEAD")
	onMain(t, top, map[string]string{"app/value.txt": "theirs\n", "outside.txt": "theirs\n", "app/other.txt": "theirs\n"})
	if err := exec.Command("git", "-C", top.Root, "merge", "-q", "main").Run(); err == nil {
		t.Fatal("the fixture's merge has no conflict")
	}
	put(t, top.Root, "app/value.txt", "both\n")
	put(t, top.Root, "outside.txt", "both\n")
	carryCommit(t, top, "merge main")
	p.Root = filepath.Join(top.Root, "app")
	if got, err := ChangesSince(t.Context(), p, "", reviewed); err != nil || !slices.Equal(got.Files, []string{"value.txt"}) {
		t.Fatalf("changes in app = %+v, %v", got, err)
	}
}

// An approval outlives a clean merge, also one that brings in another quality
// policy, but only when it was recorded on committed content (AC-016).
func TestReviewApprovalOutlivesACleanMerge(t *testing.T) {
	approve := func(t *testing.T, p Project) *ReviewApproval {
		t.Helper()
		put(t, p.Root, p.ReportPath, approvedReview)
		c := mustLoadQualityContract(t, p)
		subject, err := CurrentReviewSubject(t.Context(), p, c)
		if err != nil {
			t.Fatal(err)
		}
		v, err := CurrentReviewVerdict(p)
		if err != nil {
			t.Fatal(err)
		}
		a := &ReviewApproval{Subject: subject, Verdict: v.Digest(), At: time.Unix(1_800_000_000, 0).UTC()}
		a.Revision, a.Committed = CommittedRevision(t.Context(), p, c)
		return a
	}
	check := func(t *testing.T, p Project, a *ReviewApproval) error {
		t.Helper()
		return ValidateContentReview(t.Context(), p, mustLoadQualityContract(t, p), a)
	}
	t.Run("clean", func(t *testing.T) {
		p := carryProject(t)
		a := approve(t, p)
		if !a.Committed || a.Revision == "" {
			t.Fatalf("approval of committed content = %+v", a)
		}
		onMain(t, p, map[string]string{"other.go": "package fixture\n", PolicyPath: strings.Replace(policyFixture, "timeout_seconds: ", "timeout_seconds: 1", 1)})
		fixtureGit(t, p, "merge", "-q", "--no-edit", "main")
		if err := check(t, p, a); err != nil {
			t.Fatalf("a clean merge ended the approval: %v", err)
		}
		// The change's own promises are not what a merge brings in.
		editQualityInput(t, p, p.SpecPath, func(text string) string { return text + "\n- One more promise.\n" })
		requireQualityError(t, check(t, p, a), "the spec, the task cards or the quality policy changed")
	})
	t.Run("an edit on top", func(t *testing.T) {
		p := carryProject(t)
		a := approve(t, p)
		onMain(t, p, map[string]string{"other.go": "package fixture\n"})
		fixtureGit(t, p, "merge", "-q", "--no-edit", "main")
		put(t, p.Root, "own.go", "package fixture\n\n// edited\n")
		requireQualityError(t, check(t, p, a), "changed since revision "+a.Revision+": own.go")
	})
	t.Run("uncommitted when reviewed", func(t *testing.T) {
		p := carryProject(t)
		put(t, p.Root, "own.go", "package fixture\n\n// edited\n")
		a := approve(t, p)
		if a.Committed {
			t.Fatal("uncommitted content was recorded as committed")
		}
		fixtureGit(t, p, "checkout", "-q", "--", "own.go")
		requireQualityError(t, check(t, p, a), "uncommitted content")
	})
	t.Run("committed after the review", func(t *testing.T) {
		p := carryProject(t)
		put(t, p.Root, "own.go", "package fixture\n\n// edited\n")
		a := approve(t, p)
		carryCommit(t, p, "the reviewed edit")
		c := mustLoadQualityContract(t, p)
		run := RunRecord{Snapshot: Snapshot{Revision: carryRevision(t, p, "HEAD")}}
		if same := a.ProvenBy(t.Context(), p, c, run); same != a {
			t.Fatalf("a run on uncommitted content proved the approval: %+v", same)
		}
		run.Committed = true
		proven := a.ProvenBy(t.Context(), p, c, run)
		if !proven.Committed || proven.Revision != run.Snapshot.Revision || a.Committed {
			t.Fatalf("the approval's commit was not noted: %+v", proven)
		}
		onMain(t, p, map[string]string{"other.go": "package fixture\n"})
		fixtureGit(t, p, "merge", "-q", "--no-edit", "main")
		if err := check(t, p, proven); err != nil {
			t.Fatalf("a clean merge ended the approval: %v", err)
		}
		if still := a.ProvenBy(t.Context(), p, c, run); still != a {
			t.Fatalf("a run on other content proved the approval: %+v", still)
		}
	})
	t.Run("outside Git", func(t *testing.T) {
		p := carryProject(t)
		if err := os.RemoveAll(filepath.Join(p.Root, ".git")); err != nil {
			t.Fatal(err)
		}
		a := approve(t, p)
		if a.Committed || a.Revision != "" {
			t.Fatalf("approval outside Git = %+v", a)
		}
		if err := check(t, p, a); err != nil {
			t.Fatal(err)
		}
		put(t, p.Root, "own.go", "package fixture\n\n// edited\n")
		requireQualityError(t, check(t, p, a), "records no Git revision")
	})
}
