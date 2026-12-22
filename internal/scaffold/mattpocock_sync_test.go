package scaffold

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/z-fenix/mulix-coding/assets"
)

const syncScript = "sync-mattpocock.sh"

// syncRepo copies the sync script with its patches, and what it generates,
// into a repository of its own.
func syncRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	copyTree := func(rel string) {
		source := filepath.Join("..", "..", filepath.FromSlash(rel))
		err := filepath.WalkDir(source, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			inside, err := filepath.Rel(source, p)
			writeProjectFile(t, repo, path.Join(rel, filepath.ToSlash(inside)), string(data))
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, rel := range []string{"scripts/" + syncScript, "scripts/mattpocock", "assets/mattpocock"} {
		copyTree(rel)
	}
	for name := range generatedSkills {
		copyTree("assets/skills/" + name)
	}
	return repo
}

func runSync(repo, checkout string) (string, error) {
	out, err := exec.Command("bash", filepath.ToSlash(filepath.Join(repo, "scripts", syncScript)), filepath.ToSlash(checkout)).CombinedOutput()
	return string(out), err
}

// editSyncInput replaces one passage of a file of the script.
func editSyncInput(t *testing.T, repo, rel, old, new string) {
	t.Helper()
	text := readProjectFile(t, repo, rel)
	if strings.Count(text, old) != 1 {
		t.Fatalf("%s holds %q %d times", rel, old, strings.Count(text, old))
	}
	writeProjectFile(t, repo, rel, strings.Replace(text, old, new, 1))
}

// The embedded skills are reproducible from the pinned upstream commit, and
// upstream drift in any patch leaves all of them alone (AC-028).
func TestMattPocockSync_RegeneratesPinnedBundle(t *testing.T) {
	source := os.Getenv("MULIX_MATTPOCOCK_SOURCE")
	if source == "" {
		t.Skip("set MULIX_MATTPOCOCK_SOURCE to the pinned mattpocock/skills checkout for regeneration proof")
	}
	checkout := filepath.Join(t.TempDir(), "upstream checkout")
	if out, err := exec.Command("git", "clone", "--quiet", "--no-hardlinks", source, checkout).CombinedOutput(); err != nil {
		t.Fatalf("clone pinned source: %v %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(checkout, ".git", "info", "exclude"), []byte("/skills/engineering/tdd/local-note.md\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeProjectFile(t, checkout, "skills/engineering/tdd/local-note.md", "local ignored note\n")

	repo := syncRepo(t)
	committed := treeDigest(t, filepath.Join(repo, "assets"))
	for name, passage := range map[string]string{
		"tdd":           "(see the `code-review` skill)",
		"mulix-specify": "A LONG, numbered list",
		"mulix-tasks":   "### 4. Quiz the user",
		"mulix-build":   "with a **merger subagent**",
		"mulix-verify":  "Whatever the user said is the fixed point",
	} {
		drifted := syncRepo(t)
		editSyncInput(t, drifted, "scripts/mattpocock/"+name+".patch", passage, "drifted")
		if out, err := runSync(drifted, checkout); err == nil || !strings.Contains(out, "patch matched 0 times") {
			t.Errorf("%s: expected a rejected patch: %v %s", name, err, out)
		}
		if !slices.Equal(committed, treeDigest(t, filepath.Join(drifted, "assets"))) {
			t.Errorf("%s: a failed sync changed the embedded skills", name)
		}
	}
	stray := syncRepo(t)
	editSyncInput(t, stray, "scripts/mattpocock/mulix-build.patch", "# Build phase", "# Build phase\n\nCall the Skill tool with \"implement\".")
	if out, err := runSync(stray, checkout); err == nil || !strings.Contains(out, "references uninstalled skill implement") {
		t.Errorf("a phase skill names an upstream skill that is not installed: %v %s", err, out)
	}

	// A move that fails half-way takes back what was written before it, also
	// where nothing had been.
	if runtime.GOOS != "windows" && os.Getuid() != 0 {
		half := syncRepo(t)
		locked := filepath.Join(half, "assets", "skills", "mulix-verify")
		if err := os.Remove(filepath.Join(half, "assets", "skills", "mulix-specify", "SKILL.md")); err != nil {
			t.Fatal(err)
		}
		before := append(treeDigest(t, filepath.Join(half, "assets")), treeDigest(t, filepath.Join(half, "scripts"))...)
		if err := os.Chmod(locked, 0o500); err != nil {
			t.Fatal(err)
		}
		out, err := runSync(half, checkout)
		if e := os.Chmod(locked, 0o700); e != nil {
			t.Fatal(e)
		}
		after := append(treeDigest(t, filepath.Join(half, "assets")), treeDigest(t, filepath.Join(half, "scripts"))...)
		if err == nil || !slices.Equal(before, after) {
			t.Errorf("a sync that failed half-way (%v) left something behind: %s", err, out)
		}
	}

	digests := treeDigest(t, filepath.Join(repo, "scripts", "mattpocock"))
	writeProjectFile(t, repo, "scripts/mattpocock/generated.sha256", "stale\n")
	writeProjectFile(t, repo, "assets/mattpocock/VERSION", "previous bundle\n")
	writeProjectFile(t, repo, "assets/mattpocock/skills/gone/SKILL.md", "dropped upstream\n")
	writeProjectFile(t, repo, "assets/skills/mulix-verify/SKILL.md", "edited by hand\n")
	if out, err := runSync(repo, checkout); err != nil {
		t.Fatalf("regeneration: %v %s", err, out)
	}
	if _, err := os.Lstat(filepath.Join(repo, "assets", "mattpocock", "skills", "tdd", "local-note.md")); !os.IsNotExist(err) {
		t.Fatalf("ignored checkout file was published: %v", err)
	}
	if got := treeDigest(t, filepath.Join(repo, "assets")); !slices.Equal(got, committed) {
		t.Fatalf("the committed skills differ from the pinned regeneration:\nregenerated %v\ncommitted   %v", got, committed)
	}
	if got := treeDigest(t, filepath.Join(repo, "scripts", "mattpocock")); !slices.Equal(got, digests) {
		t.Fatalf("the committed digests differ from the regenerated ones:\nregenerated %v\ncommitted   %v", got, digests)
	}
}

// Without the pinned checkout: a sync that fails on its first patch, past the
// pin, changes nothing (AC-028).
func TestMattPocockSync_ChangesNothingWhenAPatchFails(t *testing.T) {
	upstream := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", upstream, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	repo := syncRepo(t)
	script := readProjectFile(t, repo, "scripts/"+syncScript)
	for _, source := range regexp.MustCompile(`skills/(?:engineering|productivity)/[\w-]+`).FindAllString(script, -1) {
		writeProjectFile(t, upstream, source+"/SKILL.md", "---\nname: "+path.Base(source)+"\n---\n\nAnother text.\n")
	}
	writeProjectFile(t, upstream, "LICENSE", "MIT License\n")
	writeProjectFile(t, upstream, ".claude-plugin/plugin.json", "{\n  \"version\": \"1.3.2\"\n}\n")
	git("init", "-q")
	git("add", "-A")
	git("commit", "-qm", "upstream")
	pin := regexp.MustCompile(`(?m)^expected_commit=(\w+)$`).FindStringSubmatch(script)
	if pin == nil {
		t.Fatal("the script pins no commit")
	}

	before := treeDigest(t, filepath.Join(repo, "assets"))
	if out, err := runSync(repo, upstream); err == nil || !strings.Contains(out, "expected a checkout of upstream commit "+pin[1]) {
		t.Fatalf("another commit should be refused: %v %s", err, out)
	}
	editSyncInput(t, repo, "scripts/"+syncScript, "expected_commit="+pin[1], "expected_commit="+git("rev-parse", "HEAD"))
	if out, err := runSync(repo, upstream); err == nil || !strings.Contains(out, "patch matched 0 times (want 1)") {
		t.Fatalf("expected a rejected patch: %v %s", err, out)
	}
	writeProjectFile(t, repo, "scripts/mattpocock/gone.patch", "left behind\n")
	if out, err := runSync(repo, upstream); err == nil || !strings.Contains(out, "gone.patch names no skill") {
		t.Fatalf("a patch without its skill should be refused: %v %s", err, out)
	}
	if got := treeDigest(t, filepath.Join(repo, "assets")); !slices.Equal(got, before) {
		t.Errorf("a failed sync changed the embedded skills:\nbefore %v\nafter  %v", before, got)
	}
}

// A patch block replaces a passage that upstream holds exactly once; anything
// else writes nothing.
func TestMattPocockPatch_MatchesExactlyOnce(t *testing.T) {
	const upstream = "one\ntwo\nthree\ntwo and a half\ntwo\nfour\n"
	block := func(from, to string) string { return "@@ upstream\n" + from + "@@ mulix\n" + to + "@@ end\n" }
	for name, tc := range map[string]struct{ patch, want, err string }{
		"replaces and drops": {"why\n" + block("three\n", "3\n") + "\n" + block("four\n", ""), "one\ntwo\n3\ntwo and a half\ntwo\n", ""},
		"spans lines":        {block("one\ntwo\n", "1\n2\n"), "1\n2\nthree\ntwo and a half\ntwo\nfour\n", ""},
		"CRLF patch":         {strings.ReplaceAll(block("three\n", "3\n"), "\n", "\r\n"), "one\ntwo\n3\ntwo and a half\ntwo\nfour\n", ""},
		"missing":            {block("one\n", "1\n") + block("five\n", "5\n"), "", "matched 0 times"},
		"part of a line":     {block("and a half\n", "\n"), "", "matched 0 times"},
		"twice":              {block("two\n", "2\n"), "", "matched 2 times"},
		"overlapping":        {block("one\ntwo\n", "1\n") + block("two\nthree\n", "2\n"), "", "overlaps"},
		"empty passage":      {block("", "0\n"), "", "matched 0 times"},
		"unfinished":         {"@@ upstream\none\n@@ mulix\n1\n", "", "no complete block"},
		"out of order":       {"@@ mulix\n1\n", "", "unexpected @@ mulix"},
		"no block":           {"nothing here\n", "", "no complete block"},
		"mistyped marker":    {block("one\n", "1\n") + "@@upstream\ntwo\n", "", "malformed marker"},
		"indented marker":    {block("one\n", "1\n @@ end\n"), "", "malformed marker"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			target, patch := filepath.Join(dir, "SKILL.md"), filepath.Join(dir, "x.patch")
			writeProjectFile(t, dir, "SKILL.md", upstream)
			writeProjectFile(t, dir, "x.patch", tc.patch)
			out, err := exec.Command("perl", filepath.Join("..", "..", "scripts", "mattpocock", "apply.pl"), target, patch).CombinedOutput()
			want := tc.want
			if tc.err != "" {
				want = upstream
			}
			if (err != nil) != (tc.err != "") || !strings.Contains(string(out), tc.err) {
				t.Errorf("%v %s, want %q", err, out, tc.err)
			}
			if got := readProjectFile(t, dir, "SKILL.md"); got != want {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
}

// The sync writes the digests of what it generated, so an edit by hand shows
// without the pinned checkout (AC-028).
func TestGeneratedFilesAreUnedited(t *testing.T) {
	want := map[string]string{}
	for line := range strings.Lines(readProjectFile(t, filepath.Join("..", ".."), "scripts/mattpocock/generated.sha256")) {
		digest, name, _ := strings.Cut(strings.TrimSpace(line), "  ")
		want[strings.TrimPrefix(name, "assets/")] = digest
	}
	got := map[string]string{}
	add := func(fsys fs.FS, name string) {
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			t.Fatal(err)
		}
		got[name] = fmt.Sprintf("%x", sha256.Sum256([]byte(strings.ReplaceAll(string(data), "\r\n", "\n"))))
	}
	err := fs.WalkDir(assets.MattPocock, "mattpocock", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			add(assets.MattPocock, p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for name := range generatedSkills {
		add(assets.Skills, "skills/"+name+"/SKILL.md")
	}
	for name := range want {
		if _, ok := got[name]; !ok {
			t.Errorf("assets/%s is gone; run scripts/%s", name, syncScript)
		}
	}
	for name, digest := range got {
		if want[name] != digest {
			t.Errorf("assets/%s is not what the sync wrote; change its patch in scripts/mattpocock and run scripts/%s", name, syncScript)
		}
	}
}

// The committed phase skills carry their patches: what a block adds is there
// and what it takes away is gone. An edit of a patch alone shows.
func TestGeneratedSkillsCarryTheirPatches(t *testing.T) {
	blocks := regexp.MustCompile(`(?ms)^@@ upstream\n(.*?)^@@ mulix\n(.*?)^@@ end$`)
	check := func(name, text string) {
		data, err := os.ReadFile(filepath.Join("..", "..", "scripts", "mattpocock", name+".patch"))
		if err != nil {
			t.Fatal(err)
		}
		found := blocks.FindAllStringSubmatch(strings.ReplaceAll(string(data), "\r\n", "\n"), -1)
		if len(found) == 0 {
			t.Errorf("%s.patch holds no block", name)
		}
		for _, b := range found {
			if !strings.Contains(text, b[2]) {
				t.Errorf("%s lacks what its patch adds; run scripts/%s:\n%s", name, syncScript, b[2])
			}
			if !strings.Contains(b[2], b[1]) && strings.Contains(text, b[1]) {
				t.Errorf("%s still holds what its patch takes away; run scripts/%s:\n%s", name, syncScript, b[1])
			}
		}
	}
	for name := range generatedSkills {
		check(name, readSkillAsset(t, "skills/"+name+"/SKILL.md"))
	}
	tdd, err := fs.ReadFile(assets.MattPocock, "mattpocock/skills/tdd/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	check("tdd", string(tdd))
}

// An agent starts the generated skills itself, and they send it only to skills
// that are installed (AC-029).
func TestGeneratedSkillsAreInvocableAndSelfContained(t *testing.T) {
	calls := regexp.MustCompile("(?:Skill tool|SUB-SKILLS?|[Cc]all|[Ff]ollow|Reusing)[^.\n]*")
	names := regexp.MustCompile("[`\"]/?([a-z]+(?:-[a-z]+)*)[`\"]")
	for name, sources := range generatedSkills {
		body := readSkillAsset(t, "skills/"+name+"/SKILL.md")
		frontmatter, text, _ := strings.Cut(strings.TrimPrefix(body, "---\n"), "\n---\n")
		if !strings.HasPrefix(frontmatter, "name: "+name+"\ndescription: Use when ") || strings.Count(frontmatter, "\n") != 1 {
			t.Errorf("%s: an agent invokes it by its name and description alone, got:\n%s", name, frontmatter)
		}
		for _, gone := range slices.Concat(sources, []string{"setup-matt-pocock-skills", "two-axis-review", ".scratch/", "issue tracker"}) {
			if regexp.MustCompile("[`\"/]"+regexp.QuoteMeta(gone)+"[`\"]").MatchString(text) || strings.Contains(text, gone) && strings.ContainsAny(gone, "/ ") {
				t.Errorf("%s still names upstream's %s", name, gone)
			}
		}
		for _, call := range calls.FindAllString(text, -1) {
			for _, m := range names.FindAllStringSubmatch(call, -1) {
				if m[1] == "mulix" || slices.Contains(mattPocockLeafSkills, m[1]) {
					continue
				}
				if _, err := fs.Stat(assets.Skills, "skills/"+m[1]+"/SKILL.md"); err != nil {
					t.Errorf("%s calls %q, which is not installed: %s", name, m[1], call)
				}
			}
		}
	}
}

func treeDigest(t *testing.T, root string) []string {
	t.Helper()
	var entries []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		entries = append(entries, fmt.Sprintf("%s:%x", filepath.ToSlash(rel), sha256.Sum256(b)))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return entries
}
