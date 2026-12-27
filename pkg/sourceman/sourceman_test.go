package sourceman

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/BurntSushi/toml"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"primamateria.systems/materia/pkg/lock"
	"primamateria.systems/materia/pkg/manifests"
	"primamateria.systems/materia/pkg/mocks"
	"primamateria.systems/materia/pkg/repository"
	"primamateria.systems/materia/pkg/source"
	"primamateria.systems/materia/pkg/source/local"
	"primamateria.systems/materia/pkg/source/oci"
)

func mockMaker(t *testing.T, ms source.Source) func(_ manifests.RemoteComponentConfig, _ string) (source.Source, error) {
	t.Helper()
	return func(_ manifests.RemoteComponentConfig, _ string) (source.Source, error) {
		return ms, nil
	}
}

// func mustLock(t *testing.T, dir string) *lock.FileLock {
// 	t.Helper()
// 	l, err := lock.NewFileLock(dir, 90)
// 	require.Nil(t, err)
// 	return l
// }

func Test_Sourceman_NewSource(t *testing.T) {
	base := t.TempDir()
	dir, remote, lock := filepath.Join(base, "source"), filepath.Join(base, "remote"), filepath.Join(base, "locks")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	srcman, err := NewSourceManager(&SourceManConfig{dir, "", lock, remote})
	require.NoError(t, err)
	require.NoError(t, srcman.Validate())
}

func Test_Sourceman_SubpathCreation(t *testing.T) {
	base := t.TempDir()
	dir, remote, lock := filepath.Join(base, "source"), filepath.Join(base, "remote"), filepath.Join(base, "locks")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	srcman, err := NewSourceManager(&SourceManConfig{dir, "sub", lock, remote})
	require.NoError(t, err)
	require.Error(t, srcman.Validate())
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "sub"), 0o755))
	require.NoError(t, srcman.Validate())
}

func Test_Sourceman_LoadRemotes_NoRemotes(t *testing.T) {
	base := t.TempDir()
	dir, remote, lock := filepath.Join(base, "source"), filepath.Join(base, "remote"), filepath.Join(base, "locks")
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "components"), 0o755))
	require.NoError(t, os.MkdirAll(lock, 0o755))
	srcman, err := NewSourceManager(&SourceManConfig{dir, "", lock, remote})
	require.NoError(t, err)
	ms := mocks.NewMockSource(t)
	srcman.maker = mockMaker(t, ms)
	man := manifests.MateriaManifest{}
	var buf bytes.Buffer

	require.NoError(t, toml.NewEncoder(&buf).Encode(man))

	require.NoError(t, os.WriteFile(filepath.Join(dir, manifests.MateriaManifestFile), buf.Bytes(), 0o644))
	require.NoError(t, srcman.LoadRemotes(t.Context(), manifests.MateriaManifestFile))
	require.Equal(t, 0, len(srcman.sources))
}

func Test_Sourceman_LoadRemotes_EmptyRemoteDir(t *testing.T) {
	base := t.TempDir()
	dir, locks := filepath.Join(base, "source"), filepath.Join(base, "locks")
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "components"), 0o755))
	require.NoError(t, os.MkdirAll(locks, 0o755))
	srcman, err := NewSourceManager(&SourceManConfig{dir, "", locks, ""})
	require.NoError(t, err)
	ms := mocks.NewMockSource(t)
	srcman.maker = mockMaker(t, ms)
	man := manifests.MateriaManifest{
		Remotes: map[string]manifests.RemoteComponentConfig{
			"test": {},
		},
	}
	var buf bytes.Buffer

	require.NoError(t, toml.NewEncoder(&buf).Encode(man))

	require.NoError(t, os.WriteFile(filepath.Join(dir, manifests.MateriaManifestFile), buf.Bytes(), 0o644))
	require.ErrorIs(t, srcman.LoadRemotes(t.Context(), manifests.MateriaManifestFile), repository.ErrNoRemoteDir)
}

func Test_Sourceman_LoadRemotes_OneEach(t *testing.T) {
	base := t.TempDir()
	dir, remote, lock := filepath.Join(base, "source"), filepath.Join(base, "remote"), filepath.Join(base, "locks")
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "components"), 0o755))
	require.NoError(t, os.MkdirAll(lock, 0o755))
	srcman, err := NewSourceManager(&SourceManConfig{dir, "", lock, remote})
	require.NoError(t, err)
	psource := mocks.NewMockSource(t)
	require.NoError(t, srcman.AddSource(psource, &source.SyncOpts{}, &source.SyncReport{}, true))
	ms := mocks.NewMockSource(t)

	require.NoError(t, os.MkdirAll(filepath.Join(remote, "components", "test"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(remote, "components", "test", manifests.MateriaManifestFile), []byte(""), 0o644))
	ms.EXPECT().Sync(mock.Anything, source.SyncOpts{}).Twice().Return(&source.SyncReport{}, nil)

	srcman.maker = mockMaker(t, ms)
	man := manifests.MateriaManifest{
		Remotes: map[string]manifests.RemoteComponentConfig{
			"test": {
				LocalSource: &local.Config{},
				Subpath:     "",
				Revision:    "",
			},
		},
	}
	var buf bytes.Buffer

	require.NoError(t, toml.NewEncoder(&buf).Encode(man))
	require.NoError(t, os.WriteFile(filepath.Join(dir, manifests.MateriaManifestFile), buf.Bytes(), 0o644))

	require.NoError(t, srcman.LoadRemotes(t.Context(), manifests.MateriaManifestFile))
	require.Equal(t, 2, len(srcman.sources))
	require.NoError(t, srcman.LoadRemotes(t.Context(), manifests.MateriaManifestFile))
	require.Equal(t, 2, len(srcman.sources))

	buf.Reset()
	man = manifests.MateriaManifest{
		Remotes: map[string]manifests.RemoteComponentConfig{},
	}

	require.NoError(t, toml.NewEncoder(&buf).Encode(man))

	require.NoError(t, os.WriteFile(filepath.Join(dir, manifests.MateriaManifestFile), buf.Bytes(), 0o644))

	require.NoError(t, srcman.LoadRemotes(t.Context(), manifests.MateriaManifestFile))
	require.Equal(t, 1, len(srcman.sources))
}

