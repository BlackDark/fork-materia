package executor

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/sergi/go-diff/diffmatchpatch"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"primamateria.systems/materia/pkg/actions"
	"primamateria.systems/materia/pkg/components"
	"primamateria.systems/materia/pkg/manifests"
	"primamateria.systems/materia/pkg/mocks"
	"primamateria.systems/materia/pkg/plan"
	"primamateria.systems/materia/pkg/services"
)

//	func newResSet(resources ...components.Resource) *components.ResourceSet {
//		rs := components.NewResourceSet()
//		for _, v := range resources {
//			_ = rs.Add(v)
//		}
//		return rs
//	}
//
//	func newServManSet(services ...manifests.ServiceManifest) *components.ServiceManifestSet {
//		ss := components.NewServiceManifestSet()
//		for _, v := range services {
//			ss.Add(v)
//		}
//		return ss
//	}
func TestExecute(t *testing.T) {
	ctx := context.Background()
	hm := mocks.NewMockHostManager(t)

	containerResource := components.Resource{
		Path:   "hello.container",
		Parent: "hello",
		Kind:   components.ResourceTypeContainer,
	}
	dataResource := components.Resource{
		Path:   "hello.env",
		Parent: "hello",
		Kind:   components.ResourceTypeFile,
	}
	manifestResource := components.Resource{
		Path:   manifests.MateriaManifestFile,
		Parent: "hello",
		Kind:   components.ResourceTypeManifest,
	}
	planSteps := []actions.Action{
		{
			Todo:        actions.ActionInstall,
			Parent:      "hello",
			Target:      components.Resource{Parent: "hello", Kind: components.ResourceTypeComponent, Path: "hello"},
			DiffContent: getDiffs("", ""),
		},
		{
			Todo:        actions.ActionInstall,
			Parent:      "hello",
			Target:      containerResource,
			DiffContent: getDiffs("", "[Container]"),
		},
		{
			Todo:        actions.ActionInstall,
			Parent:      "hello",
			Target:      dataResource,
			DiffContent: getDiffs("", "FOO=BAR"),
		},
		{
			Todo:        actions.ActionInstall,
			Parent:      "hello",
			Target:      manifestResource,
			DiffContent: getDiffs("", ""),
		},
		{
			Todo:   actions.ActionReload,
			Parent: "root",
			Target: components.Resource{Kind: components.ResourceTypeHost},
		},
	}
	plan := plan.NewPlan()
	for _, p := range planSteps {
		assert.NoError(t, plan.Add(p), "can't add action to plan")
	}
	hm.EXPECT().InstallComponent("hello").Return(nil)
	hm.EXPECT().InstallResource(containerResource, []byte("[Container]")).Return(nil)
	hm.EXPECT().InstallResource(dataResource, []byte("FOO=BAR")).Return(nil)
	hm.EXPECT().InstallResource(manifestResource, []byte("")).Return(nil)
	hm.EXPECT().ApplyService(ctx, "", services.ServiceReloadUnits, 0).Return(nil)
	e := &Executor{host: hm}

	steps, err := e.Execute(ctx, plan)
	assert.NoError(t, err)
	assert.Equal(t, plan.Size(), steps, "Missed steps: %v != %v", steps, plan.Size())
}

