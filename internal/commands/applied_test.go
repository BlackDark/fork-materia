package commands

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"primamateria.systems/materia/pkg/manifests"
	"primamateria.systems/materia/pkg/services"
)

// publishEach installs every component at its own version
func (e *retryEnv) publishEach(versions map[string]string) string {
	e.t.Helper()
	files := map[string]string{}
	list := ""
	for _, name := range slices.Sorted(maps.Keys(versions)) {
		list += "\"" + name + "\","
		files["components/"+name+"/"+name+".container"] = "[Container]\nImage=registry.test/" + name + ":" + versions[name] + "\n"
		files["components/"+name+"/"+manifests.ComponentManifestFile] = "[[Services]]\nService = \"" + name + ".service\"\n"
	}
	files[manifests.MateriaManifestFile] = "[Hosts.testhost]\nComponents = [" + list + "]\n"
	return e.upstream.commitFiles(files)
}

// run executes an update whose outcome is checked through its effects
func (e *retryEnv) run() {
	e.t.Helper()
	_ = e.update()
}

func TestApplied_AdvancesWhileAnotherComponentIsHeldBack(t *testing.T) {
	e := newRetryEnv(t).settling()
	e.m.Rollback = true
	e.publishEach(map[string]string{"a": "1", "b": "1", "c": "1"})
	require.NoError(t, e.update())
	e.host.failPull["registry.test/c:2"] = errors.New("manifest unknown")
	for _, a := range []string{"1", "2", "3"} {
		e.publishEach(map[string]string{"a": a, "b": "1", "c": "2"})
		e.run()
	}
	require.Equal(t, "registry.test/a:3", e.image("a"))

	e.host.crashes["registry.test/b:2"] = true
	e.publishEach(map[string]string{"a": "3", "b": "2", "c": "2"})
	e.run()

	assert.Equal(t, "registry.test/a:3", e.image("a"))
	assert.Equal(t, "registry.test/b:1", e.image("b"))
	require.NoError(t, e.host.reload())
	assert.Equal(t, "registry.test/c:1", e.host.loaded["c.service"])
}

// failFirstRestart leaves a.service at version 2 after a restart that failed without a crash
func failFirstRestart(t *testing.T) *retryEnv {
	t.Helper()
	e := newRetryEnv(t).settling()
	e.m.Rollback = true
	e.publishEach(map[string]string{"a": "2", "b": "1"})
	e.host.failApply["a.service"] = services.ErrOperationTimedOut
	require.Error(t, e.update())
	require.NoFileExists(t, e.holdFile())
	return e
}

func TestApplied_CrashOnTheRetryRollsBack(t *testing.T) {
	e := failFirstRestart(t)
	delete(e.host.failApply, "a.service")
	e.host.crashes["registry.test/a:2"] = true

	e.run()

	assert.Equal(t, "registry.test/a:1", e.image("a"))
	assert.FileExists(t, e.holdFile())
}

func TestApplied_CrashOnTheRetryRollsBackAlongsideAnotherChange(t *testing.T) {
	e := failFirstRestart(t)
	delete(e.host.failApply, "a.service")
	e.host.crashes["registry.test/a:2"] = true
	e.publishEach(map[string]string{"a": "2", "b": "3"})

	e.run()

	// the source moves as a whole
	assert.Equal(t, "registry.test/a:1", e.image("a"))
	assert.Equal(t, "registry.test/b:1", e.image("b"))
	assert.FileExists(t, e.holdFile())
}

func TestApplied_CrashAfterALaterRevisionWasAppliedKeepsThatRevision(t *testing.T) {
	e := failFirstRestart(t)
	e.publishEach(map[string]string{"a": "2", "b": "3"})
	require.Error(t, e.update())
	delete(e.host.failApply, "a.service")
	e.host.crashes["registry.test/a:2"] = true
	e.backoffElapsed()

	err := e.update()

	require.ErrorContains(t, err, "a.service")
	assert.NotContains(t, err.Error(), "rollback")
	assert.Equal(t, "registry.test/b:3", e.image("b"))
	assert.NoFileExists(t, e.holdFile())
}

func TestApplied_AppliedServiceThatKeepsCrashingIsNotRolledBackAgainAndAgain(t *testing.T) {
	e := newRetryEnv(t).settling()
	e.m.Rollback = true
	e.host.units["a.service"] = &services.Service{Name: "a.service", State: services.StateFailed}
	e.host.crashes["registry.test/a:1"] = true
	e.run()
	e.backoffElapsed()

	err := e.update()

	require.ErrorContains(t, err, "a.service")
	assert.NotContains(t, err.Error(), "rollback")
}

func TestApplied_FailedFinalCheckRollsBackEvenIfTheUnitReadsActive(t *testing.T) {
	e := newRetryEnv(t)
	e.m.Rollback = true
	e.host.unsteady["registry.test/a:2"] = true
	e.publish("2", "a", "b")

	e.run()

	assert.Equal(t, "registry.test/a:1", e.image("a"))
	assert.FileExists(t, e.holdFile())
}

