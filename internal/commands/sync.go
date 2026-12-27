package commands

import (
	"context"

	"charm.land/log/v2"
	"github.com/knadh/koanf/v2"
	"primamateria.systems/materia/pkg/materia"
	"primamateria.systems/materia/pkg/source"
)

// shared between cli and server
func RunSync(ctx context.Context, m *materia.Materia, opts *source.SyncOpts) error {
	if err := m.Sync(ctx, opts, m.Config.NoSync); err != nil {
		return err
	}
	return m.ApplyHold(ctx, opts)
}

func SyncCmd(ctx context.Context, k *koanf.Koanf) error {
	m, err := SetupFromCli(ctx, k)
	if err != nil {
		return err
	}
	defer func() {
		if err := m.Close(); err != nil {
			log.Warnf("error closing materia: %v", err)
		}
	}()
	return RunSync(ctx, m, nil)
}
