package executor

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"primamateria.systems/materia/pkg/actions"
	"primamateria.systems/materia/pkg/components"
	"primamateria.systems/materia/pkg/containers"
	"primamateria.systems/materia/pkg/mocks"
	"primamateria.systems/materia/pkg/plan"
	"primamateria.systems/materia/pkg/services"
)

func TestExecute_FailedStopKeepsTheFilesInPlace(t *testing.T) {
	unit := func(name string) components.Resource {
		return components.Resource{Path: name, HostObject: name, Parent: "hello", Kind: components.ResourceTypeUnit}
	}
	p := plan.NewPlan()
	require.NoError(t, p.Add(actions.Action{Todo: actions.ActionStop, Parent: "hello", Target: unit("a.service")}))
	require.NoError(t, p.Add(actions.Action{Todo: actions.ActionStop, Parent: "hello", Target: unit("b.service")}))
	require.NoError(t, p.Add(actions.Action{
		Todo:        actions.ActionRemove,
		Parent:      "hello",
		Target:      components.Resource{Path: "a.env", Parent: "hello", Kind: components.ResourceTypeFile},
		DiffContent: getDiffs("A=B", ""),
	}))

	// no RemoveResource is expected, so the mock fails the test if the file is touched
	hm := mocks.NewMockHostManager(t)
	hm.EXPECT().ApplyService(mock.Anything, "a.service", services.ServiceStop, 0).Return(services.ErrOperationTimedOut)
	hm.EXPECT().ApplyService(mock.Anything, "b.service", services.ServiceStop, 0).Return(nil)
	hm.EXPECT().GetService(mock.Anything, "b.service").Return(&services.Service{Name: "b.service"}, nil)
	hm.EXPECT().WaitUntilState(mock.Anything, "b.service", services.StateInactive, 0).Return(nil)

	_, err := (&Executor{host: hm}).Execute(context.Background(), p)
	require.ErrorIs(t, err, services.ErrOperationTimedOut)
}

func TestExecute_DoesNotStopAServiceWhoseImageCantBePulled(t *testing.T) {
	unit := components.Resource{Path: "a.service", HostObject: "a.service", Parent: "hello", Kind: components.ResourceTypeUnit}
	p := plan.NewPlan()
	require.NoError(t, p.Add(actions.Action{Todo: actions.ActionStop, Parent: "hello", Target: unit, Priority: 1}))
	require.NoError(t, p.Add(actions.Action{Todo: actions.ActionStart, Parent: "hello", Target: unit, Priority: 5}))
	image := containers.ImagePull{Image: "registry.test/a:2", Policy: "missing"}
	p.AddImagePull("a.service", image)

	// no ApplyService is expected, so the mock fails the test if the service is touched
	hm := mocks.NewMockHostManager(t)
	gatewayTimeout := errors.New("504 gateway timeout")
	hm.EXPECT().PullImage(mock.Anything, image).Return(gatewayTimeout)

	_, err := (&Executor{host: hm}).Execute(context.Background(), p)
	require.ErrorIs(t, err, gatewayTimeout)
}
