package cliutil

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/z-fenix/mulix-coding/assets"
	"github.com/z-fenix/mulix-coding/internal/flow"
	"github.com/z-fenix/mulix-coding/internal/quality"
)

var (
	fence       = regexp.MustCompile("^\\s*(?:>\\s*)?```+\\s*([\\w-]*)")
	codeSpan    = regexp.MustCompile("(?s)``(.+?)``|`([^`]+)`")
	commandWord = regexp.MustCompile(`"[^"]*"|'[^']*'|<[^>]*>|[^\s]+`)
	fieldSpan   = regexp.MustCompile("`([a-z]+(?:_[a-z]+)+)`")
)

// mulixCommands lists the mulix command lines a document shows, inline, in a
// shell block or in one that names no language.
func mulixCommands(text string) []string {
	var prose, shell strings.Builder
	open, language := false, ""
	for line := range strings.Lines(strings.ReplaceAll(text, "\r\n", "\n")) {
		if m := fence.FindStringSubmatch(line); m != nil {
			open, language = !open, m[1]
			prose.WriteString("\n\n")
			continue
		}
		switch {
		case !open:
			prose.WriteString(line)
		case slices.Contains([]string{"", "sh", "bash", "shell"}, language):
			shell.WriteString(line)
		}
	}
	var lines []string
	for line := range strings.Lines(strings.ReplaceAll(shell.String(), "\\\n", " ")) {
		line, _, _ = strings.Cut(line, " #")
		lines = append(lines, line)
	}
	// A span never crosses a blank line, so a stray backtick spoils one paragraph.
	for paragraph := range strings.SplitSeq(prose.String(), "\n\n") {
		for _, m := range codeSpan.FindAllStringSubmatch(paragraph, -1) {
			lines = append(lines, m[1]+m[2])
		}
	}
	var commands []string
	for _, line := range lines {
		if line = strings.Join(strings.Fields(line), " "); strings.HasPrefix(line, "mulix ") {
			commands = append(commands, line)
		}
	}
	return commands
}

// checkCommand says what mulix does not know in a command line, "" when it
// knows all of it.
func checkCommand(root *cobra.Command, line string) string {
	words := commandWord.FindAllString(strings.NewReplacer("[", " ", "]", " ", "...", "").Replace(line), -1)[1:]
	for i, word := range words {
		if !strings.Contains(word, "|") || strings.ContainsAny(word[:1], "<\"'") {
			continue
		}
		// `a|b` stands for either.
		for choice := range strings.SplitSeq(word, "|") {
			either := slices.Concat([]string{"mulix"}, words[:i], []string{choice}, words[i+1:])
			if missing := checkCommand(root, strings.Join(either, " ")); missing != "" {
				return missing
			}
		}
		return ""
	}
	cmd := root
	for len(words) > 0 && cmd.HasSubCommands() {
		i := slices.IndexFunc(cmd.Commands(), func(c *cobra.Command) bool { return c.Name() == words[0] })
		if i < 0 {
			if strings.HasPrefix(words[0], "-") || strings.HasPrefix(words[0], "<") {
				break
			}
			return "command " + cmd.CommandPath() + " " + words[0]
		}
		cmd, words = cmd.Commands()[i], words[1:]
	}
	var args []string
	for i := 0; i < len(words); i++ {
		name, _, inline := strings.Cut(words[i], "=")
		if !strings.HasPrefix(name, "--") {
			args = append(args, words[i])
			continue
		}
		flag := cmd.Flags().Lookup(name[2:])
		if flag == nil {
			flag = cmd.InheritedFlags().Lookup(name[2:])
		}
		if flag == nil {
			return "flag " + name + " of " + cmd.CommandPath()
		}
		if flag.NoOptDefVal == "" && !inline {
			i++
		}
	}
	if len(args) == 0 {
		return ""
	}
	if err := cmd.ValidateArgs(args); err != nil {
		return "use of " + cmd.CommandPath() + ": " + err.Error()
	}
	switch placeholder := strings.HasPrefix(args[0], "<"); {
	case cmd.CommandPath() == "mulix state transition" && !placeholder:
		if !slices.ContainsFunc(flow.Table, func(tr flow.Transition) bool { return string(tr.Event) == args[0] }) {
			return "event " + args[0]
		}
	case cmd.CommandPath() == "mulix state set" && !placeholder && len(args) > 1:
		if err := setField(&flow.State{}, args[0], args[1]); err != nil {
			return err.Error()
		}
	}
	return ""
}