func TestExecute_Services(t *testing.T) {
	tests := []struct {
		name     string
		input    actions.Action
		expected func(t *testing.T, hm *mocks.MockHostManager)
	}{
		{
			name: "start - service",
			input: actions.Action{
				Todo:   actions.ActionStart,
				Parent: "test",
				Target: components.Resource{
					Path:       "hello.service",
					HostObject: "hello.service",
					Parent:     "hello",
					Kind:       components.ResourceTypeUnit,
				},
			},
			expected: func(t *testing.T, hm *mocks.MockHostManager) {
				hm.EXPECT().ApplyService(mock.Anything, "hello.service", services.ServiceStart, 0).Return(nil)
			},
		},
		{
			name: "stop - service",
			input: actions.Action{
				Todo:   actions.ActionStop,
				Parent: "test",
				Target: components.Resource{
					Path:       "hello.service",
					HostObject: "hello.service",
					Parent:     "hello",
					Kind:       components.ResourceTypeUnit,
				},
			},
			expected: func(t *testing.T, hm *mocks.MockHostManager) {
				hm.EXPECT().ApplyService(mock.Anything, "hello.service", services.ServiceStop, 0).Return(nil)
			},
		},
		{
			name: "restart - service",
			input: actions.Action{
				Todo:   actions.ActionRestart,
				Parent: "test",
				Target: components.Resource{
					Path:       "hello.service",
					HostObject: "hello.service",
					Parent:     "hello",
					Kind:       components.ResourceTypeUnit,
				},
			},
			expected: func(t *testing.T, hm *mocks.MockHostManager) {
				hm.EXPECT().ApplyService(mock.Anything, "hello.service", services.ServiceRestart, 0).Return(nil)
			},
		},
		{
			name: "reload - service",
			input: actions.Action{
				Todo:   actions.ActionReload,
				Parent: "test",
				Target: components.Resource{
					Path:       "hello.service",
					HostObject: "hello.service",
					Parent:     "hello",
					Kind:       components.ResourceTypeUnit,
				},
			},
			expected: func(t *testing.T, hm *mocks.MockHostManager) {
				hm.EXPECT().ApplyService(mock.Anything, "hello.service", services.ServiceReloadService, 0).Return(nil)
			},
		},
		{
			name: "start - container",
			input: actions.Action{
				Todo:   actions.ActionStart,
				Parent: "test",
				Target: components.Resource{
					Path:       "hello.container",
					HostObject: "systemd-hello",
					Parent:     "hello",
					Kind:       components.ResourceTypeContainer,
				},
			},
			expected: func(t *testing.T, hm *mocks.MockHostManager) {
				hm.EXPECT().ApplyService(mock.Anything, "hello.service", services.ServiceStart, 0).Return(nil)
			},
		},
		{
			name: "stop - container",
			input: actions.Action{
				Todo:   actions.ActionStop,
				Parent: "test",
				Target: components.Resource{
					Path:       "hello.container",
					HostObject: "systemd-hello",
					Parent:     "hello",
					Kind:       components.ResourceTypeContainer,
				},
			},
			expected: func(t *testing.T, hm *mocks.MockHostManager) {
				hm.EXPECT().ApplyService(mock.Anything, "hello.service", services.ServiceStop, 0).Return(nil)
			},
		},
		{
			name: "restart - container",
			input: actions.Action{
				Todo:   actions.ActionRestart,
				Parent: "test",
				Target: components.Resource{
					Path:       "hello.container",
					HostObject: "systemd-hello",
					Parent:     "hello",
					Kind:       components.ResourceTypeContainer,
				},
			},
			expected: func(t *testing.T, hm *mocks.MockHostManager) {
				hm.EXPECT().ApplyService(mock.Anything, "hello.service", services.ServiceRestart, 0).Return(nil)
			},
		},
		{
			name: "reload - container",
			input: actions.Action{
				Todo:   actions.ActionReload,
				Parent: "test",
				Target: components.Resource{
					Path:       "hello.container",
					HostObject: "systemd-hello",
					Parent:     "hello",
					Kind:       components.ResourceTypeContainer,
				},
			},
			expected: func(t *testing.T, hm *mocks.MockHostManager) {
				hm.EXPECT().ApplyService(mock.Anything, "hello.service", services.ServiceReloadService, 0).Return(nil)
			},
		},
		{
			name: "start - pod",
			input: actions.Action{
				Todo:   actions.ActionStart,
				Parent: "test",
				Target: components.Resource{
					Path:       "hello.pod",
					HostObject: "systemd-hello",
					Parent:     "hello",
					Kind:       components.ResourceTypePod,
				},
			},
			expected: func(t *testing.T, hm *mocks.MockHostManager) {
				hm.EXPECT().ApplyService(mock.Anything, "hello-pod.service", services.ServiceStart, 0).Return(nil)
			},
		},
		{
			name: "stop - pod",
			input: actions.Action{
				Todo:   actions.ActionStop,
				Parent: "test",
				Target: components.Resource{
					Path:       "hello.pod",
					HostObject: "systemd-hello",
					Parent:     "hello",
					Kind:       components.ResourceTypePod,
				},
			},
			expected: func(t *testing.T, hm *mocks.MockHostManager) {
				hm.EXPECT().ApplyService(mock.Anything, "hello-pod.service", services.ServiceStop, 0).Return(nil)
			},
		},
		{
			name: "restart - pod",
			input: actions.Action{
				Todo:   actions.ActionRestart,
				Parent: "test",
				Target: components.Resource{
					Path:       "hello.pod",
					HostObject: "systemd-hello",
					Parent:     "hello",
					Kind:       components.ResourceTypePod,
				},
			},
			expected: func(t *testing.T, hm *mocks.MockHostManager) {
				hm.EXPECT().ApplyService(mock.Anything, "hello-pod.service", services.ServiceRestart, 0).Return(nil)
			},
		},
		{
			name: "reload - pod",
			input: actions.Action{
				Todo:   actions.ActionReload,
				Parent: "test",
				Target: components.Resource{
					Path:       "hello.pod",
					HostObject: "systemd-hello",
					Parent:     "hello",
					Kind:       components.ResourceTypePod,
				},
			},
			expected: func(t *testing.T, hm *mocks.MockHostManager) {
				hm.EXPECT().ApplyService(mock.Anything, "hello-pod.service", services.ServiceReloadService, 0).Return(nil)
			},
		},
	}
	for _, tt := range tests {
		mhm := mocks.NewMockHostManager(t)
		tt.expected(t, mhm)
		e := Executor{host: mhm}
		assert.Nil(t, e.executeAction(context.Background(), tt.input))
	}
}

