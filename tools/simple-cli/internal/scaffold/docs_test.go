package scaffold

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"simple-cli/internal/fsx"
)

func TestDocumentationFiles(t *testing.T) {
	tests := []struct {
		name string
		fs   *fstest.MapFS
		want []string
	}{
		{
			name: "paths are sorted and rooted at destinations",
			fs: &fstest.MapFS{
				"templates/agent/skills/z/SKILL.md":     {Data: []byte("z")},
				"templates/agent/skills/build/SKILL.md": {Data: []byte("skill")},
				"templates/README.md":                   {Data: []byte("excluded")},
				"templates/AGENTS.md":                   {Data: []byte("agents")},
			},
			want: []string{
				".agents/.cli/AGENTS.template.md",
				".agents/skills/build/SKILL.md",
				".agents/skills/z/SKILL.md",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files, err := DocumentationFiles(tt.fs)
			if err != nil {
				t.Fatalf("DocumentationFiles() error = %v", err)
			}
			got := make([]string, len(files))
			for i, file := range files {
				got[i] = file.Path
			}
			if len(got) != len(tt.want) {
				t.Fatalf("paths = %v, want %v", got, tt.want)
			}
			for i := range tt.want {
				if got[i] != tt.want[i] {
					t.Errorf("paths = %v, want %v", got, tt.want)
					break
				}
			}
		})
	}
}

func TestDocumentationFilesIncludeRootTemplateCopies(t *testing.T) {
	files, err := DocumentationFiles(TemplatesFS)
	if err != nil {
		t.Fatalf("DocumentationFiles() error = %v", err)
	}
	want := map[string]string{
		".agents/.cli/AGENTS.template.md": "templates/AGENTS.md",
	}
	for path, template := range want {
		expected, err := TemplatesFS.ReadFile(template)
		if err != nil {
			t.Fatalf("reading %s: %v", template, err)
		}
		found := false
		for _, file := range files {
			if file.Path == path {
				found = true
				if string(file.Content) != string(expected) {
					t.Errorf("%s content differs from %s", path, template)
				}
				break
			}
		}
		if !found {
			t.Errorf("DocumentationFiles() omitted root template copy %s", path)
		}
	}
}

func TestDocumentationFilesRootTemplateReadError(t *testing.T) {
	fsys := &fsx.MockTemplateFS{ReadErrors: map[string]error{
		"templates/AGENTS.md": errors.New("template unavailable"),
	}}
	_, err := DocumentationFiles(fsys)
	if err == nil || !strings.Contains(err.Error(), "failed to read root guidance template templates/AGENTS.md") {
		t.Errorf("DocumentationFiles() error = %v, want root template read error", err)
	}
}

