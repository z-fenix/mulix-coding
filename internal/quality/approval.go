package quality

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/z-fenix/mulix-coding/internal/gitread"
)

// A human may approve merges for many changes at once, in the project's
// constitution (长期授权, ADR 0020). What a change must not decide for itself,
// or left open, still needs an approval of its own.

// ConstitutionPath is the project's constitution, relative to its root.
const ConstitutionPath = ".mulix/memory/constitution.md"

// StandingApprovalHeadings name the section of the constitution that approves
// merges through the merge queue.
var StandingApprovalHeadings = []string{"长期合入授权", "Standing merge approval"}

// The kinds of reasons for an approval of the change's own.
const (
	reasonSensitive   = "it touches a path that the quality policy calls sensitive"
	reasonPolicy      = "it changes what the project is judged by"
	reasonWaived      = "its final run passed on a failure that was waived"
	reasonProvisional = "it holds a provisional ruling"
)

// ApprovalReasons lists why the change of candidate needs a human's approval of
// its own, one per path, test or ruling, whatever the constitution says. target
// is the quality policy on the target branch at tip: the change's own may be
// what it changed.
func ApprovalReasons(ctx context.Context, root string, target Policy, tip, candidate string, final *RunRecord) ([]string, error) {
	top, prefix, err := gitread.Worktree(ctx, root)
	if err != nil {
		return nil, err
	}
	// Every commit counts, and not only what is left of them in the end: a
	// change that takes back what another one did may bring that about only when
	// it merges after it.
	names, err := gitread.TouchedNames(ctx, top, tip, candidate)
	if err != nil {
		return nil, err
	}
	bases, err := gitread.MergeBases(ctx, root, tip, candidate)
	if err != nil {
		return nil, err
	}
	for _, base := range bases {
		differ, err := gitread.DiffNames(ctx, top, base, candidate)
		if err != nil {
			return nil, err
		}
		names = append(names, differ...)
	}
	slices.Sort(names)
	names = slices.Compact(names)
	files := make([]string, len(names))
	for i, name := range names {
		// A command may name a file of the repository outside the project.
		rel, err := filepath.Rel(filepath.FromSlash("/"+prefix), filepath.FromSlash("/"+name))
		if err != nil {
			return nil, err
		}
		files[i] = filepath.ToSlash(rel)
	}
	var out []string
	add := func(kind string, items ...string) {
		for _, item := range items {
			out = append(out, kind+": "+oneLine(item))
		}
	}
	add(reasonSensitive, matching(target.Sensitive, files)...)
	for _, file := range files {
		if file == PolicyPath || strings.HasPrefix(file, PolicyDir+"/") || file == ConstitutionPath || target.namesFile(file) {
			add(reasonPolicy, file)
		}
	}
	if final != nil {
		for _, w := range final.UsedWaivers() {
			add(reasonWaived, fmt.Sprintf("`%s` `%s`", w.Baseline.Suite, w.Baseline.Test))
		}
	}
	log, err := gitread.Output(ctx, root, "log", "--format=%B", "^"+tip, candidate, "--")
	if err != nil {
		return nil, err
	}
	for line := range strings.Lines(string(log)) {
		if _, ruling, ok := strings.Cut(line, "Provisional:"); ok {
			add(reasonProvisional, ruling)
		}
	}
	return slices.Compact(out), nil
}

// DescribeReasons puts the reasons of one kind on one line.
func DescribeReasons(reasons []string) []string {
	var kinds []string
	items := map[string][]string{}
	for _, reason := range reasons {
		kind, item, _ := strings.Cut(reason, ": ")
		if items[kind] == nil {
			kinds = append(kinds, kind)
		}
		items[kind] = append(items[kind], item)
	}
	lines := make([]string, len(kinds))
	for i, kind := range kinds {
		lines[i] = kind + ": " + listFiles(items[kind])
	}
	return lines
}

