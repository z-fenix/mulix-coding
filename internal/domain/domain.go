// Package domain records where a project keeps its glossary and ADRs, so
// workflow v2 changes can update them during specify and design. The
// registration only widens Write/Edit permission for those exact
// locations; it is derived from the project's domain guidance at setup.
package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// ConfigPath is the project-relative registration file.
const ConfigPath = ".mulix/domain.json"

// GuidancePath is the domain guidance setup writes and reads links from.
const GuidancePath = "docs/agents/domain.md"

// Config lists project-relative, slash-separated glossary files and ADR
// directories.
type Config struct {
	Glossary []string `json:"glossary"`
	ADRDirs  []string `json:"adr_dirs"`
}

// Load reads the registration. A missing file is an empty registration.
// Any malformed or unsafe entry rejects the whole file: the caller grants
// nothing rather than guessing which part is intended.
func Load(root string) (Config, error) {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(ConfigPath)))
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, nil
	}
	if err != nil {
		return Config{}, err
	}
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		return Config{}, fmt.Errorf("domain: %s: %w", ConfigPath, err)
	}
	if err := c.Validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}

// Save writes the registration with stable ordering.
func Save(root string, c Config, write func(path string, data []byte, mode os.FileMode) error) error {
	if err := c.Validate(); err != nil {
		return err
	}
	c = c.normalized()
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return write(filepath.Join(root, filepath.FromSlash(ConfigPath)), append(data, '\n'), 0o644)
}

// Validate rejects entries that could widen permission beyond a domain
// document: the project root, paths escaping it, and Mulix or Git control
// directories.
func (c Config) Validate() error {
	for _, g := range c.Glossary {
		if !safeRel(g) || !strings.HasSuffix(g, ".md") {
			return fmt.Errorf("domain: unsafe glossary path %q", g)
		}
	}
	for _, d := range c.ADRDirs {
		if !safeRel(d) {
			return fmt.Errorf("domain: unsafe ADR directory %q", d)
		}
	}
	return nil
}

func (c Config) normalized() Config {
	out := Config{Glossary: slices.Clone(c.Glossary), ADRDirs: slices.Clone(c.ADRDirs)}
	for _, list := range []*[]string{&out.Glossary, &out.ADRDirs} {
		if *list == nil {
			*list = []string{}
		}
		slices.Sort(*list)
		*list = slices.Compact(*list)
	}
	return out
}

func safeRel(rel string) bool {
	if rel == "" || rel == "." || strings.ContainsAny(rel, `\:`) || path.IsAbs(rel) || filepath.IsAbs(filepath.FromSlash(rel)) {
		return false
	}
	if path.Clean(rel) != rel || rel == ".." || strings.HasPrefix(rel, "../") {
		return false
	}
	first, _, _ := strings.Cut(rel, "/")
	return !strings.EqualFold(first, ".mulix") && !strings.EqualFold(first, ".git")
}

var markdownLink = regexp.MustCompile(`\[[^\]]*\]\(([^)\s]+)\)`)

// Discover derives the registration from the links in the project's domain
// guidance: a link to a GLOSSARY.md file registers that glossary, and a
// link to an adr directory registers that ADR directory. Links that leave
// the project, point at absolute locations or are otherwise unsafe are
// ignored. Missing guidance registers nothing.
func Discover(root string) (Config, error) {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(GuidancePath)))
	if errors.Is(err, os.ErrNotExist) {
		return Config{}.normalized(), nil
	}
	if err != nil {
		return Config{}, err
	}
	var c Config
	for _, m := range markdownLink.FindAllStringSubmatch(string(data), -1) {
		target, _, _ := strings.Cut(m[1], "#")
		if target == "" || strings.Contains(target, "://") || strings.HasPrefix(target, "/") {
			continue
		}
		rel := path.Clean(path.Join(path.Dir(GuidancePath), target))
		if !safeRel(rel) {
			continue
		}
		switch base := path.Base(rel); {
		case base == "GLOSSARY.md":
			c.Glossary = append(c.Glossary, rel)
		case base == "adr":
			c.ADRDirs = append(c.ADRDirs, rel)
		}
	}
	return c.normalized(), nil
}
