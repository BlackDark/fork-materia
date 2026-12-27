package planner

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"primamateria.systems/materia/pkg/actions"
	"primamateria.systems/materia/pkg/components"
	"primamateria.systems/materia/pkg/containers"
	"primamateria.systems/materia/pkg/plan"
)

func TestAddImagePulls(t *testing.T) {
	res := func(path, content string) components.Resource {
		return components.Resource{Path: path, HostObject: path, Parent: "app", Kind: components.FindResourceType(path), Content: content}
	}
	tests := []struct {
		name      string
		restarted string
		resources []components.Resource
		want      []containers.ImagePull
	}{
		{
			name:      "digest pinned",
			restarted: "web.container",
			resources: []components.Resource{res("web.container", "[Container]\nImage=docker://r.test/web:1@sha256:abc\n")},
			want:      []containers.ImagePull{{Image: "r.test/web:1@sha256:abc", Policy: "missing"}},
		},
		{
			name:      "pull policy and drop-in override",
			restarted: "web.container",
			resources: []components.Resource{
				res("web.container", "[Container]\nImage=r.test/web:1\nPull=newer\n"),
				res("web.container.d/10-tag.conf", "[Container]\nImage=r.test/web:2\n"),
			},
			want: []containers.ImagePull{{Image: "r.test/web:2", Policy: "newer"}},
		},
		{
			name:      "image unit",
			restarted: "web.container",
			resources: []components.Resource{
				res("web.container", "[Container]\nImage=web.image\n"),
				res("web.image", "[Image]\nImage=r.test/web:1\nAuthFile=/etc/auth.json\nTLSVerify=false\n"),
			},
			want: []containers.ImagePull{{Image: "r.test/web:1", Policy: "missing", AuthFile: "/etc/auth.json", SkipTLSVerify: true}},
		},
		{
			name:      "containers of a restarted pod",
			restarted: "app.pod",
			resources: []components.Resource{
				res("app.pod", "[Pod]\n"),
				res("web.container", "[Container]\nImage=r.test/web:1\nPod=app.pod\n"),
				res("other.container", "[Container]\nImage=r.test/other:1\n"),
			},
			want: []containers.ImagePull{{Image: "r.test/web:1", Policy: "missing"}},
		},
		{
			name:      "never pull",
			restarted: "web.container",
			resources: []components.Resource{res("web.container", "[Container]\nImage=r.test/web:1\nPull=never\n")},
		},
		{
			name:      "build unit",
			restarted: "web.container",
			resources: []components.Resource{res("web.container", "[Container]\nImage=web.build\n")},
		},
		{
			name:      "tag made by a build unit",
			restarted: "web.container",
			resources: []components.Resource{
				res("web.container", "[Container]\nImage=myimage:latest\n"),
				res("web.build", "[Build]\nImageTag=myimage:latest\n"),
			},
		},
		{
			name:      "local image",
			restarted: "web.container",
			resources: []components.Resource{res("web.container", "[Container]\nImage=localhost/web:1\n")},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			comp, err := components.NewComponent("app")
			require.NoError(t, err)
			var target components.Resource
			for _, r := range tt.resources {
				require.NoError(t, comp.Resources.Add(r))
				if r.Path == tt.restarted {
					target = r
				}
			}
			p := plan.NewPlan()
			require.NoError(t, p.Add(actions.Action{Todo: actions.ActionRestart, Parent: "app", Target: target}))

			AddImagePulls(p, []*components.Component{comp})
			assert.Equal(t, tt.want, p.ImagePulls(target.Service()))
		})
	}
}
