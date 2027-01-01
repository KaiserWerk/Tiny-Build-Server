package common

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestZipFiles(t *testing.T) {
	dir := t.TempDir()
	subDir := filepath.Join(dir, "sub")
	if err := os.MkdirAll(subDir, 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	fileA := filepath.Join(dir, "a.txt")
	fileB := filepath.Join(subDir, "b.txt")
	if err := os.WriteFile(fileA, []byte("alpha"), 0600); err != nil {
		t.Fatalf("write a.txt: %v", err)
	}
	if err := os.WriteFile(fileB, []byte("beta"), 0600); err != nil {
		t.Fatalf("write b.txt: %v", err)
	}

	tests := []struct {
		name    string
		keepFS  bool
		files   []string
		want    map[string]string
		wantErr bool
	}{
		{
			name:   "empty file list",
			keepFS: false,
			files:  nil,
			want:   map[string]string{},
		},
		{
			name:   "single file without preserving path",
			keepFS: false,
			files:  []string{fileB},
			want: map[string]string{
				"b.txt": "beta",
			},
		},
		{
			name:   "multiple files without preserving path",
			keepFS: false,
			files:  []string{fileA, fileB},
			want: map[string]string{
				"a.txt": "alpha",
				"b.txt": "beta",
			},
		},
		{
			name:   "multiple files preserving path",
			keepFS: true,
			files:  []string{fileA, fileB},
			want: map[string]string{
				fileA: "alpha",
				fileB: "beta",
			},
		},
		{
			name:    "missing file returns error",
			keepFS:  false,
			files:   []string{filepath.Join(dir, "missing.txt")},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			err := ZipFiles(&buf, tt.keepFS, tt.files)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ZipFiles() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}

			r, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
			if err != nil {
				t.Fatalf("zip.NewReader() error = %v", err)
			}

			got := make(map[string]string, len(r.File))
			for _, f := range r.File {
				rc, err := f.Open()
				if err != nil {
					t.Fatalf("open zip entry %q: %v", f.Name, err)
				}
				data, err := io.ReadAll(rc)
				_ = rc.Close()
				if err != nil {
					t.Fatalf("read zip entry %q: %v", f.Name, err)
				}
				got[f.Name] = string(data)
			}

			if len(got) != len(tt.want) {
				t.Fatalf("entry count = %d, want %d (%v)", len(got), len(tt.want), got)
			}
			for name, wantContent := range tt.want {
				if gotContent, ok := got[name]; !ok || gotContent != wantContent {
					t.Errorf("entry %q = %q (present=%v), want %q", name, gotContent, ok, wantContent)
				}
			}
		})
	}
}

func createTestZip(t *testing.T, path string, entries []struct {
	name    string
	isDir   bool
	content string
}) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create zip: %v", err)
	}
	zw := zip.NewWriter(f)
	for _, e := range entries {
		hdr := &zip.FileHeader{
			Name:   e.name,
			Method: zip.Deflate,
		}
		if e.isDir {
			hdr.SetMode(os.ModeDir | 0755)
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatalf("create header %q: %v", e.name, err)
		}
		if !e.isDir {
			if _, err := io.WriteString(w, e.content); err != nil {
				t.Fatalf("write entry %q: %v", e.name, err)
			}
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip writer: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close zip file: %v", err)
	}
}

func TestUnzipFile(t *testing.T) {
	baseDir := t.TempDir()

	validZip := filepath.Join(baseDir, "valid.zip")
	createTestZip(t, validZip, []struct {
		name    string
		isDir   bool
		content string
	}{
		{name: "root.txt", content: "root-content"},
		{name: "nested/", isDir: true},
		{name: "nested/child.txt", content: "child-content"},
	})

	emptyZip := filepath.Join(baseDir, "empty.zip")
	createTestZip(t, emptyZip, nil)

	corruptZip := filepath.Join(baseDir, "corrupt.zip")
	if err := os.WriteFile(corruptZip, []byte("not a zip archive"), 0600); err != nil {
		t.Fatalf("write corrupt zip: %v", err)
	}

	tests := []struct {
		name      string
		zipFile   string
		wantErr   bool
		wantFiles map[string]string
		wantDirs  []string
	}{
		{
			name:    "non-existent zip file",
			zipFile: filepath.Join(baseDir, "missing.zip"),
			wantErr: true,
		},
		{
			name:    "corrupt zip file",
			zipFile: corruptZip,
			wantErr: true,
		},
		{
			name:      "empty zip file",
			zipFile:   emptyZip,
			wantFiles: map[string]string{},
		},
		{
			name:    "valid zip with directory and files",
			zipFile: validZip,
			wantDirs: []string{
				"nested",
			},
			wantFiles: map[string]string{
				"root.txt":         "root-content",
				"nested/child.txt": "child-content",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target := t.TempDir()
			err := UnzipFile(tt.zipFile, target)
			if (err != nil) != tt.wantErr {
				t.Fatalf("UnzipFile() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}

			for _, d := range tt.wantDirs {
				info, err := os.Stat(filepath.Join(target, d))
				if err != nil {
					t.Fatalf("expected dir %q: %v", d, err)
				}
				if !info.IsDir() {
					t.Errorf("%q is not a directory", d)
				}
			}

			for name, wantContent := range tt.wantFiles {
				data, err := os.ReadFile(filepath.Join(target, name))
				if err != nil {
					t.Fatalf("read extracted file %q: %v", name, err)
				}
				if string(data) != wantContent {
					t.Errorf("file %q = %q, want %q", name, string(data), wantContent)
				}
			}
		})
	}
}
