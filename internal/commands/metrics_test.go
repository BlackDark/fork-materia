package commands

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"primamateria.systems/materia/pkg/actions"
	"primamateria.systems/materia/pkg/components"
	"primamateria.systems/materia/pkg/mocks"
	"primamateria.systems/materia/pkg/plan"
	"primamateria.systems/materia/pkg/services"
	"primamateria.systems/materia/pkg/source"
)

func TestRunExecute_MetricsReportFailure(t *testing.T) {
	tests := []struct {
		name        string
		applyErr    error
		rollbackErr error
		rolledBack  string
	}{
		{
			name:       "execution fails without a rollback",
			applyErr:   errors.New("dbus went away"),
			rolledBack: "materia_last_run_rollback 0",
		},
		{
			name:        "rollback fails",
			applyErr:    services.ErrStateChangeFailed,
			rollbackErr: errors.New("nothing to roll back to"),
			rolledBack:  "materia_last_run_rollback 1",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			hm := mocks.NewMockHostManager(t)
			sm := mocks.NewMockSourceManager(t)
			m := newTestMateria(t, hm, sm)

			aplan := plan.NewPlan()
			require.NoError(t, aplan.Add(actions.Action{
				Todo:   actions.ActionRestart,
				Parent: "broken",
				Target: components.Resource{
					Path:       "broken.service",
					HostObject: "broken.service",
					Parent:     "broken",
					Kind:       components.ResourceTypeUnit,
				},
			}))
			hm.EXPECT().ApplyService(ctx, "broken.service", services.ServiceRestart, 10).Return(tt.applyErr)
			sm.EXPECT().Report(ctx).Return(map[string]source.SyncReport{"materia": {}})
			if tt.rollbackErr != nil {
				sm.EXPECT().Rollback(ctx, map[string]string(nil)).Return(tt.rollbackErr)
			}

			_, _, err := RunExecute(ctx, m, aplan)
			require.Error(t, err)

			metrics, err := m.Output.Get(ctx, "metrics.prom")
			require.NoError(t, err)
			require.Contains(t, string(metrics), "materia_last_run_success 0")
			require.Contains(t, string(metrics), tt.rolledBack)
		})
	}
}