func TestDocumentationTemplateErrors(t *testing.T) {
	tests := []struct {
		name string
		fs   *fsx.MockTemplateFS
		want string
	}{
		{name: "directory read", fs: &fsx.MockTemplateFS{ReadDirErr: errors.New("cannot list")}, want: "failed to read documentation templates"},
		{name: "file read", fs: &fsx.MockTemplateFS{ReadErrors: map[string]error{"templates/agent/skills/file.md": errors.New("cannot read")}, Files: map[string][]byte{"templates/agent/skills/file.md": []byte("guide")}}, want: "failed to read documentation template"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := DocumentationFiles(tt.fs)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("DocumentationFiles() error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestFingerprintDocumentationFilesChangesWithDocumentSet(t *testing.T) {
	tests := []struct {
		name   string
		change func(*fstest.MapFS)
	}{
		{name: "content edit", change: func(files *fstest.MapFS) { (*files)["templates/agent/skills/guide/SKILL.md"].Data = []byte("changed") }},
		{name: "added file", change: func(files *fstest.MapFS) {
			(*files)["templates/agent/skills/extra/SKILL.md"] = &fstest.MapFile{Data: []byte("extra")}
		}},
		{name: "removed file", change: func(files *fstest.MapFS) { delete(*files, "templates/agent/skills/guide/SKILL.md") }},
		{name: "renamed file", change: func(files *fstest.MapFS) {
			file := (*files)["templates/agent/skills/guide/SKILL.md"]
			delete(*files, "templates/agent/skills/guide/SKILL.md")
			(*files)["templates/agent/skills/renamed/SKILL.md"] = file
		}},
		{name: "root template edit", change: func(files *fstest.MapFS) { (*files)["templates/AGENTS.md"].Data = []byte("different root guidance") }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := &fstest.MapFS{
				"templates/agent/skills/guide/SKILL.md": {Data: []byte("first")},
				"templates/agent/skills/keep/SKILL.md":  {Data: []byte("keep")},
				"templates/AGENTS.md":                   {Data: []byte("root guidance")},
			}
			baseFiles, err := DocumentationFiles(base)
			if err != nil {
				t.Fatalf("base DocumentationFiles() error = %v", err)
			}
			first := FingerprintDocumentationFiles(baseFiles)
			again := FingerprintDocumentationFiles(baseFiles)
			if first != again {
				t.Fatalf("fingerprints differ: %q and %q", first, again)
			}
			changedFS := &fstest.MapFS{}
			for name, file := range *base {
				copyFile := *file
				copyFile.Data = append([]byte(nil), file.Data...)
				(*changedFS)[name] = &copyFile
			}
			tt.change(changedFS)
			changedFiles, err := DocumentationFiles(changedFS)
			if err != nil {
				t.Fatalf("changed DocumentationFiles() error = %v", err)
			}
			changed := FingerprintDocumentationFiles(changedFiles)
			if changed == first {
				t.Errorf("fingerprint did not change after %s", tt.name)
			}
		})
	}
}

func TestDocumentationFingerprint(t *testing.T) {
	first, err := DocumentationFingerprint()
	if err != nil {
		t.Fatalf("DocumentationFingerprint() error = %v", err)
	}
	again, err := DocumentationFingerprint()
	if err != nil {
		t.Fatalf("second DocumentationFingerprint() error = %v", err)
	}
	if first != again {
		t.Errorf("fingerprints differ: %q and %q", first, again)
	}
}

func TestCreateMonorepoStructureWritesDocsStamp(t *testing.T) {
	tests := []struct {
		name    string
		version string
	}{
		{name: "running version is recorded", version: "1.2.3"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			disk := &fsx.MockFileSystem{Files: make(map[string][]byte)}
			root := filepath.Join("/repo", tt.name)
			err := CreateMonorepoStructure(disk, TemplatesFS, root, MonorepoConfig{
				ProjectName: "example",
				TenantName:  "acme",
				CLIVersion:  tt.version,
			})
			if err != nil {
				t.Fatalf("CreateMonorepoStructure() error = %v", err)
			}

			raw, ok := disk.Files[filepath.Join(root, filepath.FromSlash(DocumentationStampPath))]
			if !ok {
				t.Fatal("docs stamp was not written")
			}
			if _, ok := disk.Files[filepath.Join(root, ".simple/docs.json")]; ok {
				t.Error("docs stamp was written at obsolete path .simple/docs.json")
			}
			var stamp struct {
				Fingerprint string   `json:"fingerprint"`
				CLIVersion  string   `json:"cliVersion"`
				Files       []string `json:"files"`
			}
			if err := json.Unmarshal(raw, &stamp); err != nil {
				t.Fatalf("invalid docs stamp: %v", err)
			}
			if stamp.Fingerprint == "" || stamp.CLIVersion != tt.version || len(stamp.Files) == 0 {
				t.Errorf("stamp = %+v, want fingerprint, version %q, and docs paths", stamp, tt.version)
			}
			for _, path := range []string{".agents/.cli/AGENTS.template.md"} {
				if _, ok := disk.Files[filepath.Join(root, filepath.FromSlash(path))]; !ok {
					t.Errorf("root template copy %s was not written", path)
				}
				if !containsPath(stamp.Files, path) {
					t.Errorf("stamp omits root template copy %s: %v", path, stamp.Files)
				}
			}
			if raw[len(raw)-1] != '\n' {
				t.Error("stamp does not end with a newline")
			}
			for i := 1; i < len(stamp.Files); i++ {
				if stamp.Files[i-1] > stamp.Files[i] {
					t.Errorf("stamp paths are not sorted: %v", stamp.Files)
					break
				}
			}
		})
	}
}

func containsPath(paths []string, want string) bool {
	for _, path := range paths {
		if path == want {
			return true
		}
	}
	return false
}

func TestMarshalDocumentationStamp(t *testing.T) {
	raw, err := MarshalDocumentationStamp("fingerprint", "2.0.0", []DocumentationFile{
		{Path: ".agents/skills/z/SKILL.md"},
		{Path: ".agents/skills/a/SKILL.md"},
	})
	if err != nil {
		t.Fatalf("MarshalDocumentationStamp() error = %v", err)
	}
	want := "{\n  \"fingerprint\": \"fingerprint\",\n  \"cliVersion\": \"2.0.0\",\n  \"files\": [\n    \".agents/skills/a/SKILL.md\",\n    \".agents/skills/z/SKILL.md\"\n  ]\n}\n"
	if string(raw) != want {
		t.Errorf("stamp = %q, want %q", raw, want)
	}
}
