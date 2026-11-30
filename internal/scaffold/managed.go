package scaffold

import (
	"bytes"
	"io/fs"
	"path"
	"sort"

	"github.com/z-fenix/mulix-coding/assets"
)

// managedFile is one file mulix installs into a project and keeps up to
// date: its root-relative, slash-separated destination and its bundled
// content.
type managedFile struct {
	Rel  string
	Data []byte
}

// Mode returns the permission bits to install f with: executable for
// scripts (a "#!" first line), since several embedded skills run their
// helpers directly rather than through `bash <script>`.
func (f managedFile) Mode() fs.FileMode {
	if bytes.HasPrefix(f.Data, []byte("#!")) {
		return 0o755
	}
	return 0o644
}

// SuperpowersDir is where the embedded superpowers skills' license and
// version stamp are installed. The skills themselves go to each host's
// project skills directory, like mulix's own.
const SuperpowersDir = ".mulix/superpowers"

// MattPocockDir is where the embedded Matt Pocock skills' license and
// version stamp are installed; the skills go to each host's skills dir.
const MattPocockDir = ".mulix/mattpocock"

// managedFiles lists every file init installs and update refreshes, in a
// stable order:
//
//   - for each requested host, mulix's phase skills:
//     assets/skills/<name>/** → <host skills dir>/<name>/**, with
//     SkillsDirPlaceholder in the body replaced by that directory
//   - for each requested host, every embedded superpowers skill, whole
//     directory (SKILL.md plus its prompts, references, and scripts):
//     assets/superpowers/skills/<name>/** → <host skills dir>/<name>/**,
//     copied verbatim (no placeholder substitution)
//   - for each requested host, every embedded Matt Pocock leaf skill, whole
//     directory, copied verbatim:
//     assets/mattpocock/skills/<name>/** → <host skills dir>/<name>/**
//   - the superpowers license and version: → .mulix/superpowers/
//   - the Matt Pocock license and version: → .mulix/mattpocock/
//   - templates: assets/templates/* → .mulix/templates/*
//
// The constitution is deliberately not here: it's seeded once by init and
// is the user's document from then on.
func managedFiles(hosts []Host) ([]managedFile, error) {
	var out []managedFile
	add := func(fsys fs.FS, srcRoot, destRoot string, substituteSkillsDir bool) error {
		return fs.WalkDir(fsys, srcRoot, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := fs.ReadFile(fsys, p)
			if err != nil {
				return err
			}
			if substituteSkillsDir {
				data = bytes.ReplaceAll(data, []byte(SkillsDirPlaceholder), []byte(destRoot))
			}
			rel := path.Join(destRoot, p[len(srcRoot)+1:])
			out = append(out, managedFile{Rel: rel, Data: data})
			return nil
		})
	}
	// mulix's own skills are host-aware; the embedded superpowers and Matt
	// Pocock skills are upstream content and install verbatim.
	skillSources := []struct {
		fsys       fs.FS
		srcRoot    string
		substitute bool
	}{{assets.Skills, "skills", true}, {assets.Superpowers, "superpowers/skills", false}, {assets.MattPocock, "mattpocock/skills", false}}
	for _, h := range hosts {
		for _, src := range skillSources {
			if err := add(src.fsys, src.srcRoot, h.skillsDir(), src.substitute); err != nil {
				return nil, err
			}
		}
	}
	for _, vendor := range []struct {
		fsys    fs.FS
		srcRoot string
		dest    string
	}{{assets.Superpowers, "superpowers", SuperpowersDir}, {assets.MattPocock, "mattpocock", MattPocockDir}} {
		for _, name := range []string{"LICENSE", "VERSION"} {
			data, err := fs.ReadFile(vendor.fsys, vendor.srcRoot+"/"+name)
			if err != nil {
				return nil, err
			}
			out = append(out, managedFile{Rel: path.Join(vendor.dest, name), Data: data})
		}
	}
	if err := add(assets.Templates, "templates", ".mulix/templates", false); err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Rel < out[j].Rel })
	return out, nil
}
