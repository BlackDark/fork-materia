package commands

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newRolledBackEnv has published a version 2 whose a.service crashes, and rolled it back
func newRolledBackEnv(t *testing.T) *retryEnv {
	t.Helper()
	e := newRetryEnv(t).settling()
	e.m.Rollback = true
	e.publish("2", "a", "b")
	e.host.crashes["registry.test/a:2"] = true
	require.ErrorIs(t, executeUpdate(context.Background(), e.m, e.plan(), true), ErrRolledBack)
	e.host.calls = nil
	return e
}

func (e *retryEnv) holdFile() string {
	return filepath.Join(e.m.OutputDir, "held-revision.toml")
}

func (e *retryEnv) retryDue() {
	e.t.Helper()
	data, err := os.ReadFile(e.holdFile())
	require.NoError(e.t, err)
	due := regexp.MustCompile(`(?m)^(next_retry = ).*$`).ReplaceAll(data, []byte("${1}2000-01-01T00:00:00Z"))
	require.NoError(e.t, os.WriteFile(e.holdFile(), due, 0o644))
}

func TestHeldRevision_IsNotAppliedAgain(t *testing.T) {
	e := newRolledBackEnv(t)

	for range 2 {
		require.NoError(t, e.update())
	}

	assert.Empty(t, e.host.calls)
	assert.Equal(t, "registry.test/a:1", e.host.running["a.service"])
	assert.Equal(t, "registry.test/b:1", e.host.running["b.service"])
	assert.FileExists(t, e.holdFile())
}

func TestHeldRevision_DriftIsStillCorrected(t *testing.T) {
	e := newRolledBackEnv(t)
	unit := filepath.Join(e.host.quadletDir, "a", "a.container")
	require.NoError(t, os.WriteFile(unit, []byte("[Container]\nImage=registry.test/drifted:1\n"), 0o644))

	require.NoError(t, e.update())

	content, err := os.ReadFile(unit)
	require.NoError(t, err)
	assert.Contains(t, string(content), "registry.test/a:1")
	assert.Equal(t, "registry.test/a:1", e.host.running["a.service"])
}

func TestHeldRevision_NextCommitIsApplied(t *testing.T) {
	e := newRolledBackEnv(t)
	e.publish("3", "a", "b")

	require.NoError(t, e.update())

	assert.Equal(t, "registry.test/a:3", e.host.running["a.service"])
	assert.NoFileExists(t, e.holdFile())
}

func TestHeldRevision_IsRetriedLaterAndHeldLonger(t *testing.T) {
	e := newRolledBackEnv(t)
	e.retryDue()

	require.ErrorIs(t, executeUpdate(context.Background(), e.m, e.plan(), true), ErrRolledBack)

	data, err := os.ReadFile(e.holdFile())
	require.NoError(t, err)
	assert.Contains(t, string(data), "attempts = 2")
}

func TestHeldRevision_IsReleasedOnceItWorks(t *testing.T) {
	e := newRolledBackEnv(t)
	delete(e.host.crashes, "registry.test/a:2")
	e.retryDue()

	require.NoError(t, e.update())

	assert.Equal(t, "registry.test/a:2", e.host.running["a.service"])
	assert.NoFileExists(t, e.holdFile())
}

func TestHeldRevision_CanBeForced(t *testing.T) {
	e := newRolledBackEnv(t)
	delete(e.host.crashes, "registry.test/a:2")

	require.NoError(t, e.m.ForceRetry(context.Background()))
	require.NoError(t, e.update())

	assert.Equal(t, "registry.test/a:2", e.host.running["a.service"])
}

func TestHeldRevision_AppliesToResourceOnlyModeToo(t *testing.T) {
	e := newRolledBackEnv(t)
	e.m.Planner.OnlyResources = true

	require.NoError(t, e.update())

	content, err := os.ReadFile(filepath.Join(e.host.quadletDir, "a", "a.container"))
	require.NoError(t, err)
	assert.Contains(t, string(content), "registry.test/a:1")
}
