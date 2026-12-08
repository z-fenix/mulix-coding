package scaffold

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRuntimeArtifactPolicy_StandardSddFilesOnly(t *testing.T) {
	for _, host := range []Host{HostClaude, HostCodex} {
		t.Run(string(host), func(t *testing.T) {
			root, skills := ledgerFixture(t, host)
			stateBefore := readProjectFile(t, root, ".mulix/.runtime/001-ledger/state.yaml")
			base := ledgerCommand(t, root, "git", "rev-parse", "HEAD")
			ledgerCommand(t, root, "bash", skills+"/executing-plans/scripts/task-start", ledgerPlan, "1")
			if err := os.WriteFile(filepath.Join(root, "implementation.txt"), []byte("implementation\n"), 0600); err != nil {
				t.Fatal(err)
			}
			ledgerCommand(t, root, "git", "add", "implementation.txt")
			ledgerCommand(t, root, "git", "-c", "user.name=ledger", "-c", "user.email=ledger@example.com", "commit", "-q", "-m", "implement fixture")
			ledgerCommand(t, root, "bash", skills+"/executing-plans/scripts/task-done", ledgerPlan, "1", base, "--", "printf", "pass\n")
			if err := os.WriteFile(filepath.Join(root, ledgerWorkspace, "task-1-report.md"), []byte("RED: fixture failing test before implementation\nGREEN: printf pass -> pass\n"), 0600); err != nil {
				t.Fatal(err)
			}
			out := ledgerCommand(t, root, "bash", skills+"/subagent-driven-development/scripts/review-package", ledgerPlan, base, "HEAD")
			diffs, err := filepath.Glob(filepath.Join(root, ledgerWorkspace, "review-*.diff"))
			if err != nil || len(diffs) != 1 || !strings.Contains(filepath.ToSlash(out), "/sdd/tasks/"+filepath.Base(diffs[0])) {
				t.Fatalf("review package was not produced at its reported path: %v %v %s", diffs, err, out)
			}
			if !strings.Contains(readProjectFile(t, root, filepath.Join(ledgerWorkspace, filepath.Base(diffs[0]))), "implementation.txt") {
				t.Fatal("review package omitted the actual change")
			}
			entries, err := os.ReadDir(filepath.Join(root, ledgerWorkspace))
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, entry := range entries {
				got = append(got, entry.Name())
			}
			want := []string{"plan-path", "progress.md", "task-1-brief.md", "task-1-report.md", "task-1-tests.log", filepath.Base(diffs[0])}
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Fatalf("nonstandard SDD artifacts: got %v, want %v", got, want)
			}
			if readProjectFile(t, root, ".mulix/.runtime/001-ledger/sdd/.gitignore") != "*\n" {
				t.Fatal("SDD workspace lost its native ignore file")
			}
			if after := readProjectFile(t, root, ".mulix/.runtime/001-ledger/state.yaml"); after != stateBefore {
				t.Fatal("execution helpers changed CLI-owned state")
			}
			entries, err = os.ReadDir(filepath.Join(root, ".mulix", ".runtime", "001-ledger"))
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range entries {
				if entry.IsDir() && entry.Name() != "sdd" && entry.Name() != "specs" {
					t.Fatalf("unexpected retained runtime directory: %s", entry.Name())
				}
			}
		})
	}
}

func worktreeReviewBaseline(t *testing.T, root string) string {
	t.Helper()
	// Detached maintenance can outlive the temporary repository.
	ledgerCommand(t, root, "git", "config", "maintenance.auto", "false")
	ledgerCommand(t, root, "git", "config", "core.autocrlf", "false")
	// Include the synthetic installation in BASE, so only deliberate edits
	// show up in the review inventory.
	ledgerCommand(t, root, "git", "add", "-A")
	ledgerCommand(t, root, "git", "-c", "user.name=ledger", "-c", "user.email=ledger@example.invalid", "commit", "-qm", "review fixture baseline")
	return ledgerCommand(t, root, "git", "rev-parse", "HEAD")
}

func worktreeReviewStatus(t *testing.T, root string) string {
	t.Helper()
	return ledgerCommand(t, root, "git", "--no-optional-locks", "status", "--porcelain=v1", "--branch", "--untracked-files=all")
}

