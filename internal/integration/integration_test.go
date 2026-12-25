package integration_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/integration"
)

const deliveryBranch = "release/stable"
const deliveryRef = "refs/heads/" + deliveryBranch

// Fixture construction uses Git directly, not the integration or gitread helpers.
func git(t *testing.T, root string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", root, "-c", "maintenance.auto=false"}, args...)...)
	for _, entry := range cmd.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if !strings.HasPrefix(strings.ToUpper(key), "GIT_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_ALLOW_PROTOCOL=",
		"GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=author@example.invalid",
		"GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=committer@example.invalid")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func deliveryRepo(t *testing.T) (root, before string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root = filepath.Join(t.TempDir(), "delivery repo")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	git(t, root, "init", "-q", "--template=", "--object-format=sha1", "-b", deliveryBranch)
	git(t, root, "commit", "-qm", "delivery baseline", "--allow-empty")
	return root, git(t, root, "rev-parse", "HEAD")
}

func preparedLocalCandidate(oid, before string, adopted bool) *integration.Candidate {
	return &integration.Candidate{
		OID: oid, BeforeOID: before, Adopted: adopted, ReceiptID: strings.Repeat("c", 32),
		Checkout: strings.Repeat("a", 64), Contract: strings.Repeat("b", 64), Tests: strings.Repeat("c", 64),
	}
}

func TestLocalTargetPinsExactRefAndRepository(t *testing.T) {
	root, tip := deliveryRepo(t)
	repo, err := filepath.EvalSymlinks(filepath.Join(root, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	want := integration.Target{Kind: "local", BaseRef: deliveryRef, Repository: repo}
	for _, base := range []string{deliveryBranch, deliveryRef} {
		got, err := integration.NewTarget(t.Context(), root, "local", base, "", "")
		if err != nil || got != want {
			t.Fatalf("NewTarget(%q) = %+v, %v; want %+v", base, got, err, want)
		}
	}

	// A linked worktree has its own HEAD but shares the pinned repository.
	linked := filepath.Join(t.TempDir(), "linked checkout")
	git(t, root, "worktree", "add", "-q", "--detach", linked, tip)
	git(t, linked, "commit", "-qm", "not delivered", "--allow-empty")
	if got, err := want.LocalTip(t.Context(), linked); err != nil || got != tip {
		t.Fatalf("LocalTip in linked worktree = %q, %v; want pinned branch %s", got, err, tip)
	}

	other, _ := deliveryRepo(t) // A separate repository with the same branch name.
	if got, err := want.LocalTip(t.Context(), other); got != "" || err == nil || !strings.Contains(err.Error(), "not the pinned local target") {
		t.Fatalf("LocalTip in another repository = %q, %v; want repository mismatch", got, err)
	}
}

func TestLocalTargetRejectsBranchAliases(t *testing.T) {
	root, tip := deliveryRepo(t)
	target, err := integration.NewTarget(t.Context(), root, "local", deliveryRef, "", "")
	if err != nil {
		t.Fatal(err)
	}
	git(t, root, "switch", "-q", "-c", "candidate")
	git(t, root, "update-ref", "-d", deliveryRef)

	assertMissingExactBranch := func(t *testing.T) {
		t.Helper()
		if got, err := integration.NewTarget(t.Context(), root, "local", deliveryRef, "", ""); got != (integration.Target{}) || err == nil || !strings.Contains(err.Error(), "not a local commit ref") {
			t.Fatalf("NewTarget = %+v, %v; want rejection of non-exact branch", got, err)
		}
		// The previously pinned target must be checked again, not accepted from saved state.
		s := integration.State{Target: target, Candidate: preparedLocalCandidate(tip, "", true)}
		if got, err := s.IntegratedLocalResult(t.Context(), root); got != "" || err == nil || !strings.Contains(err.Error(), "cannot read pinned target ref") {
			t.Fatalf("IntegratedLocalResult = %q, %v; want rejection of non-exact branch", got, err)
		}
	}

	t.Run("tag that resolves under Git DWIM", func(t *testing.T) {
		git(t, root, "tag", deliveryRef, tip)
		assertMissingExactBranch(t)
		git(t, root, "tag", "-d", deliveryRef)
	})
	t.Run("symbolic branch pointing to a commit", func(t *testing.T) {
		git(t, root, "symbolic-ref", deliveryRef, "refs/heads/candidate")
		assertMissingExactBranch(t)
	})
}

func TestNewTargetRejectsInvalidSelections(t *testing.T) {
	for _, tc := range []struct{ name, kind, base, host, project, why string }{
		{"revision expression", "local", "main~1", "", "", "exact target branch"},
		{"unsupported target", "markdown", "main", "", "", "must be local, github, or gitlab"},
		{"local with forge host", "local", "main", "example.invalid", "", "cannot have a forge host or project"},
		{"local with forge project", "local", "main", "", "group/repo", "cannot have a forge host or project"},
		{"forge without host", "github", "main", "", "group/repo", "valid hostname"},
		{"missing worktree", "local", "main", "", "", "local Git worktree is required"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			missing := filepath.Join(t.TempDir(), "no such worktree")
			ctx := t.Context()
			if tc.kind == "github" {
				// Guarantee this validation test cannot launch a forge CLI.
				canceled, cancel := context.WithCancel(ctx)
				cancel()
				ctx = canceled
			}
			got, err := integration.NewTarget(ctx, missing, tc.kind, tc.base, tc.host, tc.project)
			if got != (integration.Target{}) || err == nil || !strings.Contains(err.Error(), tc.why) {
				t.Fatalf("NewTarget = %+v, %v; want no target and error about %q", got, err, tc.why)
			}
		})
	}
}

func TestLocalIntegrationRequiresBothPreMergeAndCandidateAncestry(t *testing.T) {
	root, before := deliveryRepo(t)
	target, err := integration.NewTarget(t.Context(), root, "local", deliveryBranch, "", "")
	if err != nil {
		t.Fatal(err)
	}
	tree := git(t, root, "rev-parse", "HEAD^{tree}")
	// Two independent children of the baseline, then a two-parent merge. All
	// trees are identical: presence of the exact commit, not its bytes, is the proof.
	candidate := git(t, root, "commit-tree", tree, "-p", before, "-m", "verified delivery")
	other := git(t, root, "commit-tree", tree, "-p", before, "-m", "independent target work")
	merge := git(t, root, "commit-tree", tree, "-p", other, "-p", candidate, "-m", "merge delivery")
	beside := git(t, root, "commit-tree", tree, "-p", before, "-m", "another change")
	later := git(t, root, "commit-tree", tree, "-p", git(t, root, "commit-tree", tree, "-p", merge, "-p", beside, "-m", "merge another change"), "-m", "later work")
	ahead := git(t, root, "commit-tree", tree, "-p", candidate, "-p", beside, "-m", "merge another change")
	git(t, root, "switch", "-q", "-c", "candidate", candidate)
	missing := strings.Repeat("f", 40) // Exact-looking but no such object in the fixture.

	for _, tc := range []struct {
		name, tip, recordedBefore, prepared, want, why string
		adopted, gitError                              bool
	}{
		{name: "no preparation", tip: merge, why: "prepare the verified integration candidate"},
		{name: "ordinary fast-forward", tip: candidate, recordedBefore: before, prepared: candidate, want: candidate},
		{name: "ordinary merge reports merge OID", tip: merge, recordedBefore: other, prepared: candidate, want: merge},
		{name: "unchanged base", tip: before, recordedBefore: before, prepared: candidate, why: "not advanced"},
		{name: "already on an unchanged base without adoption", tip: candidate, recordedBefore: candidate, prepared: candidate, why: "not advanced"},
		{name: "advanced without candidate", tip: other, recordedBefore: before, prepared: candidate, why: "has not entered"},
		{name: "candidate present after target rewind", tip: candidate, recordedBefore: other, prepared: candidate, why: "not advanced"},
		{name: "adopt existing merge", tip: merge, prepared: candidate, adopted: true, want: merge},
		{name: "target moved on after the merge", tip: later, recordedBefore: other, prepared: candidate, want: merge},
		{name: "target moved on after a fast-forward", tip: ahead, recordedBefore: before, prepared: candidate, want: candidate},
		{name: "cannot adopt unmerged candidate", tip: other, prepared: candidate, adopted: true, why: "has not entered"},
		{name: "missing recorded base object", tip: merge, recordedBefore: missing, prepared: candidate, gitError: true},
		{name: "missing candidate object", tip: merge, recordedBefore: other, prepared: missing, gitError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			git(t, root, "update-ref", deliveryRef, tc.tip)
			s := integration.State{Target: target}
			if tc.prepared != "" {
				s.Candidate = preparedLocalCandidate(tc.prepared, tc.recordedBefore, tc.adopted)
			}
			got, err := s.IntegratedLocalResult(t.Context(), root)
			var gitErr *exec.ExitError
			switch {
			case tc.gitError:
				if got != "" || !errors.As(err, &gitErr) {
					t.Fatalf("IntegratedLocalResult = %q, %v; want Git object lookup failure", got, err)
				}
			case tc.why != "":
				if got != "" || err == nil || !strings.Contains(err.Error(), tc.why) {
					t.Fatalf("IntegratedLocalResult = %q, %v; want rejection about %q", got, err, tc.why)
				}
			default:
				if got != tc.want || err != nil {
					t.Fatalf("IntegratedLocalResult = %q, %v; want exact result %s", got, err, tc.want)
				}
			}
		})
	}
}

// One push may bring in several requests. Which commit took in each is what
// Git shows on the target branch; another answer of the forge is kept beside it,
// and stands in only where Git cannot find the candidate (AC-021).
func TestForgeResultIsWhereGitShowsTheCandidateEntered(t *testing.T) {
	root, before := deliveryRepo(t)
	tree := git(t, root, "rev-parse", "HEAD^{tree}")
	commit := func(message string, parents ...string) string {
		args := []string{"commit-tree", tree, "-m", message}
		for _, p := range parents {
			args = append(args, "-p", p)
		}
		return git(t, root, args...)
	}
	first, second := commit("first change", before), commit("second change", before)
	mergeFirst := commit("merge first", before, first)
	mergeSecond := commit("merge second", mergeFirst, second)
	tip := commit("later work", mergeSecond)
	squashed := commit("squashed", before)
	other := commit("never delivered", before)

	for _, tc := range []struct {
		name, candidate, tip, reported, want, forge, why string
	}{
		{name: "first of one push", candidate: first, tip: mergeSecond, reported: mergeFirst, want: mergeFirst},
		{name: "second of one push", candidate: second, tip: mergeSecond, reported: mergeSecond, want: mergeSecond},
		{name: "target moved on", candidate: first, tip: tip, reported: mergeFirst, want: mergeFirst},
		{name: "forge names the push's last commit", candidate: first, tip: mergeSecond, reported: mergeSecond, want: mergeFirst, forge: mergeSecond},
		{name: "fast-forward", candidate: first, tip: first, reported: first, want: first},
		{name: "squash", candidate: second, tip: squashed, reported: squashed, want: squashed},
		{name: "neither is there", candidate: second, tip: mergeFirst, reported: other, why: "holds neither the candidate"},
		{name: "a result this clone lacks", candidate: second, tip: mergeFirst, reported: strings.Repeat("f", 40), why: "look for " + strings.Repeat("f", 40)},
		{name: "not prepared", tip: mergeFirst, reported: mergeFirst, why: "prepare the verified"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := integration.State{}
			if tc.candidate != "" {
				s.Candidate = &integration.Candidate{OID: tc.candidate}
			}
			var e integration.Evidence
			err := s.SetForgeResult(t.Context(), root, tc.tip, tc.reported, &e)
			if tc.why != "" {
				if err == nil || !strings.Contains(err.Error(), tc.why) {
					t.Fatalf("SetForgeResult = %v, want %q", err, tc.why)
				}
				if e != (integration.Evidence{}) {
					t.Fatalf("a refused result left %+v", e)
				}
				return
			}
			if err != nil || e.ResultOID != tc.want || e.ForgeOID != tc.forge {
				t.Fatalf("result %s, forge %q, %v; want %s and %q", e.ResultOID, e.ForgeOID, err, tc.want, tc.forge)
			}
		})
	}
}
