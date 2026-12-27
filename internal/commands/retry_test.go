package commands

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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

	units     map[string]*services.Service
	failApply map[string]error
	failPull  map[string]error
	calls     []string
}

func (f *fakeHost) ApplyService(_ context.Context, name string, action services.ServiceAction, _ int) error {
	if action == services.ServiceReloadUnits {
		return nil
	}
	f.calls = append(f.calls, action.String()+" "+name)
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
	return nil
}

func (f *fakeHost) GetService(_ context.Context, name string) (*services.Service, error) {
	if unit, ok := f.units[name]; ok {
		return unit, nil
	}
	return nil, services.ErrServiceNotFound
}

func (f *fakeHost) WaitUntilState(_ context.Context, name string, state services.ServiceState, _ int) error {
	if unit, ok := f.units[name]; ok && unit.State == state {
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
		units:                   map[string]*services.Service{},
		failApply:               map[string]error{},
		failPull:                map[string]error{},
	}
	upstream := newGitUpstream(t)
	e := &retryEnv{t: t, host: host, upstream: upstream, m: newGitMateria(t, host, upstream)}
	e.m.Rollback = false
	e.publish("1", "a", "b")
	require.NoError(t, e.update())
	e.host.calls = nil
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

func TestUpdateRetry_FailedPullRollsBackAndTheNextUpdateTriesAgain(t *testing.T) {
	e := newRetryEnv(t)
	e.m.Rollback = true
	e.publish("2", "a", "b")
	e.host.failPull["registry.test/a:2"] = errors.New("manifest unknown")

	p := e.plan()
	finalPlan, _, err := RunExecute(context.Background(), e.m, p)
	require.NoError(t, err)
	require.NotSame(t, p, finalPlan)

	delete(e.host.failPull, "registry.test/a:2")
	e.host.calls = nil
	require.NoError(t, e.update())
	assert.Contains(t, e.host.calls, "Pull registry.test/a:2")
	assert.Contains(t, e.host.calls, "Restart a.service")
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
