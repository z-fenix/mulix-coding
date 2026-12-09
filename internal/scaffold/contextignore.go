package scaffold

import (
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/z-fenix/mulix-coding/internal/fileutil"
)

// Context files are local data, not vendor resources or update/force targets.
func ensureContextIgnore(root string) (bool, error) {
	p, err := fileutil.ControlPath(root, ".mulix/.gitignore", true)
	if err != nil {
		return false, err
	}
	data, err := os.ReadFile(p)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	mode := fs.FileMode(0644)
	if info, statErr := os.Stat(p); statErr == nil {
		mode = info.Mode().Perm()
	}
	result, added := appendMissingLines(string(data), []string{"/context.json", "/sessions/", "/.locks/"})
	if len(added) == 0 {
		return false, nil
	}
	return true, fileutil.WriteFile(p, []byte(result), mode)
}

// appendMissingLines appends each of lines that original lacks as a whole
// line, keeping every existing line and the file's CRLF line endings. It
// returns the new text and the lines it added, in order.
func appendMissingLines(original string, lines []string) (string, []string) {
	newline := "\n"
	if strings.Contains(original, "\r\n") {
		newline = "\r\n"
	}
	present := strings.Split(strings.ReplaceAll(original, "\r\n", "\n"), "\n")
	result := original
	var added []string
	for _, line := range lines {
		if slices.Contains(present, line) {
			continue
		}
		if result != "" && !strings.HasSuffix(result, "\n") {
			result += newline
		}
		result += line + newline
		added = append(added, line)
	}
	return result, added
}