func TestApplied_DriftStartThatFailsDoesNotRollBackAnotherComponent(t *testing.T) {
	e := newRetryEnv(t).settling()
	e.m.Rollback = true
	e.host.units["a.service"] = &services.Service{Name: "a.service", State: services.StateFailed}
	e.host.crashes["registry.test/a:1"] = true

	e.publishEach(map[string]string{"a": "1", "b": "2"})
	require.ErrorContains(t, e.update(), "a.service")

	assert.Equal(t, "registry.test/b:2", e.image("b"))
	assert.NoFileExists(t, e.holdFile())
}

// interrupt stops an update while it waits for a.service to settle
func (e *retryEnv) interrupt() {
	e.t.Helper()
	p := e.plan()
	ctx, cancel := context.WithCancel(context.Background())
	e.host.onApply = func(call string) {
		if call == "Restart a.service" {
			cancel()
		}
	}
	_, _, err := RunExecute(ctx, e.m, p)
	require.ErrorIs(e.t, err, context.Canceled)
	e.host.onApply = nil
	// the next run finds the unit looking fine
	e.host.units["a.service"] = &services.Service{Name: "a.service", State: services.StateActive, ActiveSince: time.Now()}
	e.host.calls = nil
}

func TestApplied_CrashMissedByAnInterruptedRunIsStillRolledBack(t *testing.T) {
	e := newRetryEnv(t).settling()
	e.m.Rollback = true
	e.host.crashes["registry.test/a:2"] = true
	e.publish("2", "a", "b")
	e.interrupt()

	e.run()

	assert.Equal(t, "registry.test/a:1", e.image("a"))
	assert.FileExists(t, e.holdFile())
}

func TestApplied_InterruptedRunIsVerifiedWithoutAnotherRestart(t *testing.T) {
	e := newRetryEnv(t).settling()
	e.publish("2", "a", "b")
	e.interrupt()

	require.NoError(t, e.update())

	assert.Contains(t, e.host.calls, "Start a.service")
	assert.NotContains(t, e.host.calls, "Restart a.service")
	assert.NoFileExists(t, e.pendingFile())
}

func TestApplied_ResourceOnlyRunDoesNotApproveWhatIsStillPending(t *testing.T) {
	e := newRetryEnv(t)
	before, err := e.m.LastAppliedRevisions(context.Background())
	require.NoError(t, err)
	e.publish("2", "a", "b")
	e.host.failApply["a.service"] = services.ErrOperationTimedOut
	require.Error(t, e.update())

	e.m.Planner.OnlyResources = true
	require.NoError(t, e.update())

	after, err := e.m.LastAppliedRevisions(context.Background())
	require.NoError(t, err)
	assert.Equal(t, before, after)
}

func TestApplied_NewerRunFileWinsOverStaleRecord(t *testing.T) {
	e := newRetryEnv(t)
	// what an older version leaves behind after a downgrade
	require.NoError(t, os.WriteFile(filepath.Join(e.m.OutputDir, "lastrun.toml"),
		[]byte("timestamp = 2999-01-01T00:00:00Z\nsuccessful = true\n[source_revisions]\nmateria = \"newer\"\n"), 0o644))

	applied, err := e.m.LastAppliedRevisions(context.Background())

	require.NoError(t, err)
	assert.Equal(t, map[string]string{"materia": "newer"}, applied)
}

func TestUpdateRetry_DriftInABackedOffComponentStillRestartsIt(t *testing.T) {
	e := newRetryEnv(t)
	e.publish("2", "a", "b")
	e.host.failApply["a.service"] = services.ErrOperationTimedOut
	require.Error(t, e.update())
	require.Error(t, e.update())
	delete(e.host.failApply, "a.service")
	require.NoError(t, os.WriteFile(filepath.Join(e.host.quadletDir, "a", "a.container"), []byte("[Container]\nImage=registry.test/drifted:1\n"), 0o644))
	e.host.calls = nil

	require.NoError(t, e.update())

	assert.Contains(t, e.host.calls, "Restart a.service")
}

func TestApplied_UnverifiedSurvivesARunThatDiedBeforeActing(t *testing.T) {
	e := newRetryEnv(t).settling()
	e.publish("2", "a", "b")
	e.interrupt()
	// records its actions like a run that is killed right after
	require.NoError(t, e.m.SettlePendingServices(context.Background(), e.plan()))

	require.NoError(t, e.update())

	assert.Contains(t, e.host.calls, "Start a.service")
}

func TestApplied_CrashOnTheRetryWithoutAnAppliedRevisionAttemptsNoRollback(t *testing.T) {
	e := failFirstRestart(t)
	recorded, err := filepath.Glob(filepath.Join(filepath.Dir(e.holdFile()), "last*"))
	require.NoError(t, err)
	require.NotEmpty(t, recorded)
	for _, path := range recorded {
		require.NoError(t, os.Remove(path))
	}
	delete(e.host.failApply, "a.service")
	e.host.crashes["registry.test/a:2"] = true

	err = e.update()

	require.ErrorContains(t, err, "a.service")
	assert.NotContains(t, err.Error(), "rollback")
}