// namesFile reports whether a word of the policy's commands may name the file, a
// path from the project's root. Commands go through shells and change
// directories, so the end of a path is enough; a bare word, which is mostly a
// program or an argument, has to be the whole path.
func (p Policy) namesFile(file string) bool {
	named := false
	add := func(cwd string, command []string) {
		for _, word := range command {
			for _, name := range strings.FieldsFunc(word, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune("=`'\";&|(){}<>,:@", r) }) {
				if strings.HasPrefix(name, "$") {
					_, name, _ = strings.Cut(name, "/") // $PWD/run.sh
				}
				if name = path.Clean(name); name == "." || name == "/" {
					continue
				}
				for _, whole := range []string{name, path.Join(cwd, name)} {
					// A submodule changes as a path that holds the file.
					named = named || file == whole || strings.HasPrefix(whole, file+"/")
				}
				end := strings.TrimLeft(name, "./")
				named = named || strings.ContainsAny(end, "./") && strings.HasSuffix(file, "/"+end) ||
					(strings.HasPrefix(name, "/") || strings.HasPrefix(name, "../")) && strings.HasSuffix(name, "/"+file)
			}
		}
	}
	check := func(pf *Preflight) {
		if pf != nil {
			add(pf.CWD, pf.Command)
		}
	}
	check(p.Preflight)
	check(p.Prepare)
	for _, s := range p.Suites {
		add(s.CWD, s.Command)
		add(s.CWD, s.List)
		check(s.Preflight)
	}
	for _, place := range p.Places {
		add(".", place.Command)
		check(place.Preflight)
	}
	if p.Regression != nil {
		add(p.Regression.CWD, p.Regression.Command)
	}
	return named
}

// StandingApproval is the text with which the constitution at revision approves
// merges, or "" when it has no such section or an empty one.
func StandingApproval(ctx context.Context, root, revision string) (string, error) {
	out, err := gitread.Output(ctx, root, "ls-tree", "-z", revision, "--", ConstitutionPath)
	if err != nil {
		return "", err
	}
	header, _, _ := strings.Cut(string(out), "\t")
	fields := strings.Fields(header)
	if len(fields) != 3 {
		return "", nil
	}
	data, err := gitread.Output(ctx, root, "cat-file", "blob", fields[2])
	if err != nil {
		return "", err
	}
	return standingApproval(string(data)), nil
}

// standingApproval is the text under the first of the headings that says
// something, up to the next heading of the same or a higher level. What an HTML
// comment or a code block holds is no heading, and says nothing.
func standingApproval(text string) string {
	level, fence, says := 0, "", false
	var section []string
	said := func() string {
		if !says {
			return ""
		}
		return strings.TrimSpace(strings.Join(section, "\n"))
	}
	for line := range strings.Lines(withoutComments(text)) {
		line = strings.TrimRight(line, "\r\n")
		trimmed := strings.TrimSpace(line)
		if fence != "" {
			if fenceEnd(line, fence) {
				fence = ""
			}
		} else if fence = fenceStart(line); fence != "" || indented(line) {
			// An example.
		} else if depth := len(trimmed) - len(strings.TrimLeft(trimmed, "#")); depth > 0 && depth <= 6 && (len(trimmed) == depth || trimmed[depth] == ' ' || trimmed[depth] == '\t') {
			if level > 0 && depth <= level {
				if words := said(); words != "" {
					return words
				}
				level, section, says = 0, nil, false
			}
			title := strings.TrimSpace(strings.TrimRight(trimmed[depth:], "#"))
			if level == 0 && slices.ContainsFunc(StandingApprovalHeadings, func(name string) bool { return strings.EqualFold(name, title) }) {
				level = depth
				continue
			}
		} else if level > 0 && meant(trimmed) {
			says = true
		}
		if level > 0 {
			section = append(section, line)
		}
	}
	return said()
}

// indented reports whether Markdown reads the line as code.
func indented(line string) bool {
	return strings.HasPrefix(line, "    ") || strings.HasPrefix(strings.TrimLeft(line, " "), "\t")
}

// nothing are the ways to fill in a section without giving an approval.
var nothing = []string{"todo", "tbd", "none", "no", "na", "notgiven", "notgranted", "无", "没有", "暂无", "待定", "未授权", "不授权"}

// meant reports whether somebody said something on the line: it is no rule, no
// placeholder and no word for nothing.
func meant(line string) bool {
	line = strings.TrimLeft(line, "-*+> ")
	if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
		return false
	}
	letters := strings.ToLower(strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return -1
	}, line))
	return letters != "" && !slices.Contains(nothing, letters)
}

func withoutComments(text string) string {
	var out strings.Builder
	for {
		before, rest, found := strings.Cut(text, "<!--")
		out.WriteString(before)
		if !found {
			return out.String()
		}
		_, after, closed := strings.Cut(rest, "-->")
		if !closed {
			return out.String()
		}
		text = after
	}
}