func getDiffs(res1, res2 string) []diffmatchpatch.Diff {
	dmp := diffmatchpatch.New()
	return dmp.DiffMain(res1, res2, false)
}

func TestExecute_RemovedServiceWithDisable(t *testing.T) {
	ctx := context.Background()
	hm := mocks.NewMockHostManager(t)

	timerRes := components.Resource{
		Path:       "demo-job.timer",
		HostObject: "demo-job.timer",
		Parent:     "demo-job",
		Kind:       components.ResourceTypeUnit,
	}

	p := plan.NewPlan()
	for _, a := range []actions.Action{
		{Todo: actions.ActionStop, Parent: "demo-job", Target: timerRes},
		{Todo: actions.ActionRemove, Parent: "demo-job", Target: timerRes},
		{Todo: actions.ActionReload, Parent: "root", Target: components.Resource{Kind: components.ResourceTypeHost}},
		{Todo: actions.ActionDisable, Parent: "demo-job", Target: timerRes},
	} {
		require.NoError(t, p.Add(a))
	}

	hm.EXPECT().ApplyService(ctx, "demo-job.timer", services.ServiceStop, 0).Return(nil)
	hm.EXPECT().RemoveResource(timerRes).Return(nil)
	hm.EXPECT().RemoveCombinedUnit(ctx, timerRes).Return(nil)
	hm.EXPECT().ApplyService(ctx, "", services.ServiceReloadUnits, 0).Return(nil)
	hm.EXPECT().ApplyService(ctx, "demo-job.timer", services.ServiceDisable, 0).Return(nil)
	hm.EXPECT().GetService(ctx, "demo-job.timer").Return(nil, services.ErrServiceNotFound)

	e := &Executor{host: hm}
	steps, err := e.Execute(ctx, p)
	require.NoError(t, err)
	assert.Equal(t, p.Size(), steps)
}

