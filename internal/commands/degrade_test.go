package commands

import (
	"context"
	"errors"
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

type brokenRollback struct{ materia.SourceManager }

func (brokenRollback) Rollback(context.Context, map[string]string) error {
	return errors.New("manifest unknown")
}

func TestHeldRevision_WithAnUnavailableTargetStillManagesTheHost(t *testing.T) {
	e := newRolledBackEnv(t)
	e.m.Source = brokenRollback{e.m.Source}
	delete(e.host.crashes, "registry.test/a:2")

	require.NoError(t, e.update())

	assert.Equal(t, "registry.test/a:2", e.image("a"))
}
