package scaffold

import (
	"io/fs"
	"path"
	"regexp"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/assets"
)

const (
	leadSkill = "skills/mulix-lead/SKILL.md"
	queuePage = "skills/mulix-archive/references/queue.md"
)

// The human starts the coordinating skill on either host; it says what one
// round does (AC-036).
func TestLeadCoordinates(t *testing.T) {
	raw, err := fs.ReadFile(assets.Skills, leadSkill)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(raw), "\r\n", "\n") // as a Windows checkout has it
	head, _, _ := strings.Cut(strings.TrimPrefix(text, "---\n"), "\n---\n")
	if !strings.Contains(head+"\n", "\ndisable-model-invocation: true\n") {
		t.Errorf("only the human may start mulix-lead:\n%s", head)
	}
	codex, err := fs.ReadFile(assets.Skills, "skills/mulix-lead/agents/openai.yaml")
	if err != nil || !strings.Contains(string(codex), "allow_implicit_invocation: false") {
		t.Errorf("Codex may start mulix-lead by itself: %v\n%s", err, codex)
	}
	texts := mulixSkillTexts(t)
	requireSkillText(t, leadSkill, texts[leadSkill],
		"**List what comes next** from the tracker's open Issues",
		"offer the human a session that writes it with them",
		"then `mulix cleanup --change ID` for each",
		"With `queue: true` in the target branch's `.mulix/quality.yaml`",
		"**Start** each change whose spec is confirmed and that nothing blocks, up to **three at the same time**, or the constitution's number",
		"joins with `mulix queue add`",
		"`mulix queue run`",
		"unless the constitution says when to use another place: then `--place NAME`",
		"put it into one message, each question with your recommendation",
		"`mulix status` lists every worktree's changes",
	)
	requireSkillText(t, "skills/mulix-using/SKILL.md", texts["skills/mulix-using/SKILL.md"], "the human may start `/mulix-lead`")
}

// What the coordinating session never does (AC-037).
func TestLeadKeepsItsHandsOff(t *testing.T) {
	texts := mulixSkillTexts(t)
	_, never, found := strings.Cut(texts[leadSkill], "## What the lead never does")
	if !found {
		t.Fatal("mulix-lead does not say what it never does")
	}
	requireSkillText(t, leadSkill, never,
		"**It writes no code**",
		"**It runs no tests by hand**",
		"**It confirms no spec for the human.**",
		"**It approves no change that needs its own approval.**",
		"no standing approval stands in for them",
		"**It spends no money unasked**",
	)
}

// In a project with a merge queue the phase skills merge through it, the
// standing approval is the one exception to the human's stop, and a change that
// left finds its way back (AC-038).
func TestSkillsMergeThroughTheQueue(t *testing.T) {
	texts := mulixSkillTexts(t)
	const archive, verify, runs = "skills/mulix-archive/SKILL.md", "skills/mulix-verify/SKILL.md", "skills/mulix-verify/references/runs.md"
	requireSkillText(t, archive, texts[archive], "When `integration prepare` names `mulix queue add`, go on [through the queue](references/queue.md)", "Without a queue, once the human says to merge",
		"that stands, except in a queue", "every line that `integration prepare` prints for whoever merges")
	requireSkillText(t, sharedRules, texts[sharedRules], "**The one exception is a standing merge approval:**", "`长期合入授权` or `Standing merge approval`", "for which `mulix integration prepare` lists no reason to ask", "in a project whose target branch has a merge queue", "Only the human grants or widens it.", "Such a project merges with `mulix queue add`, not by hand")
	for p, text := range texts {
		if p != sharedRules && strings.Contains(text, "one exception is a standing merge approval") {
			t.Errorf("%s repeats the rule of %s", p, sharedRules)
		}
	}
	requireSkillText(t, verify, texts[verify], "With `queue: true` it runs the change's own tests", "a return from the queue, follows `mulix-archive`")
	requireSkillText(t, runs, texts[runs], "It never counts as the full backstop", "**`named tests only`**", "**`left to the merge queue`**", "The report lists a criterion of which no test ran as `Not tested yet`: the queue tests it before the merge, so go on.", "Never run a whole suite by hand")
	requireSkillText(t, queuePage, texts[queuePage],
		"The project has a merge queue when the **target branch's** `.mulix/quality.yaml` says `queue: true`",
		"Nobody merges a PR by hand there, but for one that turns the queue on or off or moves `base`: give that one to the human.",
		"give the human the PR with those reasons and wait for their word",
		"Only a human may let it go",
		"or a human waives the test",
		"wait until those have merged",
		"`按宪法授权合入`",
		"a new commit, or one more reason, needs the human again",
		"`mulix state transition archive-feedback --reason \"<why it left>\"`",
		"review that increment, run `mulix verify`, push, `mulix integration prepare`, `mulix integration link` and `mulix queue add` again",
		"mulix queue waive --test SUITE:TEST --issue N",
		"mulix queue waive --missing SUITE:ITEM",
		"never pick another place yourself",
	)
	for _, p := range []string{leadSkill, queuePage, runs, sharedRules} {
		for _, m := range regexp.MustCompile(`\]\(((?:\.\./)*[^)#:]+\.md)`).FindAllStringSubmatch(texts[p], -1) {
			if _, err := fs.Stat(assets.Skills, path.Join(path.Dir(p), m[1])); err != nil {
				t.Errorf("%s links %s, which does not ship: %v", p, m[1], err)
			}
		}
	}
}
