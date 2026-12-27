package commands

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"primamateria.systems/materia/pkg/containers"
	"primamateria.systems/materia/pkg/manifests"
	"primamateria.systems/materia/pkg/materia"
	"primamateria.systems/materia/pkg/plan"
	"primamateria.systems/materia/pkg/repository"
	"primamateria.systems/materia/pkg/services"
)

type unimplementedHost struct{ materia.HostManager }

// fakeHost keeps components on disk for real and fakes systemd and podman
type fakeHost struct {
	unimplementedHost
	*repository.HostComponentRepository

	quadletDir string
	// loaded is the image of every unit as of the last daemon-reload, running the one it was last started with
	loaded, running map[string]string
	failReload      error

	units     map[string]*services.Service
	failApply map[string]error
	failPull  map[string]error
	// crashes holds the images whose service exits right after systemd reports it started
	crashes map[string]bool
	// unsteady holds the images whose service fails the final check although it reads as active
	unsteady map[string]bool
	// onApply runs when a service job is requested
	onApply func(call string)
	calls   []string
}

func (f *fakeHost) ApplyService(_ context.Context, name string, action services.ServiceAction, _ int) error {
	if action == services.ServiceReloadUnits {
		if f.failReload != nil {
			return f.failReload
		}
		return f.reload()
	}
	f.calls = append(f.calls, action.String()+" "+name)
	if f.onApply != nil {
		f.onApply(action.String() + " " + name)
	}
	if err := f.failApply[name]; err != nil {
		// a timed out job is still running and leaves the old process up
		if !errors.Is(err, services.ErrOperationTimedOut) {
			f.units[name] = &services.Service{Name: name, State: services.StateFailed}
		}
		return err
	}
	state := services.StateActive
	if action == services.ServiceStop {
		state = services.StateInactive
	}
	f.units[name] = &services.Service{Name: name, State: state, ActiveSince: time.Now()}
	if state == services.StateActive {
		f.running[name] = f.loaded[name]
		if f.crashes[f.loaded[name]] {
			f.units[name] = &services.Service{Name: name, State: services.StateActivating, NRestarts: 2, Restart: "on-failure"}
		}
	}
	return nil
}

