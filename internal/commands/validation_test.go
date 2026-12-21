package commands

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"primamateria.systems/materia/pkg/mocks"
)

func TestRunValidation(t *testing.T) {
	files := map[string]string{
		"MANIFEST.toml":                       "[Hosts.testhost]\nRoles = [\"web\"]\n[Hosts.empty]\n[Roles.web]\nComponents = [\"hello\"]\n",
		"components/hello/MANIFEST.toml":      "",
		"components/hello/hello.env":          "A=1\n",
		"components/unassigned/MANIFEST.toml": "",
		"components/unassigned/other.env":     "A=1\n",
	}
	tests := []struct {
		name    string
		cfg     ValidationSetup
		want    string
		wantErr string
	}{
		{name: "roles from the manifest", cfg: ValidationSetup{Hostname: "testhost"}, want: "hello"},
		{name: "roles from the arguments", cfg: ValidationSetup{Hostname: "empty", Roles: []string{"web"}}, want: "hello"},
		{name: "single component", cfg: ValidationSetup{Hostname: "empty", Component: "unassigned"}, want: "unassigned"},
		{name: "nothing assigned", cfg: ValidationSetup{Hostname: "empty"}, wantErr: `no components assigned to host "empty"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			upstream := newGitUpstream(t)
			upstream.commitFiles(files)
			hm := mocks.NewMockHostManager(t)
			hm.EXPECT().ListVolumes(mock.Anything).Return(nil, nil).Maybe()
			p, err := runValidation(context.Background(), newGitMateria(t, hm, upstream), tt.cfg)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.False(t, p.Empty())
			parents := map[string]bool{}
			for _, step := range p.Steps() {
				parents[step.Parent] = true
			}
			delete(parents, "root") // host-wide steps like the daemon reload
			require.Equal(t, map[string]bool{tt.want: true}, parents)
		})
	}
}
