package buildservice

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/KaiserWerk/Tiny-Build-Server/internal/configuration"
	"github.com/KaiserWerk/Tiny-Build-Server/internal/dbservice"
	"github.com/KaiserWerk/Tiny-Build-Server/internal/entity"
	"github.com/KaiserWerk/Tiny-Build-Server/internal/logging"
)

type stubLogger struct {
	logging.ILogger
	fields map[string]any
}

func (s *stubLogger) WithField(key string, value any) logging.ILogger {
	next := make(map[string]any, len(s.fields)+1)
	for k, v := range s.fields {
		next[k] = v
	}
	next[key] = value
	return &stubLogger{fields: next}
}

type stubDBService struct {
	dbservice.IDBService
	settings map[string]string
	err      error
}

func (s *stubDBService) GetAllSettings() (map[string]string, error) {
	return s.settings, s.err
}

func TestNew(t *testing.T) {
	cfg := &configuration.AppConfig{
		Build: configuration.Build{BasePath: "data"},
	}
	logger := &stubLogger{}
	db := &stubDBService{}

	bs := New(cfg, nil, logger, db, nil)
	if bs == nil {
		t.Fatal("New() returned nil")
	}
	if bs.Cfg != cfg {
		t.Errorf("Cfg = %p, want %p", bs.Cfg, cfg)
	}
	if bs.DBSvc != db {
		t.Errorf("DBSvc = %v, want %v", bs.DBSvc, db)
	}
	sl, ok := bs.Logger.(*stubLogger)
	if !ok {
		t.Fatalf("Logger type = %T, want *stubLogger", bs.Logger)
	}
	if got := sl.fields["context"]; got != "buildSvc" {
		t.Errorf("logger field context = %v, want %q", got, "buildSvc")
	}
}