func (f *fakeHost) reload() error {
	return filepath.WalkDir(f.quadletDir, func(path string, d fs.DirEntry, err error) error {
		name, isContainer := strings.CutSuffix(filepath.Base(path), ".container")
		if err != nil || !isContainer {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		_, image, _ := strings.Cut(string(content), "Image=")
		f.loaded[name+".service"], _, _ = strings.Cut(image, "\n")
		return nil
	})
}

func (f *fakeHost) GetService(_ context.Context, name string) (*services.Service, error) {
	if unit, ok := f.units[name]; ok {
		return unit, nil
	}
	return nil, services.ErrServiceNotFound
}

func (f *fakeHost) WaitUntilState(_ context.Context, name string, state services.ServiceState, _ int) error {
	if f.unsteady[f.running[name]] {
		return services.ErrStateChangeFailed
	}
	// a crash looping unit is momentarily active, which satisfies the check
	if unit, ok := f.units[name]; state == services.StateInternalWildcard || ok && (unit.State == state || unit.NRestarts > 0) {
		return nil
	}
	return services.ErrStateChangeFailed
}

func (f *fakeHost) PullImage(_ context.Context, pull containers.ImagePull) error {
	if err := f.failPull[pull.Image]; err != nil {
		return err
	}
	f.calls = append(f.calls, "Pull "+pull.Image)
	return nil
}

func (f *fakeHost) ListInstalledComponents() ([]string, error) { return f.ListComponentNames() }

func (f *fakeHost) ListVolumes(context.Context) ([]*containers.Volume, error)   { return nil, nil }
func (f *fakeHost) ListNetworks(context.Context) ([]*containers.Network, error) { return nil, nil }
func (f *fakeHost) SecretName(name string) string                               { return name }

type retryEnv struct {
	t        *testing.T
	host     *fakeHost
	upstream *gitUpstream
	m        *materia.Materia
}

// newRetryEnv starts with the components a and b installed and running version 1
func newRetryEnv(t *testing.T) *retryEnv {
	t.Helper()
	tmp := t.TempDir()
	repo, err := repository.NewHostComponentRepository(filepath.Join(tmp, "quadlets"), filepath.Join(tmp, "components"))
	require.NoError(t, err)
	host := &fakeHost{
		HostComponentRepository: repo,
		quadletDir:              filepath.Join(tmp, "quadlets"),
		loaded:                  map[string]string{},
		running:                 map[string]string{},
		units:                   map[string]*services.Service{},
		failApply:               map[string]error{},
		failPull:                map[string]error{},
		crashes:                 map[string]bool{},
		unsteady:                map[string]bool{},
	}
	upstream := newGitUpstream(t)
	e := &retryEnv{t: t, host: host, upstream: upstream, m: newGitMateria(t, host, upstream)}
	e.m.Rollback = false
	e.publish("1", "a", "b")
	require.NoError(t, e.update())
	e.host.calls = nil
	return e
}

// settling returns an environment that checks that started services stay up
func (e *retryEnv) settling() *retryEnv {
	cfg := *e.m.Config
	cfg.ServicesConfig.Settle = 1
	m, err := materia.New(context.Background(), &cfg, e.host, e.m.Source)
	require.NoError(e.t, err)
	m.Rollback = e.m.Rollback
	e.m = m
	return e
}

func (e *retryEnv) publish(version string, names ...string) {
	e.t.Helper()
	files := map[string]string{}
	list := ""
	for _, name := range names {
		list += "\"" + name + "\","
		files["components/"+name+"/"+name+".container"] = "[Container]\nImage=registry.test/" + name + ":" + version + "\n"
		files["components/"+name+"/"+manifests.ComponentManifestFile] = "[[Services]]\nService = \"" + name + ".service\"\n"
	}
	files[manifests.MateriaManifestFile] = "[Hosts.testhost]\nComponents = [" + list + "]\n"
	e.upstream.commitFiles(files)
}

func (e *retryEnv) plan() *plan.Plan {
	e.t.Helper()
	ctx := context.Background()
	require.NoError(e.t, RunSync(ctx, e.m, nil))
	p, err := RunPlan(ctx, e.m, nil)
	require.NoError(e.t, err)
	return p
}

func (e *retryEnv) update() error {
	e.t.Helper()
	_, _, err := RunExecute(context.Background(), e.m, e.plan())
	return err
}

// backoffElapsed moves the next attempt of every pending action into the past
func (e *retryEnv) backoffElapsed() {
	e.t.Helper()
	data, err := os.ReadFile(e.pendingFile())
	require.NoError(e.t, err)
	past := regexp.MustCompile(`(?m)^(\s*next_attempt = ).*$`).ReplaceAll(data, []byte("${1}2000-01-01T00:00:00Z"))
	require.NoError(e.t, os.WriteFile(e.pendingFile(), past, 0o644))
}

func (e *retryEnv) pendingFile() string {
	return filepath.Join(e.m.OutputDir, "pending-services.toml")
}

func TestUpdateRetry_FailedRestartRunsAgainAndDoesNotStopTheOthers(t *testing.T) {
	e := newRetryEnv(t)
	e.publish("2", "a", "b")
	e.host.failApply["a.service"] = services.ErrOperationTimedOut

	err := e.update()
	require.ErrorIs(t, err, services.ErrOperationTimedOut)
	require.ErrorContains(t, err, "restart of a.service failed")
	assert.Equal(t, []string{"Pull registry.test/a:2", "Pull registry.test/b:2", "Restart a.service", "Restart b.service"}, e.host.calls)

	delete(e.host.failApply, "a.service")
	e.host.calls = nil
	assert.Contains(t, e.plan().Pretty(), "Restart")
	require.NoError(t, e.update())
	assert.Equal(t, []string{"Pull registry.test/a:2", "Restart a.service"}, e.host.calls)

	assert.True(t, e.plan().Empty())
	assert.NoFileExists(t, e.pendingFile())
}

func TestUpdateRetry_FailedPullLeavesTheServiceRunning(t *testing.T) {
	e := newRetryEnv(t)
	e.publish("2", "a", "b")
	gatewayTimeout := errors.New("504 gateway timeout")
	e.host.failPull["registry.test/a:2"] = gatewayTimeout

	require.ErrorIs(t, e.update(), gatewayTimeout)
	assert.Equal(t, []string{"Pull registry.test/b:2", "Restart b.service"}, e.host.calls)
	assert.Equal(t, services.StateActive, e.host.units["a.service"].State)

	delete(e.host.failPull, "registry.test/a:2")
	e.host.calls = nil
	require.NoError(t, e.update())
	assert.Equal(t, []string{"Pull registry.test/a:2", "Restart a.service"}, e.host.calls)
}

func TestUpdateRetry_FailedPullNeverRollsBack(t *testing.T) {
	e := newRetryEnv(t)
	e.m.Rollback = true
	e.publish("2", "a", "b")
	gatewayTimeout := errors.New("504 gateway timeout")
	e.host.failPull["registry.test/a:2"] = gatewayTimeout

	// the second run retries without a new commit
	for range 2 {
		p := e.plan()
		finalPlan, _, err := RunExecute(context.Background(), e.m, p)
		require.ErrorIs(t, err, gatewayTimeout)
		require.Same(t, p, finalPlan)
		assert.Equal(t, "registry.test/a:1", e.host.running["a.service"])
		assert.Equal(t, "registry.test/b:2", e.host.running["b.service"])
		assert.FileExists(t, e.pendingFile())
	}
	assert.Equal(t, 1, strings.Count(strings.Join(e.host.calls, "\n"), "Restart b.service"))

	delete(e.host.failPull, "registry.test/a:2")
	e.backoffElapsed()
	require.NoError(t, e.update())
	assert.Equal(t, "registry.test/a:2", e.host.running["a.service"])
}

func TestUpdateRetry_ReloadsUnitsThatWereWrittenButNeverLoaded(t *testing.T) {
	e := newRetryEnv(t)
	e.publish("2", "a", "b")
	e.host.failReload = errors.New("reload failed")
	require.ErrorIs(t, e.update(), e.host.failReload)

	e.host.failReload = nil
	require.NoError(t, e.update())
	assert.Equal(t, "registry.test/a:2", e.host.running["a.service"])
	assert.Equal(t, "registry.test/b:2", e.host.running["b.service"])
}

// publishJob makes "job" a lazy oneshot that runs again whenever its container changes
func (e *retryEnv) publishJob(version string) {
	e.t.Helper()
	e.upstream.commitFiles(map[string]string{
		"components/job/job.container": "[Container]\nImage=registry.test/job:" + version + "\n",
		"components/job/" + manifests.ComponentManifestFile: "[[Services]]\nService = \"job.service\"\n" +
			"Oneshot = true\nState = \"lazy\"\nRestartedBy = [\"job.container\"]\n",
		manifests.MateriaManifestFile: "[Hosts.testhost]\nComponents = [\"job\"]\n",
	})
}

func TestUpdateRetry_Oneshot(t *testing.T) {
	tests := []struct {
		name    string
		failure error
		// state the unit is in when the next update looks at it
		later     services.ServiceState
		wantRerun bool
		wantKept  bool
	}{
		{name: "still running is left alone", failure: services.ErrOperationTimedOut, later: services.StateActivating, wantKept: true},
		{name: "finished after the timeout is not run again", failure: services.ErrOperationTimedOut, later: services.StateInactive},
		{name: "failed after the timeout runs again", failure: services.ErrOperationTimedOut, later: services.StateFailed, wantRerun: true},
		{name: "never run because of a dependency runs again", failure: errors.New("finished with status: dependency"), later: services.StateInactive, wantRerun: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newRetryEnv(t)
			e.publishJob("1")
			require.NoError(t, e.update())
			// triggers only fire for units systemd knows
			e.host.units["job.service"] = &services.Service{Name: "job.service", State: services.StateInactive}
			e.publishJob("2")
			e.host.failApply["job.service"] = tt.failure
			require.Error(t, e.update())

			delete(e.host.failApply, "job.service")
			e.host.units["job.service"] = &services.Service{Name: "job.service", State: tt.later}
			e.host.calls = nil
			require.NoError(t, e.update())
			assert.Equal(t, tt.wantRerun, slices.Contains(e.host.calls, "Restart job.service"), e.host.calls)
			if tt.wantKept {
				assert.FileExists(t, e.pendingFile())
			} else {
				assert.NoFileExists(t, e.pendingFile())
			}
		})
	}
}

