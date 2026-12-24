package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"simple-cli/internal/fsx"
)

type skillsTestFS struct {
	*fsx.MockFileSystem
	symlinks map[string]bool
}

func (f *skillsTestFS) Lstat(name string) (fs.FileInfo, error) {
	if f.symlinks[filepath.Clean(name)] {
		return skillsTestFileInfo{name: filepath.Base(name), mode: fs.ModeSymlink | 0777}, nil
	}
	return f.MockFileSystem.Lstat(name)
}

func (f *skillsTestFS) ReadDir(name string) ([]fs.DirEntry, error) {
	prefix := filepath.Clean(name) + string(filepath.Separator)
	var entries []fs.DirEntry
	for file := range f.Files {
		if strings.HasPrefix(filepath.Clean(file), prefix) {
			entries = append(entries, skillsTestDirEntry{name: filepath.Base(file)})
		}
	}
	return entries, nil
}

type skillsTestFileInfo struct {
	name string
	mode fs.FileMode
}

func (i skillsTestFileInfo) Name() string       { return i.name }
func (i skillsTestFileInfo) Size() int64        { return 0 }
func (i skillsTestFileInfo) Mode() fs.FileMode  { return i.mode }
func (i skillsTestFileInfo) ModTime() time.Time { return time.Time{} }
func (i skillsTestFileInfo) IsDir() bool        { return i.mode.IsDir() }
func (i skillsTestFileInfo) Sys() any           { return nil }

type skillsTestDirEntry struct{ name string }

func (e skillsTestDirEntry) Name() string               { return e.name }
func (e skillsTestDirEntry) IsDir() bool                { return false }
func (e skillsTestDirEntry) Type() fs.FileMode          { return 0 }
func (e skillsTestDirEntry) Info() (fs.FileInfo, error) { return skillsTestFileInfo{name: e.name}, nil }

func TestSkillsHelpRegisteredOnRoot(t *testing.T) {
	found := false
	for _, cmd := range RootCmd.Commands() {
		if cmd.Name() == "skills" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("skills command is not registered on RootCmd")
	}
	if !slices.Contains(skillsUpdateCmd.Aliases, "install") {
		t.Errorf("skills update aliases = %v, want install", skillsUpdateCmd.Aliases)
	}
	if skillsUpdateCmd.Flags().Lookup("internal") == nil {
		t.Error("skills update missing --internal flag")
	}
	if skillsUpdateCmd.Flags().Lookup("dir") == nil {
		t.Error("skills update missing --dir flag")
	}
}

func TestRunSkillsUpdate_PublicOnlyDefaultTargets(t *testing.T) {
	disk := &skillsTestFS{MockFileSystem: &fsx.MockFileSystem{Files: map[string][]byte{}}}
	internalCalled := false
	deps := skillsDeps{
		fsys:    disk,
		homeDir: "/home/dev",
		fetchPublic: func(context.Context) ([]fetchedSkill, error) {
			return []fetchedSkill{
				{
					name: "data-modeling",
					files: []fetchedSkillFile{
						{relPath: "SKILL.md", content: []byte("# Data modeling\n")},
						{relPath: "references/types.md", content: []byte("types")},
					},
				},
			}, nil
		},
		fetchInternal: func(context.Context) ([]fetchedSkill, error) {
			internalCalled = true
			return nil, errors.New("should not be called")
		},
	}

	out := new(bytes.Buffer)
	if err := runSkillsUpdate(context.Background(), out, deps, skillsUpdateOptions{}); err != nil {
		t.Fatalf("runSkillsUpdate() error = %v", err)
	}
	if internalCalled {
		t.Error("fetchInternal was called without --internal")
	}
	for _, want := range []string{
		"/home/dev/.agents/skills/data-modeling/SKILL.md",
		"/home/dev/.agents/skills/data-modeling/references/types.md",
		"/home/dev/.gemini/config/skills/data-modeling/SKILL.md",
		"/home/dev/.simple/skills-manifest.json",
	} {
		if _, ok := disk.Files[filepath.FromSlash(want)]; !ok {
			t.Errorf("expected file %s to be written", want)
		}
	}

	// Second run with identical contents reports up to date.
	out.Reset()
	if err := runSkillsUpdate(context.Background(), out, deps, skillsUpdateOptions{}); err != nil {
		t.Fatalf("second runSkillsUpdate() error = %v", err)
	}
	if strings.TrimSpace(out.String()) != "Skills are already up to date." {
		t.Errorf("second run output = %q, want up-to-date line", out.String())
	}
}

