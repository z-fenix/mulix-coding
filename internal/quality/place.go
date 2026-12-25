package quality

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// A merge queue runs every test of a batch, by default on this machine. A
// project may name places (运行位置, ADR 0020) where it can run instead. mulix
// puts the command that enters the place before each of the project's own; it
// moves no files, but has prepare, every list and every suite say which commit
// they ran on.

// Place is one such place.
type Place struct {
	// Command runs the rest of its arguments there, in the same directory of
	// the project and with the variables mulix sets. Its program may be named
	// from the project's root; its other words are passed on as they are, to a
	// command that starts in the directory of the suite.
	Command []string `yaml:"command" json:"command"`
	// Preflight checks, from this machine, that the place can be used.
	Preflight *Preflight `yaml:"preflight,omitempty" json:"preflight,omitempty"`
	// Shards is how many commands may run there at the same time.
	Shards int `yaml:"shards" json:"shards"`
}

func (p Policy) validatePlaces(root string) error {
	for _, name := range slices.Sorted(maps.Keys(p.Places)) {
		place := p.Places[name]
		owner := "place " + name
		if !regexpSuiteID.MatchString(name) {
			return fmt.Errorf("place name %q must be letters, digits, - and _", name)
		}
		if len(place.Command) == 0 || strings.TrimSpace(place.Command[0]) == "" {
			return fmt.Errorf("%s needs a command argv: what the suites' own commands run behind", owner)
		}
		if place.Shards < 1 || place.Shards > maxShards {
			return fmt.Errorf("%s needs shards, 1..%d: how many commands may run there at the same time", owner, maxShards)
		}
		if place.Preflight != nil {
			// It is a pointer: the defaults it fills in reach the policy.
			if err := place.Preflight.validate(root, owner); err != nil {
				return err
			}
		}
	}
	return nil
}

// elsewhere is a place in use for one commit. A nil one is this machine.
type elsewhere struct {
	name    string
	command []string
	commit  string
	shards  int

	mu    sync.Mutex
	wrong []string
}

// openPlace runs the preflight of the place called name, in the project at
// root, and returns the place for commands on commit.
func openPlace(ctx context.Context, root string, policy Policy, name, commit string, log io.Writer) (*elsewhere, error) {
	if name == "" {
		return nil, nil
	}
	place, ok := policy.Places[name]
	if !ok {
		known := "it names none"
		if len(policy.Places) > 0 {
			known = "it names " + strings.Join(slices.Sorted(maps.Keys(policy.Places)), ", ")
		}
		return nil, fmt.Errorf("%s has no place %q; %s", PolicyPath, name, known)
	}
	if place.Preflight != nil {
		if err := place.Preflight.run(ctx, root, log); err != nil {
			if ctx.Err() != nil {
				return nil, err
			}
			return nil, fmt.Errorf("place %s is not ready: %w; no suite ran and nothing was recorded. mulix goes to no other place by itself: get this one ready, or name another", name, err)
		}
	}
	return &elsewhere{name: name, command: fromRoot(root, place.Command), commit: commit, shards: place.Shards}, nil
}

// fromRoot is a command whose program, when it is a file of the project, is
// found whatever directory the command runs in.
func fromRoot(root string, command []string) []string {
	command = slices.Clone(command)
	if program := filepath.FromSlash(command[0]); filepath.Base(program) != program && !filepath.IsAbs(program) {
		command[0] = filepath.Join(root, program)
	}
	return command
}

// argv is what this machine starts for the project's command.
func (e *elsewhere) argv(command []string) []string {
	if e == nil {
		return command
	}
	return append(slices.Clone(e.command), command...)
}

func (e *elsewhere) env(environ []string) []string {
	if e == nil {
		return environ
	}
	return append(environ, CommitEnv+"="+e.commit)
}

// prove checks that a command run there used the commit it was given: by the
// line it prints. Without that nothing it reports counts. how says how it
// ended. A run that was stopped says nothing about the place.
func (e *elsewhere) prove(ctx context.Context, what string, stdout []byte, how string) error {
	if e == nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var used []string
	for line := range bytes.Lines(stdout) {
		if commit, ok := commitLine(line); ok && !slices.Contains(used, commit) {
			used = append(used, commit)
		}
	}
	if slices.Equal(used, []string{e.commit}) {
		return nil
	}
	why := fmt.Sprintf("%s ran on %s at place %s, not on %s", what, strings.Join(used, " and "), e.name, e.commit)
	if len(used) == 0 {
		why = fmt.Sprintf(`%s did not say which commit it ran on at place %s: it has to print {"commit":"…"} with the one it used, here %s. How it ended: %s`, what, e.name, e.commit, how)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.wrong = append(e.wrong, why)
	return errors.New(why)
}

// misled is the error of a run in which a command did not prove its commit: the
// whole run counts for nothing, and no change is to blame.
func (e *elsewhere) misled() error {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.wrong) == 0 {
		return nil
	}
	slices.Sort(e.wrong)
	told := e.wrong[:min(3, len(e.wrong))]
	more := ""
	if n := len(e.wrong) - len(told); n > 0 {
		more = fmt.Sprintf("; and %d more command(s) likewise", n)
	}
	return errors.New(strings.Join(told, "; ") + more)
}

// lost says why a command's end at the place is the place's trouble and no
// result, in words, or returns "": ssh ends with 255 when it loses its
// connection, and a shell with 126 or 127 when it cannot start a command.
func (e *elsewhere) lost(exit int) string {
	if e == nil {
		return ""
	}
	switch exit {
	case 126, 127:
		return fmt.Sprintf("a command could not be started at place %s (exit %d)", e.name, exit)
	case 255:
		return fmt.Sprintf("the command that enters place %s ended with exit 255, as ssh does when it loses its connection", e.name)
	}
	return ""
}

// how a command ended, for a message.
func (c captured) how(err error) string {
	how := fmt.Sprintf("exited %d", c.exit)
	if err != nil {
		how = "could not run: " + err.Error()
	} else if c.incomplete != "" {
		how = c.why
	}
	if said := oneLine(excerpt(c.stderr)); said != "" {
		how += ": " + strings.ToValidUTF8(said[max(0, len(said)-300):], "")
	}
	return how
}