func TestUpdateRetry_RestartThatFinishedOnItsOwnIsNotRepeated(t *testing.T) {
	e := newRetryEnv(t)
	e.publish("2", "a", "b")
	e.host.failApply["a.service"] = services.ErrOperationTimedOut
	require.Error(t, e.update())

	e.host.units["a.service"] = &services.Service{Name: "a.service", State: services.StateActive, ActiveSince: time.Now()}

	assert.True(t, e.plan().Empty())
	require.NoError(t, e.update())
	assert.NoFileExists(t, e.pendingFile())
}

func TestUpdateRetry_RemovedComponentIsForgotten(t *testing.T) {
	e := newRetryEnv(t)
	e.publish("2", "a", "b")
	e.host.failApply["a.service"] = services.ErrOperationTimedOut
	require.Error(t, e.update())

	delete(e.host.failApply, "a.service")
	e.publish("2", "b")
	e.host.calls = nil
	require.NoError(t, e.update())
	assert.NotContains(t, e.host.calls, "Restart a.service")
	assert.True(t, e.plan().Empty())
	assert.NoFileExists(t, e.pendingFile())
}

func TestUpdateRetry_CorruptStateDoesNotBlockUpdates(t *testing.T) {
	e := newRetryEnv(t)
	require.NoError(t, os.WriteFile(e.pendingFile(), []byte("not [ toml"), 0o644))
	e.publish("2", "a", "b")

	require.NoError(t, e.update())
	assert.Contains(t, e.host.calls, "Restart a.service")
	assert.NoFileExists(t, e.pendingFile())
}