func TestRunSkillsUpdate_InternalAndPruneAndSymlinkProtection(t *testing.T) {
	disk := &skillsTestFS{
		MockFileSystem: &fsx.MockFileSystem{
			Files: map[string][]byte{
				"/custom/linked-skill/SKILL.md": []byte("local clone"),
			},
		},
		symlinks: map[string]bool{
			filepath.Clean("/custom/linked-skill"): true,
		},
	}

	publicSkills := []fetchedSkill{
		{
			name:  "data-modeling",
			files: []fetchedSkillFile{{relPath: "SKILL.md", content: []byte("v1")}},
		},
		{
			name:  "removed-skill",
			files: []fetchedSkillFile{{relPath: "SKILL.md", content: []byte("old")}},
		},
	}
	internalSkills := []fetchedSkill{
		{
			name:  "maintaining-docs",
			files: []fetchedSkillFile{{relPath: "SKILL.md", content: []byte("internal")}},
		},
		{
			name:  "linked-skill",
			files: []fetchedSkillFile{{relPath: "SKILL.md", content: []byte("remote")}},
		},
		{
			name:  "data-modeling",
			files: []fetchedSkillFile{{relPath: "SKILL.md", content: []byte("shadow")}},
		},
	}

	deps := skillsDeps{
		fsys:    disk,
		homeDir: "/home/dev",
		fetchPublic: func(context.Context) ([]fetchedSkill, error) {
			return publicSkills, nil
		},
		fetchInternal: func(context.Context) ([]fetchedSkill, error) {
			return internalSkills, nil
		},
	}

	out := new(bytes.Buffer)
	if err := runSkillsUpdate(context.Background(), out, deps, skillsUpdateOptions{
		internal: true,
		dir:      "/custom",
		jsonMode: true,
	}); err != nil {
		t.Fatalf("first runSkillsUpdate() error = %v", err)
	}

	var res skillsUpdateResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("invalid JSON result: %v\n%s", err, out.String())
	}
	if res.Internal == nil {
		t.Fatal("expected internal tier result in JSON output")
	}
	if got := string(disk.Files["/custom/linked-skill/SKILL.md"]); got != "local clone" {
		t.Errorf("symlinked skill was overwritten: %q", got)
	}
	if got := string(disk.Files["/custom/data-modeling/SKILL.md"]); got != "v1" {
		t.Errorf("public skill was shadowed by internal skill: %q", got)
	}
	if _, ok := disk.Files["/custom/maintaining-docs/SKILL.md"]; !ok {
		t.Error("internal skill maintaining-docs was not written")
	}

	// Remove removed-skill from public and rerun without --internal: internal stays.
	publicSkills = publicSkills[:1]
	out.Reset()
	if err := runSkillsUpdate(context.Background(), out, deps, skillsUpdateOptions{
		dir: "/custom",
	}); err != nil {
		t.Fatalf("prune runSkillsUpdate() error = %v", err)
	}
	if _, ok := disk.Files["/custom/removed-skill/SKILL.md"]; ok {
		t.Error("stale public skill removed-skill was not pruned")
	}
	if _, ok := disk.Files["/custom/maintaining-docs/SKILL.md"]; !ok {
		t.Error("internal skill was unexpectedly removed when --internal was omitted")
	}
}

func TestRunSkillsUpdate_InternalInaccessibleReturnsClearError(t *testing.T) {
	disk := &skillsTestFS{MockFileSystem: &fsx.MockFileSystem{Files: map[string][]byte{}}}
	deps := skillsDeps{
		fsys:    disk,
		homeDir: "/home/dev",
		fetchPublic: func(context.Context) ([]fetchedSkill, error) {
			return []fetchedSkill{{
				name:  "simple-cli",
				files: []fetchedSkillFile{{relPath: "SKILL.md", content: []byte("public")}},
			}}, nil
		},
		fetchInternal: func(context.Context) ([]fetchedSkill, error) {
			return nil, errInternalRepoAccess
		},
	}

	err := runSkillsUpdate(context.Background(), new(bytes.Buffer), deps, skillsUpdateOptions{
		internal: true,
		dir:      "/target",
	})
	if err == nil || !errors.Is(err, errInternalRepoAccess) {
		t.Fatalf("error = %v, want errInternalRepoAccess", err)
	}
	if _, ok := disk.Files["/target/simple-cli/SKILL.md"]; !ok {
		t.Error("public skills should still be installed when internal repo is inaccessible")
	}
}