func TestExecute_StartAndEnableStillChecksActive(t *testing.T) {
	ctx := context.Background()
	hm := mocks.NewMockHostManager(t)

	timerRes := components.Resource{
		Path:       "demo-job.timer",
		HostObject: "demo-job.timer",
		Parent:     "demo-job",
		Kind:       components.ResourceTypeUnit,
	}

	p := plan.NewPlan()
	for _, a := range []actions.Action{
		{Todo: actions.ActionStart, Parent: "demo-job", Target: timerRes},
		{Todo: actions.ActionEnable, Parent: "demo-job", Target: timerRes},
	} {
		require.NoError(t, p.Add(a))
	}

	hm.EXPECT().ApplyService(ctx, "demo-job.timer", services.ServiceStart, 0).Return(nil)
	hm.EXPECT().ApplyService(ctx, "demo-job.timer", services.ServiceEnable, 0).Return(nil)
	hm.EXPECT().GetService(ctx, "demo-job.timer").Return(&services.Service{
		Name:  "demo-job.timer",
		State: services.StateActive,
	}, nil)
	hm.EXPECT().WaitUntilState(ctx, "demo-job.timer", services.StateActive, 0).Return(nil)

	e := &Executor{host: hm}
	steps, err := e.Execute(ctx, p)
	require.NoError(t, err)
	assert.Equal(t, p.Size(), steps)
}