func TestUpdateRetry_InvalidEntryDoesNotBlockUpdates(t *testing.T) {
	e := newRetryEnv(t)
	require.NoError(t, os.WriteFile(e.pendingFile(), []byte("[[services]]\nservice = \"a.service\"\naction = \"Stop\"\ncomponent = \"gone\"\n"), 0o644))
	e.publish("2", "a", "b")

	require.NoError(t, e.update())
	assert.NoFileExists(t, e.pendingFile())
}

func TestUpdateRetry_ResourceOnlyModeLeavesServicesAlone(t *testing.T) {
	e := newRetryEnv(t)
	e.publish("2", "a", "b")
	e.host.failApply["a.service"] = services.ErrOperationTimedOut
	require.Error(t, e.update())

	e.m.Planner.OnlyResources = true
	e.host.calls = nil
	require.NoError(t, e.update())
	assert.Empty(t, e.host.calls)

	e.m.Planner.OnlyResources = false
	delete(e.host.failApply, "a.service")
	require.NoError(t, e.update())
	assert.Contains(t, e.host.calls, "Restart a.service")
}

func TestUpdateRetry_CrashAfterStartFailsTheUpdate(t *testing.T) {
	e := newRetryEnv(t).settling()
	e.publish("2", "a", "b")
	e.host.crashes["registry.test/a:2"] = true

	require.ErrorContains(t, e.update(), "restart of a.service failed")
	assert.Equal(t, "registry.test/b:2", e.host.running["b.service"])
	assert.FileExists(t, e.pendingFile())

	// the loop happens to look active when the next run looks at it
	e.host.units["a.service"] = &services.Service{Name: "a.service", State: services.StateActive, NRestarts: 5, ActiveSince: time.Now()}
	e.host.calls = nil
	require.Error(t, e.update())
	assert.Contains(t, e.host.calls, "Restart a.service")

	delete(e.host.crashes, "registry.test/a:2")
	e.backoffElapsed()
	require.NoError(t, e.update())
	assert.NoFileExists(t, e.pendingFile())
}

func TestUpdateRetry_CrashAfterStartRollsBack(t *testing.T) {
	e := newRetryEnv(t).settling()
	e.m.Rollback = true
	e.publish("2", "a", "b")
	e.host.crashes["registry.test/a:2"] = true

	_, _, err := RunExecute(context.Background(), e.m, e.plan())

	require.NoError(t, err)
	assert.Equal(t, "registry.test/a:1", e.host.running["a.service"])
	assert.Equal(t, "registry.test/b:1", e.host.running["b.service"])
}

// publishPair gives the component "a" two containers, and "b" one
func (e *retryEnv) publishPair(version string) {
	e.t.Helper()
	container := func(name string) string {
		return "[Container]\nImage=registry.test/" + name + ":" + version + "\n"
	}
	e.upstream.commitFiles(map[string]string{
		"components/a/a.container":                        container("a"),
		"components/a/side.container":                     container("side"),
		"components/a/" + manifests.ComponentManifestFile: "[[Services]]\nService = \"a.service\"\n[[Services]]\nService = \"side.service\"\n",
		"components/b/b.container":                        container("b"),
		manifests.MateriaManifestFile:                     "[Hosts.testhost]\nComponents = [\"a\",\"b\"]\n",
	})
}