func TestExtractSkillsFromFiles_BothMarketplaceFormats(t *testing.T) {
	tests := []struct {
		name      string
		catalog   string
		skillPath string
		wantName  string
	}{
		{
			name:      "claude marketplace string source",
			catalog:   ".claude-plugin/marketplace.json",
			skillPath: "tools/simple-cli/internal/scaffold/templates/agent/skills/data-modeling/SKILL.md",
			wantName:  "data-modeling",
		},
		{
			name:      "codex marketplace object source",
			catalog:   ".agents/plugins/marketplace.json",
			skillPath: "engineering/skills/maintaining-docs/SKILL.md",
			wantName:  "maintaining-docs",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var catalogBody string
			if strings.Contains(tt.catalog, "claude") {
				catalogBody = `{"plugins":[{"name":"platform","source":"./tools/simple-cli/internal/scaffold/templates/agent"}]}`
			} else {
				catalogBody = `{"plugins":[{"name":"engineering","source":{"source":"local","path":"./engineering"}}]}`
			}
			repoFiles := map[string]repoFileEntry{
				tt.catalog:    {content: []byte(catalogBody)},
				tt.skillPath:  {content: []byte("# Skill\n")},
				"ignored.txt": {content: []byte("nope")},
			}
			skills, err := extractSkillsFromFiles(repoFiles)
			if err != nil {
				t.Fatalf("extractSkillsFromFiles() error = %v", err)
			}
			if len(skills) != 1 || skills[0].name != tt.wantName {
				t.Fatalf("skills = %+v, want [%s]", skills, tt.wantName)
			}
		})
	}
}

func TestReadTarFilesAndRepoFilesFromFS(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	entries := []struct {
		name string
		body string
		mode int64
	}{
		{name: "simple-tools-main/.claude-plugin/marketplace.json", body: `{}`, mode: 0644},
		{name: "simple-tools-main/../../escape.txt", body: "bad", mode: 0644},
		{name: "simple-tools-main/scripts/run.sh", body: "#!/bin/sh\n", mode: 0755},
	}
	for _, e := range entries {
		if err := tw.WriteHeader(&tar.Header{Name: e.name, Mode: e.mode, Size: int64(len(e.body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	gr, err := gzip.NewReader(&buf)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = gr.Close() }()

	files, err := readTarFiles(tar.NewReader(gr))
	if err != nil {
		t.Fatalf("readTarFiles() error = %v", err)
	}
	if _, ok := files["escape.txt"]; ok {
		t.Error("path traversal entry escaped as escape.txt")
	}
	if _, ok := files["../../escape.txt"]; ok {
		t.Error("path traversal entry was accepted")
	}
	if !files["scripts/run.sh"].executable {
		t.Error("expected executable bit to be preserved")
	}

	repoMap := fstest.MapFS{
		".git/config":              {Data: []byte("ignore")},
		"engineering/skills/a/SKU": {Data: []byte("ok"), Mode: 0644},
	}
	walked, err := readRepoFilesFromFS(repoMap)
	if err != nil {
		t.Fatalf("readRepoFilesFromFS() error = %v", err)
	}
	if _, ok := walked[".git/config"]; ok {
		t.Error(".git directory should be skipped")
	}
	if _, ok := walked["engineering/skills/a/SKU"]; !ok {
		t.Error("expected regular file to be read")
	}
}

func TestIsSafeRelativeSkillPath(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{path: "data-modeling/SKILL.md", want: true},
		{path: "a/b/c.md", want: true},
		{path: "", want: false},
		{path: "/abs/SKILL.md", want: false},
		{path: "../escape", want: false},
		{path: "a/../b", want: false},
		{path: `a\b`, want: false},
		{path: ".", want: false},
	}
	for _, tt := range tests {
		if got := isSafeRelativeSkillPath(tt.path); got != tt.want {
			t.Errorf("isSafeRelativeSkillPath(%q) = %v, want %v", tt.path, got, tt.want)
		}
	}
}

func TestDownloadGitHubTarball_HTTPStatusMapping(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if got := r.Header.Get("Authorization"); got != "Bearer secret" {
				t.Errorf("Authorization header = %q, want Bearer secret", got)
			}
			w.WriteHeader(status)
		}))
		_, err := downloadGitHubTarball(context.Background(), srv.Client(), srv.URL, "simple-cli/test", "secret")
		srv.Close()
		if !errors.Is(err, errInternalRepoAccess) {
			t.Errorf("status %d: error = %v, want errInternalRepoAccess", status, err)
		}
	}
}
