// Package assets embeds Mulix resources for offline project setup and updates.
package assets

import "embed"

// Skills embeds the phase skills; setup-mulix is distributed separately for
// bootstrap. The SKILL.md of mulix-specify, -tasks, -build and -verify are
// generated from upstream by scripts/sync-mattpocock.sh.
//
//go:embed skills/mulix-*
var Skills embed.FS

//go:embed templates
var Templates embed.FS

//go:embed presets
var Presets embed.FS

// MattPocock holds the pinned Matt Pocock leaf skills
// (mattpocock/skills/<name>/, whole directories) that the phases call, vendored
// verbatim by scripts/sync-mattpocock.sh except for tdd's pointer to the review
// stage, plus the upstream LICENSE and a VERSION stamp.
//
//go:embed mattpocock
var MattPocock embed.FS
