package cliutil

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/internal/integration"
	"github.com/z-fenix/mulix-coding/internal/quality"
)

const standingText = "验证和审阅通过的变更直接合入，不再逐个问我。"

// standing is a constitution with the section, or without it when text is "".
func standing(text string) map[string]string {
	constitution := "# Fixture Constitution\n\n## Governance\n\nBe good.\n"
	if text != "" {
		constitution += "\n## 长期合入授权\n\n" + text + "\n"
	}
	return map[string]string{quality.ConstitutionPath: constitution}
}

// The constitution on the target branch may approve merges for every change:
// the approval and its words are recorded, and the PR's text says so (AC-034,
// AC-035). Without the section, or with an empty one, each needs a human's.
func TestTheConstitutionApprovesMerges(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	files, mapped := logicTest("first", "works pass")
	c := p.change("first", "", files, mapped)
	if out := c.deliver(); !strings.Contains(out, "This change needs a human's approval of the merge before mulix queue add.") || strings.Contains(out, "按宪法授权合入") {
		t.Fatalf("prepare says:\n%s", out)
	}
	c.refuses("(the constitution on origin/main has no section 长期合入授权 or Standing merge approval with an approval for every change)", "queue", "add")
	p.push(standing("<!-- Example: merge what passed -->"))
	c.refuses("a human's approval of the merge: show them the PR", "queue", "add")

	p.push(standing(standingText))
	if out := c.run("queue", "add"); !strings.Contains(out, "Approved by the constitution's standing approval: "+standingText) {
		t.Fatalf("queue add says:\n%s", out)
	}
	if a := c.state().Integration.Approval; a == nil || a.By != integration.ApprovedByConstitution || a.Words != standingText || len(a.Reasons) != 0 || a.At.IsZero() {
		t.Fatalf("approval = %+v", a)
	}
	if out := c.run("integration", "prepare"); !strings.Contains(out, "The constitution's standing approval covers this change: mulix queue add needs no other.") ||
		!strings.Contains(out, "\n- 按宪法授权合入 (merged on the constitution's standing approval): "+standingText) {
		t.Fatalf("prepare says:\n%s", out)
	}

	// Another approval, or none, is not the one it joined with.
	p.push(standing(standingText + "节假日除外。"))
	p.run()
	c.archived(false)
	if why := c.why(); why != "the constitution's standing approval is another one by now; add it again" {
		t.Fatalf("it left for %q", why)
	}
	c.run("queue", "add")
	p.push(standing(""))
	p.run()
	if why := c.why(); !strings.HasPrefix(why, "its approval no longer covers it; it needs a human's approval of the merge") {
		t.Fatalf("it left for %q", why)
	}
	p.push(standing(standingText))
	c.run("queue", "add")
	p.run()
	c.archived(true)
	if a := c.state().Integration.Approval; a == nil || a.Words != standingText {
		t.Fatalf("approval = %+v", a)
	}
}

// What a change must not decide itself, or left open, needs a human's approval
// of that change; prepare lists the reasons and the constitution covers none of
// them (AC-032, AC-034). The approval is for the commit and the reasons that
// were listed: another commit or one more reason needs another (AC-033).
func TestAChangeThatNeedsItsOwnApproval(t *testing.T) {
	policy := queuePolicy(t, "sensitive: [secrets/**]\n")
	p := newQueueProject(t, policy)
	p.push(standing(standingText))
	p.git(p.root, "fetch", "-q", "origin")
	files, mapped := logicTest("first", "works pass")
	files["secrets/key.txt"] = "x\n"
	files["deploy/prod.txt"] = "x\n"
	c := p.change("first", "", files, mapped)
	c.commit("rule\n\nProvisional: cents; instead: euros; to undo: one constant")
	p.starts()
	out := c.deliver()
	reasons := "\n- it touches a path that the quality policy calls sensitive: secrets/key.txt\n- it holds a provisional ruling: cents; instead: euros; to undo: one constant\n"
	if !strings.Contains(out, "This change needs a human's own approval before mulix queue add, for these reasons:"+reasons) || strings.Contains(out, "按宪法授权合入") {
		t.Fatalf("prepare says:\n%s", out)
	}
	c.refuses("a human's approval of this very change, which no standing approval covers; show them the PR and the reasons, and pass on what they say with --approved \"...\"\n  - it touches a path", "queue", "add")
	c.run("queue", "add", "--approved", "看过了，合并")
	a := c.state().Integration.Approval
	if a == nil || a.By != integration.ApprovedByHuman || a.Words != "看过了，合并" || !slices.Equal(a.Reasons, []string{
		"it touches a path that the quality policy calls sensitive: secrets/key.txt", "it holds a provisional ruling: cents; instead: euros; to undo: one constant"}) {
		t.Fatalf("approval = %+v", a)
	}

	// The target branch calls more paths sensitive by now: words given before
	// anybody listed that reason do not count.
	p.push(map[string]string{quality.PolicyPath: strings.Replace(policy, "[secrets/**]", "[secrets/**, deploy/**]", 1)})
	p.run()
	c.archived(false)
	if why := c.why(); !strings.HasPrefix(why, "its approval no longer covers it; it needs a human's approval of this very change") || !strings.Contains(why, "deploy/prod.txt, secrets/key.txt") {
		t.Fatalf("it left for %q", why)
	}
	c.refuses("a human's word on what nobody had listed for them yet; show it to them, and pass on what they say then with --approved \"...\"\n  - it touches a path that the quality policy calls sensitive: deploy/prod.txt", "queue", "add", "--approved", "合并")
	c.run("queue", "add", "--approved", "部署也看过了")

	// Another commit needs another approval.
	c.commit("again")
	c.run("integration", "prepare")
	if c.why() != "it was prepared anew; add it again" || c.state().Integration.Approval != nil {
		t.Fatalf("it left for %q, approval = %+v", c.why(), c.state().Integration.Approval)
	}
	p.git(c.root, "push", "-q", "origin", c.branch)
	c.request("")
	c.run("integration", "link", c.number)
	c.refuses("a human's approval of this very change", "queue", "add")
	c.run("queue", "add", "--approved", "还是合并")
	p.run()
	c.archived(true)
}

