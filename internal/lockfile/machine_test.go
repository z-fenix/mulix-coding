package lockfile

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestMachineLockQueuesAndNamesTheHolder(t *testing.T) {
	t.Setenv(MachineDirEnv, t.TempDir())
	first, err := AcquireMachine(context.Background(), VerifyKey, "change a in /work/a (pid 1)", nil)
	if errors.Is(err, ErrUnsupported) {
		t.Skip("no file locks on this platform")
	}
	if err != nil {
		t.Fatal(err)
	}
	seen := make(chan string, 4)
	got := make(chan *MachineLock, 1)
	go func() {
		second, err := AcquireMachine(context.Background(), VerifyKey, "change b in /work/b (pid 2)", func(current string) { seen <- current })
		if err != nil {
			t.Error(err)
		}
		got <- second
	}()
	select {
	case holder := <-seen:
		if !strings.Contains(holder, "change a in /work/a") {
			t.Fatalf("the waiter did not read the holder: %q", holder)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the second run did not wait for the first")
	}
	select {
	case <-got:
		t.Fatal("the second run acquired a held lock")
	case <-time.After(700 * time.Millisecond):
	}
	if err := first.Release(); err != nil {
		t.Fatal(err)
	}
	select {
	case second := <-got:
		if err := second.Release(); err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the waiter did not acquire the released lock")
	}
}

func TestMachineLockWaitEndsWithTheContext(t *testing.T) {
	t.Setenv(MachineDirEnv, t.TempDir())
	held, err := AcquireMachine(context.Background(), VerifyKey, "holder", nil)
	if errors.Is(err, ErrUnsupported) {
		t.Skip("no file locks on this platform")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := AcquireMachine(ctx, VerifyKey, "waiter", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a cancelled wait returned %v", err)
	}
}

func TestMachineDirMustBeAbsolute(t *testing.T) {
	t.Setenv(MachineDirEnv, "relative/locks")
	if _, err := MachineDir(); err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Fatalf("a relative lock directory was accepted: %v", err)
	}
}

func TestMachineDirDefaultsToTheUserCache(t *testing.T) {
	t.Setenv(MachineDirEnv, "")
	dir, err := MachineDir()
	if err != nil {
		t.Skipf("no user cache directory here: %v", err)
	}
	if !strings.HasSuffix(dir, "mulix/locks") && !strings.HasSuffix(dir, `mulix\locks`) {
		t.Fatalf("default lock directory = %q", dir)
	}
	if _, err := AcquireMachine(context.Background(), "Bad Key", "holder", nil); err == nil {
		t.Fatal("an invalid key was accepted")
	}
	var none *MachineLock
	if err := none.Release(); err != nil {
		t.Fatalf("releasing no lock failed: %v", err)
	}
}
