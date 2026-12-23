package lockfile

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// MachineDirEnv overrides where machine-wide locks live. Tests and hosts
// that share one cache across users set it; otherwise the user cache
// directory holds them.
const MachineDirEnv = "MULIX_LOCK_DIR"

// VerifyKey names the machine-wide lock a full verification of project holds.
// project is the directory of the Git repository, which all its worktrees
// share: one full run per project at a time, whatever worktree it is in.
func VerifyKey(project string) string {
	return fmt.Sprintf("verify-%x", sha256.Sum256([]byte(project)))
}

// MachineDir is the directory of machine-wide locks.
func MachineDir() (string, error) {
	if dir := os.Getenv(MachineDirEnv); dir != "" {
		if !filepath.IsAbs(dir) {
			return "", fmt.Errorf("%s must be an absolute path, got %q", MachineDirEnv, dir)
		}
		return dir, nil
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("no user cache directory for machine locks (set %s): %w", MachineDirEnv, err)
	}
	return filepath.Join(cache, "mulix", "locks"), nil
}

// MachineLock is a held machine-wide lock.
type MachineLock struct {
	f      *os.File
	holder string
}

// Release lets the next waiter run. The lock file stays: unlinking it could
// create a second lock inode while another process waits on the first. The
// holder note is cleared before unlocking, so it never names a past holder
// after the next one wrote its own.
func (l *MachineLock) Release() error {
	if l == nil || l.f == nil {
		return nil
	}
	err := errors.Join(os.WriteFile(l.holder, nil, 0600), unlock(l.f), l.f.Close())
	l.f = nil
	return err
}

// AcquireMachine waits, without a deadline, for the machine-wide lock key
// and returns it held. holder describes this run (change, worktree, process)
// and is written into the lock file for waiters to read. waiting is called
// with the current holder's description when the lock is busy, and again
// whenever that holder changes. Only ctx ends the wait.
func AcquireMachine(ctx context.Context, key, holder string, waiting func(current string)) (*MachineLock, error) {
	if key == "" || strings.Trim(key, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" {
		return nil, fmt.Errorf("invalid lock key %q", key)
	}
	dir, err := MachineDir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, key+".lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	// The holder note is a file of its own: Windows locks are mandatory, so
	// waiters cannot read a locked byte range of the lock file itself.
	note := filepath.Join(dir, key+".holder")
	last := "\x00"
	for {
		acquired, err := tryLock(f)
		if err != nil {
			f.Close()
			return nil, err
		}
		if acquired {
			if err := os.WriteFile(note, []byte(holder+"\n"), 0600); err != nil {
				_ = unlock(f)
				f.Close()
				return nil, err
			}
			return &MachineLock{f: f, holder: note}, nil
		}
		if current := readHolder(note); current != last && waiting != nil {
			last = current
			waiting(current)
		}
		timer := time.NewTimer(500 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			f.Close()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

func readHolder(note string) string {
	f, err := os.Open(note)
	if err != nil {
		return ""
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 4096))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}
