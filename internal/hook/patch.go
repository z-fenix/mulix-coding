package hook

import "strings"

// Codex apply_patch file headers, per codex-rs/apply-patch at rust-v0.172.0.
// Codex trims each line before matching a header and takes the rest of the
// line verbatim as the path. Trimming every line here, including Move to
// lines Codex only right-trims, can only add paths to check, never hide one.
var patchFileMarkers = []string{"*** Add File: ", "*** Delete File: ", "*** Update File: ", "*** Move to: "}

// PatchPaths returns every path a Codex apply_patch body names as a file to
// add, delete, update, or move to, in order. A body with no recognizable
// header names no paths.
func PatchPaths(patch string) []string {
	var paths []string
	for _, line := range strings.Split(patch, "\n") {
		trimmed := strings.TrimSpace(line)
		for _, marker := range patchFileMarkers {
			if rest, ok := strings.CutPrefix(trimmed, marker); ok {
				if rest != "" {
					paths = append(paths, rest)
				}
				break
			}
		}
	}
	return paths
}
