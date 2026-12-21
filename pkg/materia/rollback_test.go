package materia

import (
	"testing"

	"github.com/knadh/koanf/parsers/toml"
	"github.com/knadh/koanf/providers/rawbytes"
	"github.com/knadh/koanf/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewRollbackConfig(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		k := koanf.New(".")
		cfg, err := NewRollbackConfig(k)
		require.NoError(t, err)
		assert.Equal(t, "", cfg.Kind)
		assert.Equal(t, 0, cfg.GracePeriod)
		assert.NoError(t, cfg.Validate())
	})

	t.Run("parses kind and grace_period", func(t *testing.T) {
		k := koanf.New(".")
		require.NoError(t, k.Load(rawbytes.Provider([]byte(`
[rollback]
kind = "service"
grace_period = 30
`)), toml.Parser()))
		cfg, err := NewRollbackConfig(k)
		require.NoError(t, err)
		assert.Equal(t, "service", cfg.Kind)
		assert.Equal(t, 30, cfg.GracePeriod)
		assert.NoError(t, cfg.Validate())
		assert.Contains(t, cfg.String(), "30s")
	})

	t.Run("rejects negative grace_period", func(t *testing.T) {
		cfg := RollbackConfig{Kind: "service", GracePeriod: -1}
		assert.Error(t, cfg.Validate())
	})
}
