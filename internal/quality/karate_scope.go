package quality

import (
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/z-fenix/mulix-coding/internal/fileutil"
	"github.com/z-fenix/mulix-coding/internal/layout"
)

const KarateFormat = "karate-jsonl"
const KarateVersion = "2.1.5.RC1"

// KaratePolicy is typed because paths, reporting flags and selection are owned
// by the runner. This suite never executes user-provided argv.
type KaratePolicy struct {
	Version     string   `yaml:"version" json:"version"`
	SHA256      string   `yaml:"sha256" json:"sha256"`
	Environment string   `yaml:"environment,omitempty" json:"environment,omitempty"`
	Env         []string `yaml:"env,omitempty" json:"env,omitempty"`
}

var fullSHA256 = regexp.MustCompile(`^[a-f0-9]{64}$`)
var envKeyPattern = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,127}$`)

func validKarateEnv(names []string) bool {
	seen := map[string]bool{}
	for _, name := range names {
		upper := strings.ToUpper(name)
		if seen[upper] || !envKeyPattern.MatchString(name) || strings.HasPrefix(upper, "KARATE_") || strings.HasPrefix(upper, "MULIX_") || strings.HasPrefix(upper, "JAVA_") {
			return false
		}
		switch upper {
		case "PATH", "HOME", "USERPROFILE", "SYSTEMROOT", "WINDIR", "TEMP", "TMP", "TMPDIR", "CLASSPATH", "JDK_JAVA_OPTIONS", "_JAVA_OPTIONS":
			return false
		}
		seen[upper] = true
	}
	return true
}

func validSuite(s Suite) bool {
	if !regexpSuiteID.MatchString(s.ID) {
		return false
	}
	if s.Format != KarateFormat {
		return s.Karate == nil && (s.Format == "go-json" || s.Format == "json") && len(s.Command) > 0 && strings.TrimSpace(s.Command[0]) != ""
	}
	k := s.Karate
	return k != nil && k.Version == KarateVersion && fullSHA256.MatchString(k.SHA256) &&
		strings.Trim(k.SHA256, "0") != "" && len(s.Command) == 0 && s.CWD == "" &&
		(k.Environment == "" || regexpSuiteID.MatchString(k.Environment)) && validKarateEnv(k.Env)
}

func runtimeTestsRoot(p Project) string {
	return layout.ChangeRuntimePath(p.Change, layout.TestsDir)
}

func runtimeTestGroup(p Project, rel string) string {
	rel, ok := strings.CutPrefix(rel, runtimeTestsRoot(p)+"/")
	if !ok {
		return ""
	}
	return layout.RuntimeTestGroup(rel)
}

type karateSelection struct {
	Features []string // project-relative, not scratch paths
	Helpers  []string
}

// karateInputs is shared by fingerprinting and execution: every feature the
// change owns is an entry, whatever task or the final group it was written
// for. Helpers never are.
func karateInputs(p Project, suite Suite) (karateSelection, error) {
	var out karateSelection
	base := runtimeTestsRoot(p)
	probe, err := fileutil.ControlPath(p.Root, path.Join(base, ".mulix-probe"), false)
	if err != nil {
		return out, err
	}
	physical := filepath.Dir(probe)
	err = filepath.WalkDir(physical, func(full string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		inside, err := filepath.Rel(physical, full)
		if err != nil {
			return err
		}
		rel := path.Join(base, filepath.ToSlash(inside))
		group := runtimeTestGroup(p, rel)
		if group == "" || !d.Type().IsRegular() {
			return fmt.Errorf("Karate tests must contain only regular authored sources: %s", rel)
		}
		if _, err := fileutil.ControlPath(p.Root, rel, false); err != nil {
			return err
		}
		if digits, isTask := strings.CutPrefix(group, "task-"); p.TaskSet != nil && isTask {
			id, err := strconv.Atoi(digits)
			if err != nil {
				return fmt.Errorf("invalid Karate task group %s", group)
			}
			if !p.TaskSet.Active(id) {
				if _, retired := p.TaskSet.RetiredTask(id); retired {
					return nil
				}
				return fmt.Errorf("Karate feature uses an unapproved task ID: %s", rel)
			}
		}
		if group == "helpers" {
			out.Helpers = append(out.Helpers, rel)
		} else {
			out.Features = append(out.Features, rel)
		}
		return nil
	})
	if err != nil {
		return out, err
	}
	slices.Sort(out.Features)
	slices.Sort(out.Helpers)
	if len(out.Features) == 0 {
		return out, fmt.Errorf("Karate suite %s has no feature entries in this change", suite.ID)
	}
	return out, nil
}
