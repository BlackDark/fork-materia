package commands

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"primamateria.systems/materia/pkg/actions"
	"primamateria.systems/materia/pkg/components"
	"primamateria.systems/materia/pkg/manifests"
	"primamateria.systems/materia/pkg/materia"
	"primamateria.systems/materia/pkg/mocks"
	"primamateria.systems/materia/pkg/plan"
	"primamateria.systems/materia/pkg/services"
	"primamateria.systems/materia/pkg/source"
)

func newTestMateria(t *testing.T, hm *mocks.MockHostManager, sm *mocks.MockSourceManager) *materia.Materia {
	t.Helper()
	tmp := t.TempDir()
	cfg, err := materia.DefaultConfig()
	require.NoError(t, err)
	cfg.Hostname = "testhost"
	cfg.MateriaDir = filepath.Join(tmp, "data")
	cfg.QuadletDir = filepath.Join(tmp, "quadlets")
	cfg.ServiceDir = filepath.Join(tmp, "services")
	cfg.ScriptsDir = filepath.Join(tmp, "scripts")
	cfg.SourceDir = filepath.Join(tmp, "source")
	cfg.OutputDir = filepath.Join(tmp, "output")
	cfg.RemoteDir = filepath.Join(tmp, "remote")
	cfg.RunDir = filepath.Join(tmp, "run")
	cfg.LockConfig.LockDir = tmp
	cfg.RollbackConfig.Kind = "service"
	cfg.ServicesConfig.Timeout = 10
	cfg.ServicesConfig.Settle = 0

	sm.EXPECT().LoadManifest(manifests.MateriaManifestFile).Return(&manifests.MateriaManifest{
		Hosts: map[string]manifests.Host{
			"testhost": {},
		},
	}, nil)

	m, err := materia.New(context.Background(), cfg, hm, sm)
	require.NoError(t, err)
	require.NoError(t, m.Sync(context.Background(), nil, true))
	return m
}

func TestExecuteUpdate_RollbackReturnsError(t *testing.T) {
	ctx := context.Background()
	hm := mocks.NewMockHostManager(t)
	sm := mocks.NewMockSourceManager(t)
	m := newTestMateria(t, hm, sm)

	svcRes := components.Resource{
		Path:       "broken.service",
		HostObject: "broken.service",
		Parent:     "broken",
		Kind:       components.ResourceTypeUnit,
	}
	aplan := plan.NewPlan()
	require.NoError(t, aplan.Add(actions.Action{
		Todo:   actions.ActionRestart,
		Parent: "broken",
		Target: svcRes,
	}))

	hm.EXPECT().ApplyService(ctx, "broken.service", services.ServiceRestart, 10).Return(services.ErrStateChangeFailed)
	sm.EXPECT().Report(ctx).Return(map[string]source.SyncReport{"materia": {}})
	sm.EXPECT().Rollback(ctx, map[string]string(nil)).Return(nil)
	hm.EXPECT().ListInstalledComponents().Return([]string{}, nil)

	err := executeUpdate(ctx, m, aplan, true)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrRolledBack)
}

func TestExecuteUpdate_SuccessReturnsNil(t *testing.T) {
	ctx := context.Background()
	hm := mocks.NewMockHostManager(t)
	sm := mocks.NewMockSourceManager(t)
	m := newTestMateria(t, hm, sm)

	svcRes := components.Resource{
		Path:       "ok.service",
		HostObject: "ok.service",
		Parent:     "ok",
		Kind:       components.ResourceTypeUnit,
	}
	aplan := plan.NewPlan()
	require.NoError(t, aplan.Add(actions.Action{
		Todo:   actions.ActionRestart,
		Parent: "ok",
		Target: svcRes,
	}))

	hm.EXPECT().ApplyService(ctx, "ok.service", services.ServiceRestart, 10).Return(nil)
	hm.EXPECT().GetService(ctx, "ok.service").Return(&services.Service{
		Name:  "ok.service",
		State: services.StateActive,
	}, nil)
	hm.EXPECT().WaitUntilState(ctx, "ok.service", services.StateActive, 10).Return(nil)
	sm.EXPECT().Report(ctx).Return(map[string]source.SyncReport{"materia": {}})

	err := executeUpdate(ctx, m, aplan, true)
	assert.NoError(t, err)
}