// What mulix installs, its setup skill and the README name only commands,
// flags, events and settable fields that this mulix has (AC-029).
func TestInstalledTextsNameOnlyCommandsMulixHas(t *testing.T) {
	texts := map[string]string{}
	for _, source := range []struct {
		fsys fs.FS
		root string
	}{{assets.Skills, "skills"}, {assets.Templates, "templates"}} {
		err := fs.WalkDir(source.fsys, source.root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || filepath.Ext(p) != ".md" {
				return err
			}
			data, err := fs.ReadFile(source.fsys, p)
			texts[p] = string(data)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, rel := range []string{"README.md", "assets/skills/setup-mulix/SKILL.md"} {
		data, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		texts[rel] = string(data)
	}

	root, checked := NewRootCmd(), 0
	for name, text := range texts {
		for _, line := range mulixCommands(text) {
			checked++
			if missing := checkCommand(root, line); missing != "" {
				t.Errorf("%s: `%s` names a %s that mulix does not have", name, line, missing)
			}
		}
	}
	if checked < 100 {
		t.Errorf("found only %d commands; the reader misses some", checked)
	}
	shown := "Map ``- AC-001: `suite` `test` `` with `mulix a`,\nthen `mulix\nb`.\n\n```yaml\nmulix no\n```\n\n```\nmulix c \\\n  --d # why\n```\n1. `mulix e`\n\n   ```sh\n   mulix f\n   ```\n"
	if got, want := mulixCommands(shown), []string{"mulix c --d", "mulix f", "mulix a", "mulix b", "mulix e"}; !slices.Equal(got, want) {
		t.Errorf("read %q, want %q", got, want)
	}
	for _, wrong := range []string{"mulix publish", "mulix state advance", "mulix state transition design-approved", "mulix state set spec_approved true", "mulix task done 1 --receipt x", "mulix tracker publish spec-1 --expect T", "mulix tracker close task-1"} {
		if checkCommand(root, wrong) == "" {
			t.Errorf("`%s` should be found out", wrong)
		}
	}

	// The fields a skill reads are those of the state, of the quality policy or
	// of a command's output.
	fields := map[string]bool{
		"apply_patch": true, "file_path": true, // hook input
		"runtime_dir": true, "scratch_dir": true, // mulix context show
		"task_order": true, // mulix state show
	}
	var collect func(reflect.Type)
	seen := map[reflect.Type]bool{}
	collect = func(typ reflect.Type) {
		for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice || typ.Kind() == reflect.Map {
			typ = typ.Elem()
		}
		if typ.Kind() != reflect.Struct || seen[typ] {
			return
		}
		seen[typ] = true
		for i := range typ.NumField() {
			tag, _, _ := strings.Cut(typ.Field(i).Tag.Get("yaml"), ",")
			fields[tag] = true
			collect(typ.Field(i).Type)
		}
	}
	collect(reflect.TypeFor[flow.State]())
	collect(reflect.TypeFor[quality.Policy]())
	for name, text := range texts {
		if !strings.HasPrefix(name, "skills/") {
			continue
		}
		for _, m := range fieldSpan.FindAllStringSubmatch(text, -1) {
			if !fields[m[1]] {
				t.Errorf("%s names the field %s, which mulix does not have", name, m[1])
			}
		}
	}
}
