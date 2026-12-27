package materia

import (
	"context"

	"primamateria.systems/materia/pkg/components"
	"primamateria.systems/materia/pkg/manifests"
	"primamateria.systems/materia/pkg/source"
)

type SourceManager interface {
	components.ComponentReader
	LoadManifest(string) (*manifests.MateriaManifest, error)
	AddSource(source.Source, *source.SyncOpts, *source.SyncReport, bool) error
	LoadRemotes(ctx context.Context, filename string) error
	Sync(context.Context, *source.SyncOpts) error
	Report(context.Context) map[string]source.SyncReport
	// Rollback moves every source back to its last applied revision, keyed like Report.
	// Sources without one go back to where they were before the last sync.
	Rollback(ctx context.Context, applied map[string]string) error
	CleanAll(context.Context) error
}

type SourceSyncReport struct {
	Name          string
	StartRevision string
	EndRevision   string
}
