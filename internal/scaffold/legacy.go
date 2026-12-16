package scaffold

import (
	"path"
	"strings"
)

const entrySkillName = "mulix-using"
const retiredExporterSkill = "mulix-taskstoissues"

// retiredExecutorSkills are vendored superpowers skills mulix retired in
// ADR 0010 (executors and branch finisher).
var retiredExecutorSkills = []string{"executing-plans", "subagent-driven-development", "finishing-a-development-branch"}

// retiredRemainingSuperpowersSkills are the final superpowers skills mulix
// retired in ADR 0014 (verification-before-completion was embedded into
// mulix's own shared rules; the rest are no longer bundled).
var retiredRemainingSuperpowersSkills = []string{
	"diagnosing-superpowers",
	"dispatching-parallel-agents",
	"receiving-code-review",
	"using-git-worktrees",
	"using-superpowers",
	"verification-before-completion",
	"writing-skills",
}

var entryAliases = []string{"using-mulix", "mulix-using-mulix"}

func entryRel(host Host, name string) string {
	return path.Join(host.skillsDir(), name, "SKILL.md")
}

// Exact snapshots frozen before this rename, at db38da332abd597ec125df6d63952a0527778d82.
// The first is assets/skills/using-mulix with its host placeholder rendered
// (the retired dsh rendering is no longer recognized). The second is the
// verified official snapshot in examples/todo-cli (left unchanged).
// Other versions, line endings and locally edited snapshots are not guessed.
var legacyVendorDigests = map[string]string{
	".claude/skills/using-mulix/SKILL.md":       "506b636fff71ad1ddd13b98c51a9a6e54016bff04cde17f866c678fe098f8b3c",
	".claude/skills/mulix-using-mulix/SKILL.md": "440e312e20ab151b578284bf7953ce58de1a1c1cd41a1f71f8f81f0a47781590",
}

// retiredExporterPath classifies case variants for protection on every host.
// The name alone proves neither ownership nor permission to remove bytes.
func retiredExporterPath(rel string) string {
	for _, host := range allHosts {
		canonical := entryRel(host, retiredExporterSkill)
		if strings.EqualFold(rel, canonical) {
			return canonical
		}
	}
	return ""
}

// retiredReleasedSuperpowersPath reports whether rel is a retired superpowers
// asset whose modified local copies mulix update releases rather than blocking:
// the ADR 0010 executors, the ADR 0014 remaining superpowers skills, and
// .mulix/superpowers/{LICENSE,VERSION}.
func retiredReleasedSuperpowersPath(rel string) bool {
	id := managedPathIdentity(rel)
	if strings.HasPrefix(id, managedPathIdentity(SuperpowersDir)+"/") {
		return true
	}
	for _, host := range allHosts {
		for _, name := range retiredExecutorSkills {
			if strings.HasPrefix(id, managedPathIdentity(path.Join(host.skillsDir(), name))+"/") {
				return true
			}
		}
		for _, name := range retiredRemainingSuperpowersSkills {
			if strings.HasPrefix(id, managedPathIdentity(path.Join(host.skillsDir(), name))+"/") {
				return true
			}
		}
	}
	return false
}

func legacyVendorMatch(rel string, data []byte) bool {
	if retiredExporterPath(rel) != "" {
		// Audited exact LF Git blobs and CRLF copies of the last embedded
		// exporter and frozen todo-cli example. No normalization on removal.
		switch contentDigest(data) {
		case "a72b6a4347c420d23018018ba361ccaa7c4d5095fe0f91c100dcc659eadfbfcb",
			"ce22ce6beeecd3fcfcd5c45247362050eb3b9fc936cc6fc951405e90f8ae4e70",
			"50c120f060fc8df24aa9ffc7d149daa0eedffc27e325fb466475059414c0723f",
			"a2dfcb223f47e5dff34a9675b0c0b63617fb820f8d5bfd93cc011395a519961a":
			return true
		}
		return false
	}
	expected, ok := legacyVendorDigests[managedMapKey(legacyVendorDigests, rel)]
	return ok && contentDigest(data) == expected
}
