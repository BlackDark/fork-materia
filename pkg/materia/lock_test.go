package materia

import (
	"path/filepath"
	"testing"

	"github.com/knadh/koanf/providers/confmap"
	"github.com/knadh/koanf/v2"
	"github.com/stretchr/testify/require"
)

func TestNewConfig_Lock(t *testing.T) {
	tests := []struct {
		name string
		conf map[string]any
		want LockConfig
	}{
		{
			name: "defaults to a file lock in the run dir",
			conf: map[string]any{"run_dir": "/custom/run"},
			want: LockConfig{Type: "file", LockDir: "/custom/run"},
		},
		{
			name: "lock table",
			conf: map[string]any{"lock.type": "none", "lock.timeout": 42, "lock.lock_dir": "/locks"},
			want: LockConfig{Type: "none", Timeout: 42, LockDir: "/locks"},
		},
		{
			name: "partial lock table keeps the other defaults",
			conf: map[string]any{"run_dir": "/custom/run", "lock.timeout": "7"},
			want: LockConfig{Type: "file", Timeout: 7, LockDir: "/custom/run"},
		},
		{
			name: "deprecated 0.8 settings",
			conf: map[string]any{"run_dir": "/custom/run", "lock": "dbus", "lock_timeout": 5},
			want: LockConfig{Type: "dbus", Timeout: 5, LockDir: "/custom/run"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			k := koanf.New(".")
			require.NoError(t, k.Load(confmap.Provider(tt.conf, "."), nil))
			c, err := NewConfig(k)
			require.NoError(t, err)
			require.Equal(t, tt.want, c.LockConfig)
		})
	}
}

func TestLockConfig_Validate(t *testing.T) {
	require.NoError(t, LockConfig{}.Validate())
	require.NoError(t, LockConfig{Type: "none"}.Validate())
	require.Error(t, LockConfig{Type: "flock"}.Validate())
	require.Error(t, LockConfig{Type: "file", Timeout: -1}.Validate())
}

func TestSetupDirectories_CreatesLockDir(t *testing.T) {
	// the source cache is file locked whatever the run lock type is
	for _, lockType := range []string{"file", "dbus", "none"} {
		t.Run(lockType, func(t *testing.T) {
			tmp := t.TempDir()
			c := &MateriaConfig{
				MateriaDir: filepath.Join(tmp, "data"),
				OutputDir:  filepath.Join(tmp, "output"),
				SourceDir:  filepath.Join(tmp, "source"),
				RemoteDir:  filepath.Join(tmp, "remote"),
				RunDir:     filepath.Join(tmp, "run"),
				LockConfig: LockConfig{Type: lockType, LockDir: filepath.Join(tmp, "locks")},
			}
			require.NoError(t, SetupDirectories(c))
			require.DirExists(t, c.LockConfig.LockDir)
		})
	}
}