func TestInlineReviewRequiresExplicitScope(t *testing.T) {
	root, scripts, s := issueExecutorFixture(t)
	writeProjectFile(t, root, "other.txt", "original non-delivery content\n")
	base := worktreeReviewBaseline(t, root)
	writeProjectFile(t, root, "other.txt", "unrelated uncommitted fixture text\n")
	cmd := exec.Command("bash", scripts+"/review-package", "--worktree", s.TasksDir, base, "HEAD")
	cmd.Dir, cmd.Env = root, scriptEnv("")
	out, err := cmd.CombinedOutput()
	if err == nil {
		matches, _ := filepath.Glob(filepath.Join(root, ".mulix/.runtime/native/sdd/issues/review-*.worktree.diff"))
		leaked := len(matches) == 1 && strings.Contains(readProjectFile(t, root, strings.TrimPrefix(matches[0], root+string(filepath.Separator))), "+unrelated uncommitted fixture text")
		t.Fatalf("unscoped review produced a package; included unrelated fixture content: %v\n%s", leaked, out)
	}
	if !strings.Contains(string(out), "explicit review scope") {
		t.Fatalf("missing scope not explained: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(root, ".mulix/.runtime/native/sdd")); !os.IsNotExist(err) {
		t.Fatalf("scope refusal touched the execution workspace: %v", err)
	}
}

func TestInlineReviewRefusesMixedWorkspace(t *testing.T) {
	for _, kind := range []string{"tracked", "untracked", "index only", "rename source", "reverted to base"} {
		t.Run(kind, func(t *testing.T) {
			root, scripts, s := issueExecutorFixture(t)
			const private = "off-scope fixture content"
			writeProjectFile(t, root, "delivery.txt", "before\n")
			if kind != "untracked" {
				writeProjectFile(t, root, "other.txt", "previous non-delivery contents\n")
			}
			base := worktreeReviewBaseline(t, root)
			writeProjectFile(t, root, "delivery.txt", "intended delivery\n")
			paths := []string{"delivery.txt"}
			switch kind {
			case "rename source":
				ledgerCommand(t, root, "git", "mv", "--", "other.txt", "renamed.txt")
				paths = append(paths, "renamed.txt")
			case "reverted to base":
				writeProjectFile(t, root, "other.txt", "different committed content\n")
				ledgerCommand(t, root, "git", "add", "--", "other.txt")
				ledgerCommand(t, root, "git", "-c", "user.name=ledger", "-c", "user.email=ledger@example.invalid", "commit", "-qm", "another committed change")
				writeProjectFile(t, root, "other.txt", "previous non-delivery contents\n")
				ledgerCommand(t, root, "git", "add", "--", "other.txt")
			default:
				writeProjectFile(t, root, "other.txt", private+"\n")
				if kind == "index only" {
					ledgerCommand(t, root, "git", "add", "--", "other.txt")
					writeProjectFile(t, root, "other.txt", "previous non-delivery contents\n")
				}
			}
			before := worktreeReviewStatus(t, root)
			index := readProjectFile(t, root, ".git/index")
			args := append([]string{scripts + "/review-package", "--worktree", s.TasksDir, base, "HEAD", "--"}, paths...)
			cmd := exec.Command("bash", args...)
			cmd.Dir, cmd.Env = root, scriptEnv("")
			out, err := cmd.CombinedOutput()
			if err == nil || !strings.Contains(string(out), "outside review scope: other.txt") || strings.Contains(string(out), private) {
				t.Fatalf("did not refuse the out-of-scope path without copying its content: %v\n%s", err, out)
			}
			if _, err := os.Stat(filepath.Join(root, ".mulix/.runtime/native/sdd")); !os.IsNotExist(err) {
				t.Fatalf("mixed-workspace refusal created SDD output: %v", err)
			}
			if after := worktreeReviewStatus(t, root); after != before || readProjectFile(t, root, ".git/index") != index {
				t.Fatalf("scope refusal changed Git or the checkout: %q → %q", before, after)
			}
		})
	}
}

func TestInlineReviewRefusesPathsHiddenByIndexFlags(t *testing.T) {
	for _, flag := range []string{"--assume-unchanged", "--skip-worktree"} {
		t.Run(flag, func(t *testing.T) {
			root, scripts, s := issueExecutorFixture(t)
			writeProjectFile(t, root, "other.txt", "baseline\n")
			base := worktreeReviewBaseline(t, root)
			ledgerCommand(t, root, "git", "update-index", flag, "--", "other.txt")
			writeProjectFile(t, root, "other.txt", "an actual edit hidden from git diff\n")
			cmd := exec.Command("bash", "-O", "nocasematch", scripts+"/review-package", "--worktree", s.TasksDir, base, "HEAD", "--")
			cmd.Dir, cmd.Env = root, scriptEnv("")
			out, err := cmd.CombinedOutput()
			if err == nil || !strings.Contains(string(out), "cannot inspect tracked path: other.txt") {
				t.Fatalf("an incomplete candidate was not refused: %v\n%s", err, out)
			}
		})
	}
}

func TestInlineReviewRefusesInputsGitMayNotShow(t *testing.T) {
	for _, name := range []string{"normalization", "ignored Go input", "declared ignored input"} {
		t.Run(name, func(t *testing.T) {
			root, scripts, s := issueExecutorFixture(t)
			var path, contents, reason string
			args := []string{"--"}
			switch name {
			case "normalization":
				path, contents, reason = "shell.sh", "#!/bin/sh\r\nprintf 'fixture'\r\n", "normalized working bytes: shell.sh"
				writeProjectFile(t, root, ".gitattributes", "shell.sh text eol=lf\n")
				writeProjectFile(t, root, path, strings.ReplaceAll(contents, "\r\n", "\n"))
			case "ignored Go input":
				path, contents, reason = "generated.go", "package fixture\n", "ignored candidate input: generated.go"
				writeProjectFile(t, root, ".gitignore", "/generated.go\n")
			case "declared ignored input":
				path, contents, reason = "picked.txt", "intended content\n", "ignored candidate input: picked.txt"
				writeProjectFile(t, root, ".gitignore", "/picked.txt\n")
				args = append(args, path)
			}
			base := worktreeReviewBaseline(t, root)
			writeProjectFile(t, root, path, contents)
			cmd := exec.Command("bash", append([]string{scripts + "/review-package", "--worktree", s.TasksDir, base, "HEAD"}, args...)...)
			cmd.Dir, cmd.Env = root, scriptEnv("")
			out, err := cmd.CombinedOutput()
			if err == nil || !strings.Contains(string(out), reason) {
				t.Fatalf("possible omitted bytes were not refused: %v\n%s", err, out)
			}
		})
	}
}

func TestInlineReviewKeepsLegacyExplicitOutputOutsideCandidate(t *testing.T) {
	root, skills := ledgerFixture(t, HostClaude)
	script := skills + "/subagent-driven-development/scripts/review-package"
	writeProjectFile(t, root, "delivery.txt", "before\n")
	base := worktreeReviewBaseline(t, root)
	writeProjectFile(t, root, "delivery.txt", "actual delivery\n")
	out := filepath.ToSlash(filepath.Join(t.TempDir(), "review.diff"))
	ledgerCommand(t, root, "bash", script, "--worktree", ledgerPlan, base, "HEAD", out, "--", "delivery.txt")
	data, err := os.ReadFile(out)
	if err != nil || !strings.Contains(string(data), "+actual delivery") {
		t.Fatalf("legacy explicit output did not contain the candidate: %v", err)
	}
	cmd := exec.Command("bash", script, "--worktree", ledgerPlan, base, "HEAD", "delivery.txt", "--", "delivery.txt")
	cmd.Dir, cmd.Env = root, scriptEnv("")
	message, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(message), "outside the Git worktree") || readProjectFile(t, root, "delivery.txt") != "actual delivery\n" {
		t.Fatalf("legacy explicit output could overwrite the candidate: %v\n%s", err, message)
	}
}

