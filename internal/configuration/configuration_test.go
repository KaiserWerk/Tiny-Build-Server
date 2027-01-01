package configuration

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func unsetTBSEnv(t *testing.T) {
	t.Helper()
	keys := []string{
		"TBS_DB_DSN",
		"TBS_DATABASE_DB_DRIVER",
		"TBS_DATABASE_DB_DSN",
		"TBS_TLS_TLS_CERTFILE",
		"TBS_TLS_TLS_KEYFILE",
		"TBS_BUILD_BASEPATH",
		"TBS_STORAGEBOX_STORAGEBOX_USERNAME",
		"TBS_STORAGEBOX_STORAGEBOX_PASSWORD",
		"TBS_STORAGEBOX_STORAGEBOX_HOST",
	}
	for _, k := range keys {
		prev, existed := os.LookupEnv(k)
		if err := os.Unsetenv(k); err != nil {
			t.Fatalf("unset %s: %v", k, err)
		}
		key, oldVal, wasSet := k, prev, existed
		t.Cleanup(func() {
			if wasSet {
				_ = os.Setenv(key, oldVal)
			} else {
				_ = os.Unsetenv(key)
			}
		})
	}
}

func TestSetupDefaultValues(t *testing.T) {
	cfg := AppConfig{}
	setupDefaultValues(&cfg)

	want := AppConfig{
		Database: Database{
			Driver: "mysql",
			DSN:    "root:root@tcp(127.0.0.1:3306)/tinybuildserver?parseTime=true",
		},
		Build: Build{
			BasePath: "data",
		},
	}

	if !reflect.DeepEqual(cfg, want) {
		t.Errorf("setupDefaultValues() = %+v, want %+v", cfg, want)
	}
}

func TestSetup(t *testing.T) {
	tests := []struct {
		name        string
		initialYAML string
		useMissing  bool
		badParent   bool
		env         map[string]string
		wantCreated bool
		wantErr     bool
		want        AppConfig
	}{
		{
			name:        "creates config from dist when missing",
			useMissing:  true,
			wantCreated: true,
			want: AppConfig{
				Database: Database{
					Driver: "mysql",
					DSN:    "root:root@tcp(127.0.0.1:3306)/tiny_build_server?charset=utf8&parseTime=true",
				},
				Build: Build{
					BasePath: "data",
				},
				StorageBox: StorageBoxConfig{
					Username: "username",
					Password: "changeme",
					Host:     "host:port",
				},
			},
		},
		{
			name: "reads existing yaml and preserves defaults for omitted fields",
			initialYAML: `database:
  driver: postgres
tls:
  certfile: /etc/ssl/cert.pem
  keyfile: /etc/ssl/key.pem
`,
			wantCreated: false,
			want: AppConfig{
				Database: Database{
					Driver: "postgres",
					DSN:    "root:root@tcp(127.0.0.1:3306)/tinybuildserver?parseTime=true",
				},
				TLS: Tls{
					CertFile: "/etc/ssl/cert.pem",
					KeyFile:  "/etc/ssl/key.pem",
				},
				Build: Build{
					BasePath: "data",
				},
			},
		},
		{
			name: "environment variables override yaml values",
			initialYAML: `database:
  driver: mysql
  dsn: yaml-dsn
build:
  basepath: yaml-path
`,
			env: map[string]string{
				"TBS_DATABASE_DB_DRIVER":             "sqlite",
				"TBS_DB_DSN":                         "env-dsn",
				"TBS_TLS_TLS_CERTFILE":               "env-cert",
				"TBS_TLS_TLS_KEYFILE":                "env-key",
				"TBS_BUILD_BASEPATH":                 "env-path",
				"TBS_STORAGEBOX_STORAGEBOX_USERNAME": "sb-user",
				"TBS_STORAGEBOX_STORAGEBOX_PASSWORD": "sb-pass",
				"TBS_STORAGEBOX_STORAGEBOX_HOST":     "sb-host:23",
			},
			wantCreated: false,
			want: AppConfig{
				Database: Database{
					Driver: "sqlite",
					DSN:    "env-dsn",
				},
				TLS: Tls{
					CertFile: "env-cert",
					KeyFile:  "env-key",
				},
				Build: Build{
					BasePath: "env-path",
				},
				StorageBox: StorageBoxConfig{
					Username: "sb-user",
					Password: "sb-pass",
					Host:     "sb-host:23",
				},
			},
		},
		{
			name:        "invalid yaml returns error",
			initialYAML: "database: [unclosed\n",
			wantErr:     true,
		},
		{
			name:      "missing parent directory returns error",
			badParent: true,
			wantErr:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			unsetTBSEnv(t)
			for k, v := range tt.env {
				t.Setenv(k, v)
			}

			dir := t.TempDir()
			cfgPath := filepath.Join(dir, "app.yaml")
			if tt.badParent {
				cfgPath = filepath.Join(dir, "no-such-dir", "app.yaml")
			} else if !tt.useMissing {
				if err := os.WriteFile(cfgPath, []byte(tt.initialYAML), 0600); err != nil {
					t.Fatalf("write config file: %v", err)
				}
			}

			got, created, err := Setup(cfgPath)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Setup() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if created != tt.wantCreated {
				t.Errorf("Setup() created = %v, want %v", created, tt.wantCreated)
			}
			if !reflect.DeepEqual(*got, tt.want) {
				t.Errorf("Setup() cfg = %+v, want %+v", *got, tt.want)
			}
			if tt.wantCreated {
				if _, err := os.Stat(cfgPath); err != nil {
					t.Errorf("expected config file to be created: %v", err)
				}
			}
		})
	}
}
