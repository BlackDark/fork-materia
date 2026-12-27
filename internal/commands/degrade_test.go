package commands

import (
	"context"
	"errors"
	"os"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"primamateria.systems/materia/pkg/manifests"
	"primamateria.systems/materia/pkg/materia"
)

func (e *retryEnv) image(name string) string {
	return e.host.running[name+".service"]
}

// publishRemote has "a" from the main repository and, unless remote is nil, "r" from another one
func (e *retryEnv) publishRemote(version string, remote *gitUpstream) {
	e.t.Helper()
	manifest := "[Hosts.testhost]\nComponents = [\"a\"]\n"
	if remote != nil {
		manifest = "[Hosts.testhost]\nComponents = [\"a\",\"r\"]\n[Remotes.r.git]\nURL = \"" + remote.path + "\"\n"
	}
	e.upstream.commitFiles(map[string]string{
		"components/a/a.container":                        "[Container]\nImage=registry.test/a:" + version + "\n",
		"components/a/" + manifests.ComponentManifestFile: "[[Services]]\nService = \"a.service\"\n",
		manifests.MateriaManifestFile:                     manifest,
	})
}

func TestHeldRevision_ThatDroppedARemoteStaysHeld(t *testing.T) {
	e := newRetryEnv(t).settling()
	e.m.Rollback = true
	remote := newGitUpstream(t)
	remote.commitFiles(map[string]string{
		"r.container":                   "[Container]\nImage=registry.test/r:1\n",
		manifests.ComponentManifestFile: "[[Services]]\nService = \"r.service\"\n",
	})
	e.publishRemote("1", remote)
	require.NoError(t, e.update())
	e.host.crashes["registry.test/a:2"] = true
	e.publishRemote("2", nil)
	require.NoError(t, e.update())
	require.FileExists(t, e.holdFile())

	require.NoError(t, e.update())

	assert.Equal(t, "registry.test/a:1", e.image("a"))
	assert.Equal(t, "registry.test/r:1", e.image("r"))
}

// brokenRollback fails to roll back as often as failures says
type brokenRollback struct {
	materia.SourceManager
	failures *int
}

func (b brokenRollback) Rollback(ctx context.Context, applied map[string]string) error {
	if *b.failures > 0 {
		*b.failures--
		return errors.New("manifest unknown")
	}
	return b.SourceManager.Rollback(ctx, applied)
}

func (e *retryEnv) breakRollback(times int) {
	e.m.Source = brokenRollback{e.m.Source, &times}
}

func (e *retryEnv) sync() error {
	return RunSync(context.Background(), e.m, nil)
}

// failingSinceLongAgo ages the recorded failures to stay on the applied revision
func (e *retryEnv) failingSinceLongAgo() {
	e.t.Helper()
	data, err := os.ReadFile(e.holdFile())
	require.NoError(e.t, err)
	past := regexp.MustCompile(`(?m)^(failing_since = ).*$`).ReplaceAll(data, []byte("${1}2000-01-01T00:00:00Z"))
	require.NoError(e.t, os.WriteFile(e.holdFile(), past, 0o644))
}

func TestHeldRevision_SurvivesAPassingErrorWhileStaying(t *testing.T) {
	e := newRolledBackEnv(t)
	e.breakRollback(4)

	// many syncs in a short time, as a server does them, are not enough to give up
	for range 4 {
		require.Error(t, e.sync())
	}
	require.NoError(t, e.update())

	assert.Equal(t, "registry.test/a:1", e.image("a"))
	assert.Empty(t, e.host.calls)
}

func TestHeldRevision_WithAnUnavailableTargetStillManagesTheHost(t *testing.T) {
	e := newRolledBackEnv(t)
	e.breakRollback(100)
	delete(e.host.crashes, "registry.test/a:2")

	require.Error(t, e.sync())
	require.Error(t, e.sync())
	e.failingSinceLongAgo()
	require.NoError(t, e.update())

	assert.Equal(t, "registry.test/a:2", e.image("a"))
}
