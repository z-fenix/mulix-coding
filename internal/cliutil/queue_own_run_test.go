package cliutil

import (
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/quality"
)

// In a project with a merge queue a change verifies only itself, says what it
// left to the queue in the report and for the PR (AC-010, AC-011), and its
// final run never stands for the full backstop (AC-012).
func TestAChangeOfAQueueProjectVerifiesItself(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	c := p.change("first", "", map[string]string{"tests/logic/first.t": "works is value.txt one\nother pass\n"}, "logic tests/logic/first.t::works")
	p.starts()
	var out string
	c.in(func() { out = qualityCommand(t, "verify") })
	starts := p.starts()
	if len(starts) != 2 || !strings.HasPrefix(starts[0], "checks run ") || !strings.HasSuffix(starts[0], " names=") || !strings.HasSuffix(starts[1], " shard= place= names=tests/logic/first.t::works") {
		t.Fatalf("verify started %q", starts)
	}
	note := "Named tests only: suite `logic`: 1 test(s) that the acceptance mapping names"
	if !strings.Contains(out, "note: "+note+"\n") {
		t.Fatalf("verify does not say what it left out:\n%s", out)
	}
	if prepared := c.deliver(); !strings.Contains(prepared, "- "+note+"\n") {
		t.Fatalf("prepare does not tell whoever merges:\n%s", prepared)
	}
	if s := c.state(); quality.FinalRunGap(t.Context(), s.QualityProject(c.root), quality.Policy{Queue: true}, s.FinalRun, s.Integration.Candidate.OID) == "" {
		t.Fatal("the change's own run stands for a run of every test")
	}
}

// A suite whose environment is missing needs no decision: its tests go to the
// queue, and the report and the PR name the criteria nobody tested yet
// (AC-011). Only the suites the change needs are asked for their environment.
func TestAMissingEnvironmentGoesToTheQueue(t *testing.T) {
	policy := queuePolicy(t, "") +
		"  - id: stack\n    command: " + treeCommand(t, "stack", "run") + "\n    cwd: .\n    format: json\n    timeout_seconds: 60\n    preflight: {command: " + treeCommand(t, "stack", "ready") + "}\n" +
		"  - id: other\n    command: " + treeCommand(t, "other", "run") + "\n    cwd: .\n    format: json\n    timeout_seconds: 60\n    preflight: {command: " + treeCommand(t, "other", "ready") + "}\n"
	p := newQueueProject(t, policy)
	c := p.change("first", "", map[string]string{"tests/stack/first.t": "works pass\n"}, "stack tests/stack/first.t::works")
	qualityCLIFile(t, p.trees, "fail-stack-ready", "")
	p.starts()
	prepared := c.deliver()
	starts := p.starts()
	if len(starts) != 2 || !strings.HasPrefix(starts[0], "stack ready ") || !strings.HasPrefix(starts[1], "checks run ") {
		t.Fatalf("verify started %q", starts)
	}
	for _, want := range []string{"- Left to the merge queue: suite `stack`: its environment is missing here: ", "- Left to the merge queue: suite `logic`: the acceptance mapping names none of its tests\n", "- Not tested yet: AC-001: the merge queue runs the tests that prove them\n"} {
		if !strings.Contains(prepared, want) {
			t.Fatalf("prepare lacks %q:\n%s", want, prepared)
		}
	}
	report := trackerRead(t, c.root+"/"+c.state().ReportPath)
	if !strings.Contains(report, "- AC-001: not tested yet (`stack` `tests/stack/first.t::works` not run, its suite is left to the merge queue)\n") {
		t.Fatalf("the report hides what is not tested:\n%s", report)
	}
}

// A change of such a project merges through the queue: into the branch on
// GitHub that base names, and nowhere else (AC-013).
func TestAQueueProjectDeliversOnlyThroughTheQueue(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	c := p.change("first", "", map[string]string{"tests/logic/first.t": "works pass\n"}, "logic tests/logic/first.t::works")
	c.refuses("the project has a merge queue, so no suite is owed", "owed", "accept", "--suite", "logic", "--reason", "no time")
	c.run("verify")
	c.run("state", "transition", "verify-pass")
	forge := []string{"--host", "tracker.example.test", "--project", "team/project"}
	c.refuses("never into a local branch; record it with mulix integration target github main", "integration", "target", "local", "main")
	c.refuses("which pushes to origin/main only, but this change targets develop", append([]string{"integration", "target", "github", "develop"}, forge...)...)
	c.refuses("proven for GitHub only; on GitLab remove queue: true", append([]string{"integration", "target", "gitlab", "main"}, forge...)...)
	c.run(append([]string{"integration", "target", "github", "main"}, forge...)...)

	policy := c.root + "/" + quality.PolicyPath
	text := trackerRead(t, policy)
	qualityCLIFile(t, c.root, quality.PolicyPath, strings.Replace(text, "base: origin/main", "base: main", 1))
	c.refuses(`its base "main" is a local branch; name the branch on the forge`, "integration", "prepare")
	qualityCLIFile(t, c.root, quality.PolicyPath, strings.Replace(text, "base: origin/main", "base: origin/gone", 1))
	c.refuses(`its base "origin/gone" names no branch this clone knows`, "integration", "prepare")
	qualityCLIFile(t, c.root, quality.PolicyPath, text)
	for url, is := range map[string]string{
		"https://gitlab.example.test/team/project.git":  "gitlab.example.test/team/project",
		"ssh://git@other.example.test/team/project.git": "other.example.test/team/project",
		"/srv/some/other/clone":                         "a path on this machine",
	} {
		p.git(p.root, "remote", "set-url", "--push", "origin", url)
		c.refuses("remote origin, which the merge queue pushes to, is "+is+", but the change's PR is in tracker.example.test/team/project", "integration", "prepare")
	}
	for _, url := range []string{"git@work-alias:team/project.git", "ssh://git@ssh.tracker.example.test:443/Team/Project.git", "https://tracker.example.test/team/project"} {
		p.git(p.root, "remote", "set-url", "--push", "origin", url)
		c.run(append([]string{"integration", "target", "github", "main"}, forge...)...)
	}
	p.git(p.root, "remote", "set-url", "--push", "origin", "git@tracker.example.test:someone/fork.git")
	c.refuses("remote origin, which the merge queue pushes to, is someone/fork, but the change's PR is in tracker.example.test/team/project", "integration", "prepare")
}

func TestRemoteProject(t *testing.T) {
	for url, want := range map[string]string{
		"git@github.com:team/project.git\n":          " team/project",
		"https://github.com/Team/Project":            "github.com Team/Project",
		"https://me:secret@git.example.com:8443/a/b": "git.example.com:8443 a/b",
		"ssh://git@github.com:22/team/project.git/":  "github.com team/project",
		"/srv/git/project.git":                       " ",
		"file:///srv/project.git":                    " ",
		"../origin.git":                              " ",
		`C:\git\project`:                             " ",
	} {
		if host, project := remoteProject(url); host+" "+project != want {
			t.Errorf("%s: host %q, project %q, want %q", url, host, project, want)
		}
	}
}