func TestInlineReviewIncludesUncommittedDeliveryWithoutChangingGit(t *testing.T) {
	root, scripts, s := issueExecutorFixture(t)
	writeProjectFile(t, root, "updated.txt", "before working review\n")
	writeProjectFile(t, root, "removed.txt", "retired delivery content\n")
	base := worktreeReviewBaseline(t, root)
	ledgerCommand(t, root, sessionTestBin, "state", "set", "execution_method", "inline")
	writeProjectFile(t, root, s.ReportPath, "local verification prose, not delivered\n")
	writeProjectFile(t, root, "updated.txt", "an intermediate staged version\n")
	writeProjectFile(t, root, "staged-new.txt", "staged delivery content\n")
	ledgerCommand(t, root, "git", "add", "--", "staged-new.txt", "updated.txt")
	writeProjectFile(t, root, "updated.txt", "actual working review\n")
	if err := os.Remove(filepath.Join(root, "removed.txt")); err != nil {
		t.Fatal(err)
	}
	writeProjectFile(t, root, "removed.txt/replacement.txt", "replacement at a scoped child path\n")
	writeProjectFile(t, root, "new [notes].txt", "new untracked delivery content\n")
	writeProjectFile(t, root, ".git/info/exclude", "/fixture-local.txt\n")
	writeProjectFile(t, root, "fixture-local.txt", "unrelated ignored output\n")
	before := worktreeReviewStatus(t, root)
	index := readProjectFile(t, root, ".git/index")
	// Git changes the case of its status byte for assume-unchanged entries.
	ledgerCommand(t, root, "bash", "-O", "nocasematch", scripts+"/review-package", "--worktree", s.TasksDir, base, "HEAD", "--", "updated.txt", "removed.txt", "removed.txt/replacement.txt", "staged-new.txt", "new [notes].txt")
	scratch := ledgerCommand(t, root, "bash", scripts+"/sdd-workspace", "--scratch", s.TasksDir)
	diffs, err := filepath.Glob(filepath.Join(scratch, "review-*.worktree.diff"))
	if err != nil || len(diffs) != 1 {
		t.Fatalf("worktree review package missing: %v %v", diffs, err)
	}
	contents, err := os.ReadFile(diffs[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"+actual working review", "-retired delivery content", "+replacement at a scoped child path", "+staged delivery content", "new [notes].txt", "+new untracked delivery content"} {
		if !strings.Contains(string(contents), want) {
			t.Errorf("review package omitted %q", want)
		}
	}
	for _, excluded := range []string{"an intermediate staged version", "unrelated ignored output", "/state.yaml", "local verification prose, not delivered"} {
		if strings.Contains(string(contents), excluded) {
			t.Errorf("review package included content outside the on-disk candidate: %q", excluded)
		}
	}
	if after := worktreeReviewStatus(t, root); after != before || readProjectFile(t, root, ".git/index") != index {
		t.Fatalf("review changed the index, refs, or worktree: %q → %q", before, after)
	}
	if head := ledgerCommand(t, root, "git", "rev-parse", "HEAD"); head != base {
		t.Fatal("review created a commit")
	}
}

func TestInlineReviewPreservesEarlierPackage(t *testing.T) {
	root, scripts, s := issueExecutorFixture(t)
	base := worktreeReviewBaseline(t, root)
	const first = "original reviewed bytes"
	const revised = "new version of the delivery"
	writeProjectFile(t, root, "note.txt", first+"\n")
	args := []string{scripts + "/review-package", "--worktree", s.TasksDir, base, "HEAD", "--", "note.txt"}
	ledgerCommand(t, root, "bash", args...)
	pattern := filepath.Join(ledgerCommand(t, root, "bash", scripts+"/sdd-workspace", "--scratch", s.TasksDir), "review-*.worktree.diff")
	if runtime, _ := filepath.Glob(filepath.Join(root, ".mulix/.runtime/native/sdd/issues/review-*")); len(runtime) != 0 {
		t.Fatalf("a native review package was written to the runtime workspace: %v", runtime)
	}
	old, err := filepath.Glob(pattern)
	if err != nil || len(old) != 1 {
		t.Fatalf("expected one owner package: %v %v", old, err)
	}
	writeProjectFile(t, root, "note.txt", revised+"\n")
	ledgerCommand(t, root, "bash", args...)
	matches, err := filepath.Glob(pattern)
	if err != nil || len(matches) != 2 {
		t.Fatalf("the revised candidate replaced its historical package: %v %v", matches, err)
	}
	for _, path := range matches {
		contents, err := os.ReadFile(path)
		want := revised
		if path == old[0] {
			want = first
		}
		if err != nil || !strings.Contains(string(contents), "+"+want) {
			t.Fatalf("wrong contents in versioned review package %q: %v", path, err)
		}
	}
}

func TestRuntimeArtifactPolicy_UpdatePreservesLegacyRuntime(t *testing.T) {
	for _, host := range []Host{HostClaude, HostCodex} {
		t.Run(string(host), func(t *testing.T) {
			root, skills := ledgerFixture(t, host)
			ledgerCommand(t, root, "bash", skills+"/subagent-driven-development/scripts/sdd-workspace", ledgerPlan)
			history := map[string]string{
				".mulix/.runtime/.gitignore":                                       "# historical ignore file\r\n*/brainstorm/\r\n/_shared/\r\n",
				".mulix/.runtime/001-ledger/brainstorm/old/.last-token":            "private-old-token\n",
				".mulix/.runtime/001-ledger/verification/old.log":                  "historical verification\n",
				".mulix/.runtime/001-ledger/migrations/manifest.json":              "{\"historical\":true}\n",
				".mulix/.runtime/_shared/diagnosing-superpowers/session/report.md": "historical diagnosis\n",
				ledgerWorkspace + "/progress.md":                                   "# SDD ledger — plan: " + ledgerPlan + "\r\nTask 1: complete (legacy)\r\nRuling: retain original bytes",
			}
			for rel, text := range history {
				file := filepath.Join(root, filepath.FromSlash(rel))
				if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte(text), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := Init(InitOptions{Root: root, Hosts: []Host{host}}); err != nil {
				t.Fatal(err)
			}
			result, err := Update(UpdateOptions{Root: root})
			if err != nil || result.NeedsAttention() {
				t.Fatalf("update: %+v %v", result, err)
			}
			ledgerCommand(t, root, "bash", skills+"/subagent-driven-development/scripts/progress-init", ledgerPlan)
			for rel, want := range history {
				if got := readProjectFile(t, root, rel); got != want {
					t.Errorf("history changed in %s: %q != %q", rel, got, want)
				}
			}
			ledgerCommand(t, root, "git", "check-ignore", "-q", ".mulix/.runtime/001-ledger/brainstorm/old/.last-token")
			ledgerCommand(t, root, "git", "check-ignore", "-q", ".mulix/.runtime/_shared/diagnosing-superpowers/session/report.md")
		})
	}
}
