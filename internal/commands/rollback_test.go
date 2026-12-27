package commands

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/stretchr/testify/require"
	"primamateria.systems/materia/pkg/actions"
	"primamateria.systems/materia/pkg/components"
	"primamateria.systems/materia/pkg/manifests"
	"primamateria.systems/materia/pkg/materia"
	"primamateria.systems/materia/pkg/mocks"
	"primamateria.systems/materia/pkg/plan"
	"primamateria.systems/materia/pkg/services"
	gitsource "primamateria.systems/materia/pkg/source/git"
	"primamateria.systems/materia/pkg/sourceman"
)

// gitUpstream is the repository materia syncs from
type gitUpstream struct {
	t    *testing.T
	path string
	repo *git.Repository
}

func newGitUpstream(t *testing.T) *gitUpstream {
	t.Helper()
	path := t.TempDir()
	repo, err := git.PlainInit(path, false)
	require.NoError(t, err)
	return &gitUpstream{t, path, repo}
}

// commit gives the test host a role, so the loaded manifest shows which revision is in use
func (g *gitUpstream) commit(role string) string {
	g.t.Helper()
	return g.commitFiles(map[string]string{
		"components/.gitkeep":         "",
		manifests.MateriaManifestFile: "[Hosts.testhost]\nRoles = [\"" + role + "\"]\n[Roles." + role + "]\nComponents = []\n",
	})
}

func (g *gitUpstream) commitFiles(files map[string]string) string {
	g.t.Helper()
	for name, content := range files {
		path := filepath.Join(g.path, name)
		require.NoError(g.t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(g.t, os.WriteFile(path, []byte(content), 0o644))
	}
	w, err := g.repo.Worktree()
	require.NoError(g.t, err)
	require.NoError(g.t, w.AddGlob("."))
	hash, err := w.Commit("test", &git.CommitOptions{
		Author: &object.Signature{Name: "test", Email: "test@example.com", When: time.Now()},
	})
	require.NoError(g.t, err)
	return hash.String()
}

func newGitMateria(t *testing.T, hm materia.HostManager, upstream *gitUpstream) *materia.Materia {
	t.Helper()
	tmp := t.TempDir()
	cfg, err := materia.DefaultConfig()
	require.NoError(t, err)
	cfg.Hostname = "testhost"
	cfg.MateriaDir = filepath.Join(tmp, "data")
	cfg.SourceDir = filepath.Join(tmp, "source")
	cfg.OutputDir = filepath.Join(tmp, "output")
	cfg.RemoteDir = filepath.Join(tmp, "remote")
	cfg.RunDir = tmp
	cfg.LockConfig.LockDir = tmp
	cfg.RollbackConfig.Kind = "service"
	cfg.ServicesConfig.Timeout = 10
	cfg.ServicesConfig.Settle = 0

	src, err := gitsource.NewGitSource(&gitsource.Config{URL: upstream.path, LocalRepository: cfg.SourceDir})
	require.NoError(t, err)
	sm, err := sourceman.NewSourceManager(&sourceman.SourceManConfig{SourceDir: cfg.SourceDir, RemoteDir: cfg.RemoteDir, LockDir: tmp})
	require.NoError(t, err)
	require.NoError(t, sm.AddSource(src, nil, nil, true))
	m, err := materia.New(context.Background(), cfg, hm, sm)
	require.NoError(t, err)
	return m
}

func restartPlan(t *testing.T, name string) *plan.Plan {
	t.Helper()
	p := plan.NewPlan()
	require.NoError(t, p.Add(actions.Action{
		Todo:   actions.ActionRestart,
		Parent: "hello",
		Target: components.Resource{Path: name, HostObject: name, Parent: "hello", Kind: components.ResourceTypeUnit},
	}))
	return p
}

func TestRunExecute_RollsBackToLastAppliedRevision(t *testing.T) {
	ctx := context.Background()
	upstream := newGitUpstream(t)
	hm := mocks.NewMockHostManager(t)
	m := newGitMateria(t, hm, upstream)
	hm.EXPECT().ListInstalledComponents().Return([]string{}, nil).Maybe()

	good := upstream.commit("good")
	require.NoError(t, RunSync(ctx, m, nil))
	hm.EXPECT().ApplyService(ctx, "ok.service", services.ServiceRestart, 10).Return(nil)
	hm.EXPECT().GetService(ctx, "ok.service").Return(&services.Service{Name: "ok.service", State: services.StateActive}, nil)
	hm.EXPECT().WaitUntilState(ctx, "ok.service", services.StateActive, 10).Return(nil)
	_, _, err := RunExecute(ctx, m, restartPlan(t, "ok.service"))
	require.NoError(t, err)

	// the first sync stands for a `materia plan`: it moves the source cache without applying anything
	bad := upstream.commit("bad")
	require.NoError(t, RunSync(ctx, m, nil))
	require.NoError(t, RunSync(ctx, m, nil))
	require.Equal(t, bad, m.Source.Report(ctx)["materia"].OldRevision)
	require.Equal(t, []string{"bad"}, m.Manifest.Hosts["testhost"].Roles)

	hm.EXPECT().ApplyService(ctx, "broken.service", services.ServiceRestart, 10).Return(services.ErrStateChangeFailed)
	failed := restartPlan(t, "broken.service")
	finalPlan, _, err := RunExecute(ctx, m, failed)
	require.NoError(t, err)
	require.NotSame(t, failed, finalPlan)

	require.Equal(t, good, m.Source.Report(ctx)["materia"].NewRevision)
	require.Equal(t, []string{"good"}, m.Manifest.Hosts["testhost"].Roles, "the rollback has to plan with the old manifest")
	applied, err := m.LastAppliedRevisions(ctx)
	require.NoError(t, err)
	require.Equal(t, map[string]string{"materia": good}, applied)
}

func TestRunExecute_NoRollbackWhenRevisionWasApplied(t *testing.T) {
	ctx := context.Background()
	upstream := newGitUpstream(t)
	hm := mocks.NewMockHostManager(t)
	m := newGitMateria(t, hm, upstream)

	upstream.commit("good")
	require.NoError(t, RunSync(ctx, m, nil))
	_, _, err := RunExecute(ctx, m, plan.NewPlan())
	require.NoError(t, err)

	hm.EXPECT().ApplyService(ctx, "broken.service", services.ServiceRestart, 10).Return(services.ErrStateChangeFailed)
	_, _, err = RunExecute(ctx, m, restartPlan(t, "broken.service"))
	require.ErrorContains(t, err, "previous revision is same as current")
	require.False(t, errors.Is(err, ErrRolledBack))
}
