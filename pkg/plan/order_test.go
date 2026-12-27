package plan

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"primamateria.systems/materia/pkg/actions"
	"primamateria.systems/materia/pkg/components"
)

func TestSteps_CleanupDoesNotPutRestartsEarly(t *testing.T) {
	network := components.Resource{Path: "a.network", HostObject: "systemd-a", Parent: "a", Kind: components.ResourceTypeNetwork}
	file := components.Resource{Path: "b.env", Parent: "b", Kind: components.ResourceTypeFile}
	unit := components.Resource{Path: "b.service", Parent: "b", Kind: components.ResourceTypeUnit}
	reload := actions.Action{Todo: actions.ActionReload, Parent: components.RootComponent, Target: components.Resource{Kind: components.ResourceTypeHost}}
	for name, tc := range map[string]struct {
		reload bool
		want   []actions.ActionType
	}{
		"with daemon reload":    {true, []actions.ActionType{actions.ActionInstall, actions.ActionReload, actions.ActionRestart, actions.ActionCleanup}},
		"without daemon reload": {false, []actions.ActionType{actions.ActionInstall, actions.ActionRestart, actions.ActionCleanup}},
	} {
		t.Run(name, func(t *testing.T) {
			p := NewPlan()
			require.NoError(t, p.Add(actions.Action{Todo: actions.ActionCleanup, Parent: "a", Target: network}))
			require.NoError(t, p.Add(actions.Action{Todo: actions.ActionInstall, Parent: "b", Target: file}))
			require.NoError(t, p.Add(actions.Action{Todo: actions.ActionRestart, Parent: "b", Target: unit}))
			if tc.reload {
				require.NoError(t, p.Add(reload))
			}

			var order []actions.ActionType
			for _, step := range p.Steps() {
				order = append(order, step.Todo)
			}
			assert.Equal(t, tc.want, order)
		})
	}
}
