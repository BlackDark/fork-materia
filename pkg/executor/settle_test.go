package executor

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"primamateria.systems/materia/pkg/actions"
	"primamateria.systems/materia/pkg/components"
	"primamateria.systems/materia/pkg/containers"
	"primamateria.systems/materia/pkg/mocks"
	"primamateria.systems/materia/pkg/plan"
	"primamateria.systems/materia/pkg/services"
)

const testSettle = 300 * time.Millisecond

func servicePlan(t *testing.T, todo actions.ActionType, md []actions.MetadataOption, names ...string) *plan.Plan {
	t.Helper()
	p := plan.NewPlan()
	for _, name := range names {
		a := actions.Action{
			Todo:   todo,
			Parent: "hello",
			Target: components.Resource{Path: name, HostObject: name, Parent: "hello", Kind: components.ResourceTypeUnit},
		}
		require.NoError(t, p.Add(a.With(md...)))
	}
	return p
}

// unitHost accepts every job. GetService returns the readings in order and then repeats the last one.
func unitHost(t *testing.T, readings ...services.Service) *mocks.MockHostManager {
	t.Helper()
	hm := mocks.NewMockHostManager(t)
	hm.EXPECT().ApplyService(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil)
	hm.EXPECT().GetService(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, name string) (*services.Service, error) {
		result := readings[0]
		if len(readings) > 1 {
			readings = readings[1:]
		}
		result.Name = name
		return &result, nil
	}).Maybe()
	hm.EXPECT().WaitUntilState(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
	return hm
}

func TestExecute_ServiceThatDoesNotStayUpFails(t *testing.T) {
	untilActive := []actions.MetadataOption{actions.WithServiceUntilState(string(services.StateActive))}
	oneshot := []actions.MetadataOption{actions.WithServiceUntilState(string(services.StateInternalWildcard))}
	up := func(restarts int) services.Service {
		return services.Service{State: services.StateActive, NRestarts: restarts}
	}
	waiting := func(restarts int) services.Service {
		return services.Service{State: services.StateActivating, NRestarts: restarts}
	}
	down := services.Service{State: services.StateInactive}
	tests := []struct {
		name     string
		todo     actions.ActionType
		metadata []actions.MetadataOption
		// readings before the job, after it if the unit had restarted before, and once settled
		readings []services.Service
		wantFail bool
	}{
		{name: "restarted by systemd after a start", todo: actions.ActionStart, readings: []services.Service{down, up(1)}, wantFail: true},
		{name: "restarted by systemd after a restart", todo: actions.ActionRestart, readings: []services.Service{up(0), up(2)}, wantFail: true},
		{name: "left active", todo: actions.ActionRestart, readings: []services.Service{up(0), down}, wantFail: true},
		{name: "waited on until active", todo: actions.ActionStart, metadata: untilActive, readings: []services.Service{down, down}, wantFail: true},
		{name: "stays up", todo: actions.ActionRestart, readings: []services.Service{up(0)}},
		{name: "started while already up", todo: actions.ActionStart, readings: []services.Service{up(2)}},
		{name: "start of a unit waiting for its restart", todo: actions.ActionStart, readings: []services.Service{waiting(2), up(3)}},
		{name: "start of a unit that keeps crashing", todo: actions.ActionStart, readings: []services.Service{waiting(2), up(3), waiting(5)}, wantFail: true},
		{name: "restart of a crash looping unit that recovers", todo: actions.ActionRestart, readings: []services.Service{waiting(2), up(0)}},
		{name: "restart of a crash looping unit that crashes again", todo: actions.ActionRestart, readings: []services.Service{waiting(2), up(0), up(1)}, wantFail: true},
		{name: "oneshot by manifest", todo: actions.ActionStart, metadata: oneshot, readings: []services.Service{down}},
		{name: "oneshot by unit type", todo: actions.ActionStart, readings: []services.Service{{State: services.StateInactive, Type: "oneshot"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := &Executor{host: unitHost(t, tt.readings...), settle: testSettle}

			_, err := e.Execute(context.Background(), servicePlan(t, tt.todo, tt.metadata, "a.service"))

			if !tt.wantFail {
				require.NoError(t, err)
				return
			}
			var unhealthy *ServiceUnhealthyError
			require.ErrorAs(t, err, &unhealthy)
			require.ErrorContains(t, err, "a.service")
		})
	}
}

func TestExecute_ServicesShareOneSettleWindow(t *testing.T) {
	e := &Executor{host: unitHost(t, services.Service{State: services.StateActive}), settle: testSettle}

	started := time.Now()
	_, err := e.Execute(context.Background(), servicePlan(t, actions.ActionRestart, nil, "a.service", "b.service", "c.service"))

	require.NoError(t, err)
	assert.GreaterOrEqual(t, time.Since(started), testSettle)
	assert.Less(t, time.Since(started), 2*testSettle)
}

func TestExecute_RecoveryWithinTheGracePeriodIsNotCountedAgain(t *testing.T) {
	hm := mocks.NewMockHostManager(t)
	hm.EXPECT().ApplyService(mock.Anything, "a.service", services.ServiceRestart, 0).Return(services.ErrStateChangeFailed)
	hm.EXPECT().GetService(mock.Anything, "a.service").Return(&services.Service{Name: "a.service", State: services.StateActive, Restart: "on-failure", NRestarts: 3}, nil)
	hm.EXPECT().WaitUntilState(mock.Anything, "a.service", services.StateActive, 0).Return(nil)

	e := &Executor{host: hm, settle: testSettle, gracePeriod: time.Second}
	_, err := e.Execute(context.Background(), servicePlan(t, actions.ActionRestart, nil, "a.service"))

	require.NoError(t, err)
}

func TestExecute_InterruptedWhileSettling(t *testing.T) {
	hm := mocks.NewMockHostManager(t)
	ctx, cancel := context.WithCancel(context.Background())
	hm.EXPECT().GetService(mock.Anything, "a.service").Return(&services.Service{Name: "a.service"}, nil)
	hm.EXPECT().ApplyService(mock.Anything, "a.service", services.ServiceRestart, 0).RunAndReturn(
		func(context.Context, string, services.ServiceAction, int) error {
			cancel()
			return nil
		})

	e := &Executor{host: hm, settle: time.Hour}
	_, err := e.Execute(ctx, servicePlan(t, actions.ActionRestart, nil, "a.service"))

	require.ErrorIs(t, err, context.Canceled)
}

func TestExecute_FailingCleanupDoesNotSkipTheSettleCheck(t *testing.T) {
	p := servicePlan(t, actions.ActionRestart, nil, "a.service")
	require.NoError(t, p.Add(actions.Action{
		Todo:   actions.ActionCleanup,
		Parent: "hello",
		Target: components.Resource{Path: "a.network", HostObject: "systemd-a", Parent: "hello", Kind: components.ResourceTypeNetwork},
	}))
	hm := unitHost(t, services.Service{State: services.StateActive}, services.Service{State: services.StateInactive})
	inUse := errors.New("network is in use")
	hm.EXPECT().GetNetwork(mock.Anything, "systemd-a").Return(&containers.Network{Name: "systemd-a"}, nil)
	hm.EXPECT().RemoveNetwork(mock.Anything, mock.Anything).Return(inUse)

	_, err := (&Executor{host: hm, settle: testSettle}).Execute(context.Background(), p)

	require.ErrorIs(t, err, inUse)
	var unhealthy *ServiceUnhealthyError
	require.ErrorAs(t, err, &unhealthy)
}