func TestUpdateRetry_FailedPullHoldsBackTheWholeComponent(t *testing.T) {
	e := newRetryEnv(t)
	e.publishPair("1")
	require.NoError(t, e.update())
	e.publishPair("2")
	gatewayTimeout := errors.New("504 gateway timeout")
	e.host.failPull["registry.test/a:2"] = gatewayTimeout
	e.host.calls = nil

	require.ErrorIs(t, e.update(), gatewayTimeout)

	// a reboot would start exactly what ran before
	require.NoError(t, e.host.reload())
	assert.Equal(t, "registry.test/a:1", e.host.loaded["a.service"])
	assert.Equal(t, "registry.test/side:1", e.host.loaded["side.service"])
	assert.Equal(t, "registry.test/b:2", e.host.running["b.service"])
	assert.NotContains(t, e.host.calls, "Restart side.service")

	delete(e.host.failPull, "registry.test/a:2")
	require.NoError(t, e.update())
	assert.Equal(t, "registry.test/a:2", e.host.running["a.service"])
	assert.Equal(t, "registry.test/side:2", e.host.running["side.service"])
	assert.NoFileExists(t, e.pendingFile())
}

func TestUpdateRetry_HeldBackChangeThatIsRevertedRestartsNothing(t *testing.T) {
	e := newRetryEnv(t)
	e.publishPair("1")
	require.NoError(t, e.update())
	e.publishPair("2")
	e.host.failPull["registry.test/a:2"] = errors.New("504 gateway timeout")
	require.Error(t, e.update())

	e.publishPair("1")
	e.host.calls = nil
	require.NoError(t, e.update())

	assert.NotContains(t, e.host.calls, "Restart a.service")
	assert.NotContains(t, e.host.calls, "Restart side.service")
	assert.NoFileExists(t, e.pendingFile())
}

func TestUpdateRetry_BacksOffUntilTheComponentChanges(t *testing.T) {
	e := newRetryEnv(t)
	e.publish("2", "a", "b")
	e.host.failApply["a.service"] = services.ErrOperationTimedOut
	require.Error(t, e.update())
	// the first retry happens on the next run
	require.Error(t, e.update())
	data, err := os.ReadFile(e.pendingFile())
	require.NoError(t, err)
	assert.Contains(t, string(data), "attempts = 2")
	assert.Contains(t, string(data), "first_failure = ")

	e.host.calls = nil
	require.NoError(t, e.update())
	assert.Empty(t, e.host.calls)

	e.backoffElapsed()
	require.Error(t, e.update())
	assert.Contains(t, e.host.calls, "Restart a.service")

	delete(e.host.failApply, "a.service")
	e.publish("3", "a", "b")
	e.host.calls = nil
	require.NoError(t, e.update())
	assert.Contains(t, e.host.calls, "Restart a.service")
	assert.NoFileExists(t, e.pendingFile())
}

func TestUpdateRetry_HeldBackComponentStaysUntouchedWhileWaiting(t *testing.T) {
	e := newRetryEnv(t)
	e.publishPair("1")
	require.NoError(t, e.update())
	e.publishPair("2")
	e.host.failPull["registry.test/a:2"] = errors.New("504 gateway timeout")
	require.Error(t, e.update())
	require.Error(t, e.update())
	delete(e.host.failPull, "registry.test/a:2")
	applied, err := e.m.LastAppliedRevisions(context.Background())
	require.NoError(t, err)

	// more runs than there are run files kept
	e.host.calls = nil
	for range 6 {
		require.NoError(t, e.update())
	}
	require.NoError(t, e.host.reload())
	assert.Empty(t, e.host.calls)
	assert.Equal(t, "registry.test/a:1", e.host.loaded["a.service"])
	stillApplied, err := e.m.LastAppliedRevisions(context.Background())
	require.NoError(t, err)
	assert.Equal(t, applied, stillApplied)

	e.backoffElapsed()
	require.NoError(t, e.update())
	assert.Equal(t, "registry.test/a:2", e.host.running["a.service"])
	assert.Equal(t, "registry.test/side:2", e.host.running["side.service"])
}

func TestUpdateRetry_HeldBackChangeRevertedWhileWaitingIsForgottenAtOnce(t *testing.T) {
	e := newRetryEnv(t)
	e.publishPair("1")
	require.NoError(t, e.update())
	e.publishPair("2")
	e.host.failPull["registry.test/a:2"] = errors.New("504 gateway timeout")
	require.Error(t, e.update())
	require.Error(t, e.update())

	e.publishPair("1")
	require.NoError(t, e.update())

	assert.NoFileExists(t, e.pendingFile())
}
