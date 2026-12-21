package materia

import (
	"fmt"

	"github.com/knadh/koanf/v2"
)

type RollbackConfig struct {
	Kind        string `koanf:"kind" toml:"kind"`
	GracePeriod int    `koanf:"grace_period" toml:"grace_period"`
}

func NewRollbackConfig(k *koanf.Koanf) (RollbackConfig, error) {
	c := DefaultRollbackConfig()
	if err := k.UnmarshalWithConf("rollback", &c, koanf.UnmarshalConf{}); err != nil {
		return RollbackConfig{}, fmt.Errorf("unable to create rollback config: %w", err)
	}
	return c, nil
}

func (c RollbackConfig) Validate() error {
	if c.Kind != "service" && c.Kind != "" {
		return fmt.Errorf("invalid rollback type: %v", c.Kind)
	}
	if c.GracePeriod < 0 {
		return fmt.Errorf("invalid rollback grace_period: %v", c.GracePeriod)
	}
	return nil
}

func (c RollbackConfig) String() string {
	if c.Kind != "" {
		res := fmt.Sprintf("Rollback mode: %v\n", c.Kind)
		if c.GracePeriod > 0 {
			res += fmt.Sprintf("Rollback grace period: %vs\n", c.GracePeriod)
		}
		return res
	}
	return "Rollback mode: None\n"
}

func DefaultRollbackConfig() RollbackConfig {
	return RollbackConfig{}
}
