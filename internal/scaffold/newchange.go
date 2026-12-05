// Package scaffold materializes project resources and allocates date-named
// runtime change directories without migrating old IDs.
package scaffold

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/z-fenix/mulix-coding/internal/layout"
)

const (
	SpecsDir   = layout.SpecsDir
	ChangesDir = layout.ChangesDir
)

var nonSlugChars = regexp.MustCompile(`[^a-z0-9]+`)

// Slugify keeps the existing lower-case ASCII slug policy.
func Slugify(s string) string {
	s = strings.ToLower(s)
	s = nonSlugChars.ReplaceAllString(s, "-")
	return strings.Trim(s, "-")
}

type NewChange struct {
	Change     string // e.g. 2026-10-14-add-login
	RuntimeDir string // root-relative
	Slug       string
}

func changeCandidate(date, slug string, attempt int) string {
	base := date + "-" + slug
	if attempt == 1 {
		return base
	}
	return fmt.Sprintf("%s-%d", base, attempt)
}

// CreateRuntimeIssueChangeDir captures the local date once and reserves a
// change ID with its runtime tests and issues directories. It never creates
// the legacy docs directories (ADR 0008), but an ID an existing legacy change
// holds there is not reused.
func CreateRuntimeIssueChangeDir(root, title string) (NewChange, error) {
	return createChangeDirAt(root, title, time.Now())
}

func createChangeDirAt(root, title string, now time.Time) (NewChange, error) {
	slug := Slugify(title)
	if slug == "" {
		return NewChange{}, fmt.Errorf("scaffold: %q has no usable slug characters", title)
	}
	date := now.Format("2006-01-02")
	for _, parent := range []string{layout.RuntimeDir, SpecsDir, ChangesDir} {
		probe, err := projectFilePath(root, parent+"/.probe")
		if err != nil {
			return NewChange{}, err
		}
		if parent == layout.RuntimeDir {
			if err := os.MkdirAll(filepath.Dir(probe), 0o755); err != nil {
				return NewChange{}, fmt.Errorf("scaffold: creating %s: %w", parent, err)
			}
		}
	}
	for attempt := 1; ; attempt++ {
		change := changeCandidate(date, slug, attempt)
		nc := NewChange{Change: change, Slug: slug, RuntimeDir: layout.ChangeRuntimeDir(change)}
		runtime := filepath.Join(root, filepath.FromSlash(nc.RuntimeDir))
		legacy := []string{filepath.Join(root, filepath.FromSlash(SpecsDir), change), filepath.Join(root, filepath.FromSlash(ChangesDir), change)}
		taken, err := anyExists(append([]string{runtime, filepath.Join(runtime, layout.TestsDir)}, legacy...))
		if err != nil {
			return NewChange{}, err
		}
		if taken {
			continue
		}
		// Mkdir reserves this ID. This is not a lock or cross-directory transaction.
		if err := os.Mkdir(runtime, 0o755); err != nil {
			if os.IsExist(err) {
				continue
			}
			return NewChange{}, fmt.Errorf("scaffold: reserving %s: %w", nc.RuntimeDir, err)
		}
		// Recheck legacy collisions after reserving the runtime name.
		if taken, err := anyExists(legacy); err != nil || taken {
			_ = os.Remove(runtime)
			if err != nil {
				return NewChange{}, err
			}
			continue
		}
		created := []string{runtime}
		retry := false
		for _, dir := range []string{filepath.Join(runtime, layout.TestsDir), filepath.Join(runtime, layout.RuntimeIssuesDir)} {
			if err := os.Mkdir(dir, 0o755); err != nil {
				// Remove only this attempt's new empty directories, never recursively.
				for i := len(created) - 1; i >= 0; i-- {
					_ = os.Remove(created[i])
				}
				if os.IsExist(err) {
					retry = true
					break
				}
				return NewChange{}, fmt.Errorf("scaffold: creating %s: %w", dir, err)
			}
			created = append(created, dir)
		}
		if retry {
			continue
		}
		return nc, nil
	}
}

// anyExists reports whether any of dirs exists as a file or directory.
func anyExists(dirs []string) (bool, error) {
	for _, dir := range dirs {
		if _, err := os.Lstat(dir); err == nil {
			return true, nil
		} else if !os.IsNotExist(err) {
			return false, fmt.Errorf("scaffold: inspecting candidate %s: %w", dir, err)
		}
	}
	return false, nil
}