func TestExecute_TransientRestartGracePeriod(t *testing.T) {
	serviceRes := components.Resource{
		Path:       "lanatt.service",
		HostObject: "lanatt.service",
		Parent:     "lanatt",
		Kind:       components.ResourceTypeUnit,
	}

	t.Run("recovers after ApplyService failure when Restart!=no", func(t *testing.T) {
		ctx := context.Background()
		hm := mocks.NewMockHostManager(t)

		p := plan.NewPlan()
		require.NoError(t, p.Add(actions.Action{Todo: actions.ActionRestart, Parent: "lanatt", Target: serviceRes}))

		hm.EXPECT().ApplyService(ctx, "lanatt.service", services.ServiceRestart, 0).Return(services.ErrStateChangeFailed)
		hm.EXPECT().GetService(ctx, "lanatt.service").Return(&services.Service{
			Name:    "lanatt.service",
			State:   services.StateActivating,
			Restart: "on-failure",
		}, nil).Once()
		hm.EXPECT().GetService(ctx, "lanatt.service").Return(&services.Service{
			Name:    "lanatt.service",
			State:   services.StateActive,
			Restart: "on-failure",
		}, nil).Twice()
		hm.EXPECT().WaitUntilState(ctx, "lanatt.service", services.StateActive, 0).Return(nil)

		e := &Executor{
			host:                 hm,
			gracePeriod:          200 * time.Millisecond,
			recoveryPollInterval: 5 * time.Millisecond,
		}
		steps, err := e.Execute(ctx, p)
		require.NoError(t, err)
		assert.Equal(t, 1, steps)
	})

	t.Run("recovers after final check failure when Restart!=no", func(t *testing.T) {
		ctx := context.Background()
		hm := mocks.NewMockHostManager(t)

		p := plan.NewPlan()
		require.NoError(t, p.Add(actions.Action{Todo: actions.ActionRestart, Parent: "lanatt", Target: serviceRes}))

		hm.EXPECT().ApplyService(ctx, "lanatt.service", services.ServiceRestart, 0).Return(nil)
		hm.EXPECT().GetService(ctx, "lanatt.service").Return(&services.Service{
			Name:    "lanatt.service",
			State:   services.StateActivating,
			Restart: "on-failure",
		}, nil).Twice()
		hm.EXPECT().WaitUntilState(ctx, "lanatt.service", services.StateActive, 0).Return(services.ErrStateChangeFailed)
		hm.EXPECT().GetService(ctx, "lanatt.service").Return(&services.Service{
			Name:    "lanatt.service",
			State:   services.StateActive,
			Restart: "on-failure",
		}, nil).Once()

		e := &Executor{
			host:                 hm,
			gracePeriod:          200 * time.Millisecond,
			recoveryPollInterval: 5 * time.Millisecond,
		}
		steps, err := e.Execute(ctx, p)
		require.NoError(t, err)
		assert.Equal(t, 1, steps)
	})

	t.Run("does not wait when Restart=no", func(t *testing.T) {
		ctx := context.Background()
		hm := mocks.NewMockHostManager(t)

		p := plan.NewPlan()
		require.NoError(t, p.Add(actions.Action{Todo: actions.ActionRestart, Parent: "lanatt", Target: serviceRes}))

		hm.EXPECT().ApplyService(ctx, "lanatt.service", services.ServiceRestart, 0).Return(services.ErrStateChangeFailed)
		hm.EXPECT().GetService(ctx, "lanatt.service").Return(&services.Service{
			Name:    "lanatt.service",
			State:   services.StateFailed,
			Restart: "no",
		}, nil).Once()

		e := &Executor{
			host:                 hm,
			gracePeriod:          5 * time.Second,
			recoveryPollInterval: 5 * time.Millisecond,
		}
		_, err := e.Execute(ctx, p)
		var unhealthy *ServiceUnhealthyError
		assert.ErrorAs(t, err, &unhealthy)
	})

	t.Run("fails when grace period expires without recovery", func(t *testing.T) {
		ctx := context.Background()
		hm := mocks.NewMockHostManager(t)

		p := plan.NewPlan()
		require.NoError(t, p.Add(actions.Action{Todo: actions.ActionRestart, Parent: "lanatt", Target: serviceRes}))

		hm.EXPECT().ApplyService(ctx, "lanatt.service", services.ServiceRestart, 0).Return(services.ErrStateChangeFailed)
		hm.EXPECT().GetService(ctx, "lanatt.service").Return(&services.Service{
			Name:    "lanatt.service",
			State:   services.StateActivating,
			Restart: "on-failure",
		}, nil)

		e := &Executor{
			host:                 hm,
			gracePeriod:          25 * time.Millisecond,
			recoveryPollInterval: 5 * time.Millisecond,
		}
		_, err := e.Execute(ctx, p)
		var unhealthy *ServiceUnhealthyError
		assert.ErrorAs(t, err, &unhealthy)
	})

	t.Run("fails immediately when grace period is 0", func(t *testing.T) {
		ctx := context.Background()
		hm := mocks.NewMockHostManager(t)

		p := plan.NewPlan()
		require.NoError(t, p.Add(actions.Action{Todo: actions.ActionRestart, Parent: "lanatt", Target: serviceRes}))

		hm.EXPECT().ApplyService(ctx, "lanatt.service", services.ServiceRestart, 0).Return(services.ErrStateChangeFailed)

		e := &Executor{host: hm, gracePeriod: 0}
		_, err := e.Execute(ctx, p)
		var unhealthy *ServiceUnhealthyError
		assert.ErrorAs(t, err, &unhealthy)
	})
}

func TestExecute_OnStep(t *testing.T) {
	ctx := context.Background()
	hm := mocks.NewMockHostManager(t)
	p := plan.NewPlan()
	for _, name := range []string{"one.service", "two.service"} {
		require.NoError(t, p.Add(actions.Action{
			Todo:   actions.ActionStop,
			Parent: "hello",
			Target: components.Resource{Path: name, HostObject: name, Parent: "hello", Kind: components.ResourceTypeUnit},
		}))
		hm.EXPECT().GetService(ctx, name).Return(nil, services.ErrServiceNotFound).Maybe()
	}
	var order []string
	hm.EXPECT().ApplyService(ctx, mock.Anything, services.ServiceStop, 0).RunAndReturn(func(_ context.Context, name string, _ services.ServiceAction, _ int) error {
		order = append(order, "run "+name)
		return nil
	})
	e := &Executor{host: hm, OnStep: func(done, total int, next actions.Action) {
		order = append(order, fmt.Sprintf("%v/%v %v", done, total, next.Target.Path))
	}}
	_, err := e.Execute(ctx, p)
	require.NoError(t, err)
	require.Equal(t, []string{"0/2 one.service", "run one.service", "1/2 two.service", "run two.service"}, order)
}
