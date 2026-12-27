package services

import (
	"fmt"

	"github.com/knadh/koanf/v2"
)

type ServicesConfig struct {
	Timeout int `toml:"timeout" koanf:"timeout"`
	// Settle is how many seconds a started service has to stay up, 0 to not check
	Settle         int    `toml:"settle" koanf:"settle"`
	DryrunQuadlets bool   `toml:"dryrun_quadlets" koanf:"dryrun_quadlets"`
	DbusSocket     string `toml:"dbus_socket" koanf:"dbus_socket"`
}

func NewServicesConfig(k *koanf.Koanf) (ServicesConfig, error) {
	c := DefaultServicesConfig()
	if err := k.UnmarshalWithConf("services", &c, koanf.UnmarshalConf{}); err != nil {
		return ServicesConfig{}, fmt.Errorf("unable to create services config: %w", err)
	}
	return c, nil
}

func (c ServicesConfig) String() string {
	return fmt.Sprintf("Default Timeout: %v\nSettle: %v\nDry Run Quadlets: %v\nDbus Socket: %v\n", c.Timeout, c.Settle, c.DryrunQuadlets, c.DbusSocket)
}

func (c ServicesConfig) Validate() error {
	if c.Timeout < 0 {
		return fmt.Errorf("invalid services timeout: %v", c.Timeout)
	}
	if c.Settle < 0 {
		return fmt.Errorf("invalid services settle: %v", c.Settle)
	}
	return nil
}

func DefaultServicesConfig() ServicesConfig {
	return ServicesConfig{
		Timeout:        90,
		Settle:         30,
		DryrunQuadlets: false,
		DbusSocket:     "",
	}
}
