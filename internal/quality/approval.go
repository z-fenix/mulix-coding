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
	base, err := gitread.MergeBase(ctx, root, tip, candidate)
	if err != nil {
		return nil, err
	}
	top, prefix, err := gitread.Worktree(ctx, root)
	if err != nil {
		return nil, err
	}
	names, err := gitread.DiffNames(ctx, top, base, candidate)
	if err != nil {
		return nil, err
	}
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
	run := target.namedFiles()
	for _, file := range files {
		if file == PolicyPath || strings.HasPrefix(file, PolicyDir+"/") || file == ConstitutionPath || slices.Contains(run, file) {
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

// namedFiles are the paths, from the project's root, that a command of the
// policy may name in one of its words.
func (p Policy) namedFiles() []string {
	var out []string
	add := func(cwd string, command []string) {
		for _, word := range command {
			for _, name := range strings.FieldsFunc(word, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(`='";&|(),:`, r) }) {
				out = append(out, path.Clean(name), path.Join(cwd, name))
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
	return out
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

// standingApproval is the text under the first of the headings that has any,
// up to the next heading of the same or a higher level. What an HTML comment
// or a code block holds is no heading, and a comment is no text.
func standingApproval(text string) string {
	level, fence := 0, ""
	var section []string
	for line := range strings.Lines(withoutComments(text)) {
		line = strings.TrimRight(line, "\r\n")
		trimmed := strings.TrimSpace(line)
		if fence != "" {
			if strings.HasPrefix(trimmed, fence) {
				fence = ""
			}
		} else if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fence = trimmed[:3]
		} else if depth := len(trimmed) - len(strings.TrimLeft(trimmed, "#")); depth > 0 && depth <= 6 && (len(trimmed) == depth || trimmed[depth] == ' ' || trimmed[depth] == '\t') {
			if level > 0 && depth <= level {
				if said := strings.TrimSpace(strings.Join(section, "\n")); said != "" {
					return said
				}
				level, section = 0, nil
			}
			title := strings.TrimSpace(strings.TrimRight(trimmed[depth:], "#"))
			if level == 0 && slices.ContainsFunc(StandingApprovalHeadings, func(name string) bool { return strings.EqualFold(name, title) }) {
				level = depth
				continue
			}
		}
		if level > 0 {
			section = append(section, line)
		}
	}
	return strings.TrimSpace(strings.Join(section, "\n"))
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