// TestSyncRemotesOCIConstruction verifies the TOML → koanf → NewOCISource
// chain that SyncRemotes uses. LoadMateriaManifest must deserialize [Remotes]
// into non-nil source configs (koanf struct tags), and NewOCISource must
// parse the URL into Registry/Repository (ParseURL fix).
func TestSyncRemotesOCIConstruction(t *testing.T) {
	sourceDir := t.TempDir()
	require.NoError(t, os.WriteFile(
		filepath.Join(sourceDir, manifests.MateriaManifestFile),
		[]byte(`
[Remotes.caddy.oci]
url = "oci://git.example.com/user/materia-caddy"
tag = "2026-03-06"
username = "user"
password = "token"
`), 0o644,
	))

	// Step 1: same as SyncRemotes line 70
	man, err := manifests.LoadMateriaManifest(
		filepath.Join(sourceDir, manifests.MateriaManifestFile),
	)
	require.NoError(t, err)

	remote, ok := man.Remotes["caddy"]
	require.True(t, ok, "remote 'caddy' not in manifest")
	require.NotNil(t, remote.OciSource,
		"OciSource nil after unmarshal — koanf struct tags missing on RemoteComponentConfig")

	// Step 2: same as SyncRemotes line 89
	src, err := oci.NewOCISource(remote.OciSource)
	require.NoError(t, err)
	require.NotNil(t, src)

	// NewOCISource calls ParseURL which populates Config's exported fields
	assert.Equal(t, "git.example.com", remote.OciSource.Registry)
	assert.Equal(t, "user/materia-caddy", remote.OciSource.Repository)
	assert.Equal(t, "2026-03-06", remote.OciSource.Tag)
}

func Test_Sourceman_Rollback(t *testing.T) {
	const gone = "gone"
	tests := []struct {
		name     string
		primary  source.SyncReport
		remote   source.SyncReport
		applied  map[string]string
		want     []string // revisions synced, primary first
		cleaned  bool
		wantErr  bool
		syncFail string
	}{
		{
			name:    "uses the revisions from before the sync without a known run",
			primary: source.SyncReport{OldRevision: "a", NewRevision: "b"},
			remote:  source.SyncReport{OldRevision: "1", NewRevision: "2"},
			want:    []string{"a", "1"},
		},
		{
			name:    "prefers the applied revisions",
			primary: source.SyncReport{OldRevision: "c", NewRevision: "c"},
			remote:  source.SyncReport{OldRevision: "3", NewRevision: "3"},
			applied: map[string]string{"materia": "a", "remote/test": "1"},
			want:    []string{"a", "1"},
		},
		{
			name:    "leaves unchanged remotes alone",
			primary: source.SyncReport{OldRevision: "a", NewRevision: "b"},
			remote:  source.SyncReport{OldRevision: "", NewRevision: "1"},
			applied: map[string]string{"materia": "a", "remote/test": "1"},
			want:    []string{"a"},
		},
		{
			name:    "cleans new remotes",
			primary: source.SyncReport{OldRevision: "a", NewRevision: "b"},
			remote:  source.SyncReport{NewRevision: "1"},
			want:    []string{"a"},
			cleaned: true,
		},
		{
			name:     "falls back when the applied revision no longer exists",
			primary:  source.SyncReport{OldRevision: "b", NewRevision: "c"},
			remote:   source.SyncReport{OldRevision: "1", NewRevision: "1"},
			applied:  map[string]string{"materia": gone},
			want:     []string{gone, "b"},
			syncFail: gone,
		},
		{
			name:    "current revision was already applied",
			primary: source.SyncReport{OldRevision: "a", NewRevision: "b"},
			applied: map[string]string{"materia": "b"},
			wantErr: true,
		},
		{
			name:    "nothing to go back to",
			primary: source.SyncReport{NewRevision: "b"},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var synced []string
			newSource := func() *mocks.MockSource {
				ms := mocks.NewMockSource(t)
				ms.EXPECT().Inspect().Return(source.SyncInspectReport{SupportsRollback: true})
				ms.EXPECT().Sync(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, o source.SyncOpts) (*source.SyncReport, error) {
					synced = append(synced, o.Revision)
					if o.Revision == tt.syncFail {
						return nil, errors.New("revision not found")
					}
					return &source.SyncReport{NewRevision: o.Revision}, nil
				}).Maybe()
				ms.EXPECT().String().Return("mock").Maybe()
				return ms
			}
			remote := newSource()
			if tt.cleaned {
				remote.EXPECT().Clean().Return(nil)
			}
			srclock, err := lock.NewFileLock(filepath.Join(t.TempDir(), "source.lock"), 90)
			require.NoError(t, err)
			s := &SourceManager{lock: srclock, sources: []sourcePlan{
				{Source: newSource(), Primary: true, Report: &tt.primary},
				{Source: remote, Name: "test", Report: &tt.remote},
			}}
			err = s.Rollback(t.Context(), tt.applied)
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tt.want, synced)
		})
	}
}
