package lock

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type locker interface {
	Lock() error
	LockOrWait(context.Context) error
	Unlock() error
	Close() error
}

// contend checks what a second locker sees while the first one holds the lock
func contend(t *testing.T, build func(timeout int) locker) {
	t.Helper()
	holder := build(0)
	require.NoError(t, holder.LockOrWait(t.Context()))

	impatient := build(1)
	require.ErrorIs(t, impatient.Lock(), ErrLockInUse)
	require.ErrorIs(t, impatient.LockOrWait(t.Context()), ErrLockTimeout)

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, build(0).LockOrWait(canceled), context.Canceled)

	// a timeout of 0 waits until the lock is free
	patient := build(0)
	acquired := make(chan error, 1)
	go func() { acquired <- patient.LockOrWait(t.Context()) }()
	select {
	case err := <-acquired:
		t.Fatalf("lock returned while still held: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	require.NoError(t, holder.Unlock())
	select {
	case err := <-acquired:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("lock was never acquired")
	}
}

func TestFileLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lockfile")
	contend(t, func(timeout int) locker {
		l, err := NewFileLock(path, timeout)
		require.NoError(t, err)
		t.Cleanup(func() { _ = l.Close() })
		return l
	})
}

func TestFileLock_LockReportsUnusablePath(t *testing.T) {
	l, err := NewFileLock(filepath.Join(t.TempDir(), "missing", "lockfile"), 0)
	require.NoError(t, err)
	require.ErrorIs(t, l.Lock(), os.ErrNotExist)
}

func TestDbusLock(t *testing.T) {
	daemon, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("dbus-daemon not installed")
	}
	socket := filepath.Join(t.TempDir(), "bus")
	cmd := exec.Command(daemon, "--session", "--nofork", "--address=unix:path="+socket)
	require.NoError(t, cmd.Start())
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	require.Eventually(t, func() bool {
		_, err := os.Stat(socket)
		return err == nil
	}, 5*time.Second, 20*time.Millisecond)

	contend(t, func(timeout int) locker {
		l, err := NewDbusLocker(socket, timeout)
		require.NoError(t, err)
		t.Cleanup(func() { _ = l.Close() })
		return l
	})
}
