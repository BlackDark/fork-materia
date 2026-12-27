package planner

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"primamateria.systems/materia/pkg/actions"
	"primamateria.systems/materia/pkg/components"
	"primamateria.systems/materia/pkg/manifests"
)

func TestResourceActionTimeouts(t *testing.T) {
	pod := components.Resource{Path: "web.pod", Parent: "web", Kind: components.ResourceTypePod, Content: "[Pod]\n"}
	built := components.Resource{Path: "app.container", Parent: "web", Kind: components.ResourceTypeContainer, Content: "[Container]\nImage=app.build\n"}
	for name, tc := range map[string]struct {
		res               components.Resource
		manifests         []manifests.ServiceManifest
		configured, waits int
	}{
		"pod waits ten minutes":               {pod, nil, 90, 600},
		"pod keeps a longer configured value": {pod, nil, 900, 900},
		"pod manifest replaces the default":   {pod, []manifests.ServiceManifest{{Service: "web-pod.service", Timeout: 45}}, 90, 45},
		"build waits as configured":           {built, nil, 90, 90},
		"build manifest raises the timeout":   {built, []manifests.ServiceManifest{{Service: "app.build", Timeout: 1200}}, 90, 1200},
		"build manifest does not lower it":    {built, []manifests.ServiceManifest{{Service: "app.build", Timeout: 10}}, 90, 90},
	} {
		t.Run(name, func(t *testing.T) {
			comp := &components.Component{
				Name:             "web",
				Resources:        newResSet(tc.res),
				ServiceManifests: newServManSet(tc.manifests...),
			}

			action, err := resourceActionWithMetadata(tc.res, comp, actions.ActionStart)
			require.NoError(t, err)

			assert.Equal(t, tc.waits, action.EffectiveTimeout(tc.configured))
		})
	}
}