// No change approves itself: one that writes the standing approval, or edits
// what the project is judged by, needs a human's word (AC-032, AC-034).
func TestNoChangeApprovesItself(t *testing.T) {
	p := newQueueProject(t, queuePolicy(t, ""))
	files, mapped := logicTest("first", "works pass")
	for path, text := range standing(standingText) {
		files[path] = text
	}
	first := p.change("first", "", files, mapped)
	if out := first.deliver(); !strings.Contains(out, "- it changes what the project is judged by: "+quality.ConstitutionPath) {
		t.Fatalf("prepare says:\n%s", out)
	}
	first.refuses("a human's approval of this very change", "queue", "add")
	first.add()
	p.run()
	first.archived(true)

	// Now that it is there, it covers the next change, but not one that edits
	// it again or changes the policy.
	next, mapped := logicTest("next", "works pass")
	second := p.change("next", "", next, mapped)
	second.deliver()
	second.run("queue", "add")
	files, mapped = logicTest("third", "works pass")
	files[quality.PolicyDir+"/more.yaml"] = "suites:\n  - {id: more, command: " + treeCommand(t, "checks", "run") + ", cwd: ., format: json}\n"
	third := p.change("third", "", files, mapped)
	third.deliver()
	third.refuses("- it changes what the project is judged by: "+filepath.ToSlash(quality.PolicyDir)+"/more.yaml", "queue", "add")
}

// The standing approval that a change joined with ends when a reason for one of
// its own comes up, and a waived failure is such a reason (AC-020, AC-032).
func TestAStandingApprovalMeetsAReason(t *testing.T) {
	policy := queuePolicy(t, "sensitive: [secrets/**]\n")
	p := newQueueProject(t, policy)
	p.push(standing(standingText))
	p.git(p.root, "fetch", "-q", "origin")
	files, mapped := logicTest("first", "works pass")
	files["deploy/prod.txt"] = "x\n"
	c := p.change("first", "", files, mapped)
	c.deliver()
	c.run("queue", "add")
	p.push(map[string]string{quality.PolicyPath: strings.Replace(policy, "[secrets/**]", "[deploy/**]", 1)})
	p.run()
	c.archived(false)
	if why := c.why(); !strings.HasPrefix(why, "its approval no longer covers it; it needs a human's approval of this very change") || !strings.Contains(why, "deploy/prod.txt") {
		t.Fatalf("it left for %q", why)
	}

	files, mapped = logicTest("second", "works pass")
	p.push(map[string]string{"tests/checks/old.t": "old fail\n"})
	p.git(p.root, "fetch", "-q", "origin")
	second := p.change("second", "", files, mapped)
	base := filepath.Join(t.TempDir(), "base")
	p.git(p.root, "worktree", "add", "-q", "--detach", base, "origin/main")
	p.known()
	second.refuses("suite checks failed", "verify")
	second.run("baseline", "run", "--checkout", base)
	second.run("baseline", "waive", "--test", "checks:tests/checks/old.t::old", "--issue", "77", "--reason", "known since last week")
	if out := second.deliver(); !strings.Contains(out, "- its final run passed on a failure that was waived: `checks` `tests/checks/old.t::old`") {
		t.Fatalf("prepare says:\n%s", out)
	}
	second.refuses("- its final run passed on a failure that was waived", "queue", "add")
}

// Whether the queue asks for an approval depends on the target branch, not on
// the policy in the change's own checkout (AC-032, AC-041).
func TestPrepareGoesByTheTargetBranch(t *testing.T) {
	with := queuePolicy(t, "sensitive: [secrets/**]\n")
	without := strings.Replace(strings.Replace(with, "queue: true\n", "", 1), "sensitive: [secrets/**]\n", "", 1)
	p := newQueueProject(t, without)
	files, mapped := logicTest("opens", "works pass")
	files[quality.PolicyPath] = with
	opens := p.change("opens", "", files, mapped)
	if out := opens.deliver(); strings.Contains(out, "queue") {
		t.Fatalf("a human merges what brings the queue, but prepare says:\n%s", out)
	}
	files, mapped = logicTest("older", "works pass")
	files["secrets/key.txt"] = "x\n"
	older := p.change("older", "", files, mapped)
	p.push(map[string]string{quality.PolicyPath: with})
	p.git(p.root, "fetch", "-q", "origin")
	if out := older.deliver(); !strings.Contains(out, "This change needs a human's own approval before mulix queue add") || !strings.Contains(out, "sensitive: secrets/key.txt") {
		t.Fatalf("prepare says:\n%s", out)
	}
}