func TestBuildService_GetRepositoryUrl(t *testing.T) {
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	tests := []struct {
		name            string
		ctx             context.Context
		cont            *entity.BuildDefinitionContent
		withCredentials bool
		want            string
		wantErr         error
		wantAnyErr      bool
	}{
		{
			name:            "canceled context",
			ctx:             canceledCtx,
			cont:            &entity.BuildDefinitionContent{},
			withCredentials: false,
			wantErr:         ErrCanceled,
		},
		{
			name: "local hoster without credentials",
			ctx:  context.Background(),
			cont: &entity.BuildDefinitionContent{
				Repository: entity.Repository{
					Hoster:       "local",
					Url:          "/srv/repos/app.git",
					AccessUser:   "user",
					AccessSecret: "secret",
				},
			},
			withCredentials: false,
			want:            "/srv/repos/app.git",
		},
		{
			name: "local hoster ignores withCredentials",
			ctx:  context.Background(),
			cont: &entity.BuildDefinitionContent{
				Repository: entity.Repository{
					Hoster:       "local",
					Url:          "/srv/repos/app.git",
					AccessUser:   "user",
					AccessSecret: "secret",
				},
			},
			withCredentials: true,
			want:            "/srv/repos/app.git",
		},
		{
			name: "remote hoster without credentials",
			ctx:  context.Background(),
			cont: &entity.BuildDefinitionContent{
				Repository: entity.Repository{
					Hoster:       "github",
					Url:          "https://github.com/example/repo.git",
					AccessUser:   "user",
					AccessSecret: "secret",
				},
			},
			withCredentials: false,
			want:            "https://github.com/example/repo.git",
		},
		{
			name: "remote hoster with credentials",
			ctx:  context.Background(),
			cont: &entity.BuildDefinitionContent{
				Repository: entity.Repository{
					Hoster:       "github",
					Url:          "https://github.com/example/repo.git",
					AccessUser:   "alice",
					AccessSecret: "s3cr3t",
				},
			},
			withCredentials: true,
			want:            "https://alice:s3cr3t@github.com/example/repo.git",
		},
		{
			name: "remote hoster with special characters in credentials",
			ctx:  context.Background(),
			cont: &entity.BuildDefinitionContent{
				Repository: entity.Repository{
					Hoster:       "gitlab",
					Url:          "https://gitlab.example.com/group/repo.git",
					AccessUser:   "user@domain",
					AccessSecret: "p:ss/word",
				},
			},
			withCredentials: true,
			want:            "https://user%40domain:p%3Ass%2Fword@gitlab.example.com/group/repo.git",
		},
		{
			name: "remote hoster with empty password",
			ctx:  context.Background(),
			cont: &entity.BuildDefinitionContent{
				Repository: entity.Repository{
					Hoster:       "github",
					Url:          "https://github.com/example/repo.git",
					AccessUser:   "token",
					AccessSecret: "",
				},
			},
			withCredentials: true,
			want:            "https://token:@github.com/example/repo.git",
		},
		{
			name: "remote hoster with invalid url",
			ctx:  context.Background(),
			cont: &entity.BuildDefinitionContent{
				Repository: entity.Repository{
					Hoster: "github",
					Url:    "://not-a-valid-url",
				},
			},
			withCredentials: false,
			wantAnyErr:      true,
		},
	}

	bs := &BuildService{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := bs.GetRepositoryUrl(tt.ctx, tt.cont, tt.withCredentials)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("GetRepositoryUrl() error = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if (err != nil) != tt.wantAnyErr {
				t.Fatalf("GetRepositoryUrl() error = %v, wantAnyErr %v", err, tt.wantAnyErr)
			}
			if got != tt.want {
				t.Errorf("GetRepositoryUrl() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestBuildService_GetBasePath(t *testing.T) {
	tests := []struct {
		name       string
		cfgPath    string
		dbSettings map[string]string
		dbErr      error
		want       string
		wantCfg    string
	}{
		{
			name:       "db setting overrides config",
			cfgPath:    "old-path",
			dbSettings: map[string]string{"base_datapath": "/var/tbs"},
			want:       "/var/tbs",
			wantCfg:    "/var/tbs",
		},
		{
			name:       "empty db setting keeps config",
			cfgPath:    "cfg-path",
			dbSettings: map[string]string{"base_datapath": ""},
			want:       "cfg-path",
			wantCfg:    "cfg-path",
		},
		{
			name:       "missing db setting keeps config",
			cfgPath:    "cfg-path",
			dbSettings: map[string]string{"other": "value"},
			want:       "cfg-path",
			wantCfg:    "cfg-path",
		},
		{
			name:    "db error falls back to config",
			cfgPath: "fallback-path",
			dbErr:   errors.New("db unavailable"),
			want:    "fallback-path",
			wantCfg: "fallback-path",
		},
		{
			name:    "db error with empty config returns empty",
			cfgPath: "",
			dbErr:   errors.New("db unavailable"),
			want:    "",
			wantCfg: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &configuration.AppConfig{
				Build: configuration.Build{BasePath: tt.cfgPath},
			}
			bs := &BuildService{
				Cfg:   cfg,
				DBSvc: &stubDBService{settings: tt.dbSettings, err: tt.dbErr},
			}

			got := bs.GetBasePath()
			if got != tt.want {
				t.Errorf("GetBasePath() = %q, want %q", got, tt.want)
			}
			if bs.Cfg.Build.BasePath != tt.wantCfg {
				t.Errorf("Cfg.Build.BasePath = %q, want %q", bs.Cfg.Build.BasePath, tt.wantCfg)
			}
		})
	}
}

func TestGetPreparedContent(t *testing.T) {
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	tests := []struct {
		name       string
		ctx        context.Context
		raw        string
		vars       []entity.UserVariable
		want       *entity.BuildDefinitionContent
		wantRaw    string
		wantErr    error
		wantAnyErr bool
	}{
		{
			name:    "canceled context",
			ctx:     canceledCtx,
			raw:     "project_type: go\n",
			wantErr: ErrCanceled,
			wantRaw: "project_type: go\n",
		},
		{
			name: "valid yaml with variable substitution",
			ctx:  context.Background(),
			raw:  "project_type: ${TYPE}\nrepository:\n  hoster: local\n  hoster_url: /tmp/${REPO}\nbuild:\n  - go build\n",
			vars: []entity.UserVariable{
				{Variable: "TYPE", Value: "go"},
				{Variable: "REPO", Value: "demo.git"},
			},
			want: &entity.BuildDefinitionContent{
				ProjectType: "go",
				Repository: entity.Repository{
					Hoster: "local",
					Url:    "/tmp/demo.git",
				},
				Build: []string{"go build"},
			},
			wantRaw: "project_type: go\nrepository:\n  hoster: local\n  hoster_url: /tmp/demo.git\nbuild:\n  - go build\n",
		},
		{
			name: "valid yaml without variables",
			ctx:  context.Background(),
			raw:  "project_type: go\nbuild:\n  - go test ./...\n",
			vars: nil,
			want: &entity.BuildDefinitionContent{
				ProjectType: "go",
				Build:       []string{"go test ./..."},
			},
			wantRaw: "project_type: go\nbuild:\n  - go test ./...\n",
		},
		{
			name:       "invalid yaml",
			ctx:        context.Background(),
			raw:        "project_type: [unclosed\n",
			wantAnyErr: true,
			wantRaw:    "project_type: [unclosed\n",
		},
		{
			name: "variable substitution produces invalid yaml",
			ctx:  context.Background(),
			raw:  "build:\n  - ${CMD}\n",
			vars: []entity.UserVariable{
				{Variable: "CMD", Value: "[unclosed"},
			},
			wantAnyErr: true,
			wantRaw:    "build:\n  - [unclosed\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bd := &entity.BuildDefinition{Raw: tt.raw}
			got, err := GetPreparedContent(tt.ctx, bd, tt.vars)
			if bd.Raw != tt.wantRaw {
				t.Errorf("bd.Raw = %q, want %q", bd.Raw, tt.wantRaw)
			}
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("GetPreparedContent() error = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if (err != nil) != tt.wantAnyErr {
				t.Fatalf("GetPreparedContent() error = %v, wantAnyErr %v", err, tt.wantAnyErr)
			}
			if !tt.wantAnyErr && !reflect.DeepEqual(got, tt.want) {
				t.Errorf("GetPreparedContent() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestBuildService_CloneRepository(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not available in PATH")
	}

	srcDir := t.TempDir()
	runGit := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
	}

	runGit(srcDir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(srcDir, "hello.txt"), []byte("hello"), 0600); err != nil {
		t.Fatalf("write hello.txt: %v", err)
	}
	runGit(srcDir, "add", "hello.txt")
	runGit(srcDir, "commit", "-m", "initial")

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	bs := &BuildService{}
	tests := []struct {
		name    string
		ctx     context.Context
		branch  string
		repoURL string
		wantErr bool
	}{
		{
			name:    "canceled context",
			ctx:     canceledCtx,
			branch:  "main",
			repoURL: srcDir,
			wantErr: true,
		},
		{
			name:    "missing branch",
			ctx:     context.Background(),
			branch:  "does-not-exist",
			repoURL: srcDir,
			wantErr: true,
		},
		{
			name:    "valid local repository",
			ctx:     context.Background(),
			branch:  "main",
			repoURL: srcDir,
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dest := filepath.Join(t.TempDir(), "clone")
			err := bs.CloneRepository(tt.ctx, tt.branch, tt.repoURL, dest)
			if (err != nil) != tt.wantErr {
				t.Fatalf("CloneRepository() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr {
				content, err := os.ReadFile(filepath.Join(dest, "hello.txt"))
				if err != nil {
					t.Fatalf("read cloned file: %v", err)
				}
				if string(content) != "hello" {
					t.Errorf("cloned content = %q, want %q", string(content), "hello")
				}
			}
		})
	}
}
