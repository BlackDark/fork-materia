package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"primamateria.systems/materia/pkg/manifests"
	"primamateria.systems/materia/pkg/materia"
	"primamateria.systems/materia/pkg/mocks"
	"primamateria.systems/materia/pkg/notify"
	"primamateria.systems/materia/pkg/source"
)

func newTestServer(t *testing.T, hm *mocks.MockHostManager, sm *mocks.MockSourceManager) *Server {
	t.Helper()
	notifier, err := notify.NewNotifier(notify.NotifyConfig{}, "testhost")
	require.NoError(t, err)
	hm.EXPECT().Close().Return(nil).Maybe()
	return &Server{
		notifier: notifier,
		cancel:   func(error) {},
		materiaBuilder: func() (*materia.Materia, error) {
			tmp := t.TempDir()
			c, err := materia.DefaultConfig()
			if err != nil {
				return nil, err
			}
			c.Hostname = "testhost"
			c.MateriaDir = filepath.Join(tmp, "data")
			c.SourceDir = filepath.Join(tmp, "source")
			c.OutputDir = filepath.Join(tmp, "output")
			c.RemoteDir = filepath.Join(tmp, "remote")
			c.RunDir = tmp
			c.ServicesConfig.Settle = 0
			c.LockConfig.LockDir = tmp
			return materia.New(context.Background(), c, hm, sm)
		},
	}
}

func TestUpdateHook_SyncsRequestedRevision(t *testing.T) {
	sm := mocks.NewMockSourceManager(t)
	s := newTestServer(t, mocks.NewMockHostManager(t), sm)

	synced := make(chan *source.SyncOpts, 1)
	sm.EXPECT().Sync(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, opts *source.SyncOpts) error {
		synced <- opts
		return errors.New("stop here")
	})

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/webhook", strings.NewReader(`{"Revision": "abc123"}`))
	s.updateHookHandler(t.Context())(w, r)
	require.Equal(t, http.StatusAccepted, w.Code)

	select {
	case opts := <-synced:
		require.Equal(t, &source.SyncOpts{Revision: "abc123"}, opts)
	case <-time.After(5 * time.Second):
		t.Fatal("update never synced")
	}
	// the update runs in the background, wait for it to let go of the instance
	s.mu.Lock()
	defer s.mu.Unlock()
}

func TestFactsHook_LoadsManifest(t *testing.T) {
	hm := mocks.NewMockHostManager(t)
	sm := mocks.NewMockSourceManager(t)
	s := newTestServer(t, hm, sm)

	sm.EXPECT().Sync(mock.Anything, mock.Anything).Return(nil)
	sm.EXPECT().LoadRemotes(mock.Anything, manifests.MateriaManifestFile).Return(nil)
	sm.EXPECT().LoadManifest(manifests.MateriaManifestFile).Return(&manifests.MateriaManifest{
		Hosts: map[string]manifests.Host{"testhost": {Components: []string{"hello"}}},
	}, nil)
	hm.EXPECT().ListInstalledComponents().Return([]string{}, nil)

	w := httptest.NewRecorder()
	s.factsHookHandler(t.Context())(w, httptest.NewRequest(http.MethodGet, "/facts", nil))
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), `"assigned_components":["hello"]`)
}

func TestUpdate_EmptyPlanDropsObsoletePendingActions(t *testing.T) {
	hm := mocks.NewMockHostManager(t)
	sm := mocks.NewMockSourceManager(t)
	s := newTestServer(t, hm, sm)
	sm.EXPECT().Sync(mock.Anything, mock.Anything).Return(nil)
	sm.EXPECT().LoadRemotes(mock.Anything, manifests.MateriaManifestFile).Return(nil)
	sm.EXPECT().LoadManifest(manifests.MateriaManifestFile).Return(&manifests.MateriaManifest{
		Hosts: map[string]manifests.Host{"testhost": {}},
	}, nil)
	hm.EXPECT().ListInstalledComponents().Return([]string{}, nil)

	var pending string
	build := s.materiaBuilder
	s.materiaBuilder = func() (*materia.Materia, error) {
		m, err := build()
		if err != nil {
			return nil, err
		}
		pending = filepath.Join(m.OutputDir, "pending-services.toml")
		entry := "[[services]]\nservice = \"a.service\"\naction = \"Restart\"\ncomponent = \"gone\"\n"
		return m, os.WriteFile(pending, []byte(entry), 0o644)
	}

	_, _, err := s.update(t.Context(), nil, nil)
	require.NoError(t, err)
	require.NoFileExists(t, pending)
}
