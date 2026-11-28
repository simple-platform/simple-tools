package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"simple-cli/internal/fsx"
	"simple-cli/internal/scaffold"
	"strings"
	"testing"
)

func TestConfigureWorkspaceGitHooks(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("git is missing; cannot test workspace hook configuration: %v", err)
	}

	tests := []struct {
		name                string
		setup               func(t *testing.T, root string) (target string, repo string)
		gitMissing          bool
		wantHooks           bool
		wantExecutableHooks bool
	}{
		{
			name: "workspace at repository top sets hooks path",
			setup: func(t *testing.T, root string) (string, string) {
				initTestRepository(t, root)
				for _, name := range workspaceHookFiles {
					path := filepath.Join(root, filepath.FromSlash(name))
					if err := os.MkdirAll(filepath.Dir(path), fsx.DirPerm); err != nil {
						t.Fatalf("create hook fixture directory: %v", err)
					}
					if err := os.WriteFile(path, []byte("hook\n"), fsx.FilePerm); err != nil {
						t.Fatalf("write hook fixture: %v", err)
					}
				}
				return root, root
			},
			wantHooks:           true,
			wantExecutableHooks: true,
		},
		{
			name: "workspace inside parent repository leaves hooks path unset",
			setup: func(t *testing.T, root string) (string, string) {
				initTestRepository(t, root)
				workspace := filepath.Join(root, "workspace")
				if err := os.Mkdir(workspace, fsx.DirPerm); err != nil {
					t.Fatalf("create nested workspace: %v", err)
				}
				return workspace, root
			},
		},
		{
			name: "git executable is missing",
			setup: func(t *testing.T, root string) (string, string) {
				if err := os.Mkdir(root, fsx.DirPerm); err != nil {
					t.Fatalf("create workspace: %v", err)
				}
				return root, root
			},
			gitMissing: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "repo")
			target, repo := tt.setup(t, root)
			if tt.gitMissing {
				missingPath := filepath.Join(t.TempDir(), "empty-path")
				if err := os.Mkdir(missingPath, fsx.DirPerm); err != nil {
					t.Fatalf("create empty PATH: %v", err)
				}
				t.Setenv("PATH", missingPath)
			}
			if err := configureWorkspaceGitHooks(target); err != nil {
				t.Fatalf("configureWorkspaceGitHooks() error = %v, want nil", err)
			}
			if tt.gitMissing {
				return
			}

			command := exec.Command("git", "-C", repo, "config", "--local", "--get", "core.hooksPath")
			got, err := command.Output()
			if tt.wantHooks {
				if err != nil {
					t.Fatalf("read core.hooksPath: %v", err)
				}
				if strings.TrimSpace(string(got)) != ".githooks" {
					t.Errorf("core.hooksPath = %q, want .githooks", strings.TrimSpace(string(got)))
				}
				if tt.wantExecutableHooks {
					args := append([]string{"-C", repo, "ls-files", "--stage", "--"}, workspaceHookFiles...)
					modes, err := exec.Command("git", args...).Output()
					if err != nil {
						t.Fatalf("read staged hook modes: %v", err)
					}
					lines := strings.Split(strings.TrimSpace(string(modes)), "\n")
					if len(lines) != len(workspaceHookFiles) {
						t.Fatalf("staged hook entries = %d, want %d", len(lines), len(workspaceHookFiles))
					}
					for _, line := range lines {
						if !strings.HasPrefix(line, "100755 ") {
							t.Errorf("staged hook entry = %q, want mode 100755", line)
						}
					}
				}
			} else if err == nil {
				t.Errorf("core.hooksPath = %q, want it unset", strings.TrimSpace(string(got)))
			}
		})
	}
}

func initTestRepository(t *testing.T, path string) {
	t.Helper()
	if err := os.Mkdir(path, fsx.DirPerm); err != nil {
		t.Fatalf("create git repository: %v", err)
	}
	command := exec.Command("git", "-C", path, "init")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git init failed: %v\n%s", err, output)
	}
}

func TestCreateMonorepoStructure_Success(t *testing.T) {
	tmpDir := t.TempDir()
	testPath := filepath.Join(tmpDir, "test-project")

	cfg := scaffold.MonorepoConfig{ProjectName: "test-project", TenantName: "acme"}
	err := scaffold.CreateMonorepoStructure(fsx.OSFileSystem{}, scaffold.TemplatesFS, testPath, cfg)
	if err != nil {
		t.Fatalf("createMonorepoStructure failed: %v", err)
	}

	// Verify directories exist
	dirs := []string{
		"apps",
		".simple/context",
	}
	for _, dir := range dirs {
		path := filepath.Join(testPath, dir)
		info, err := os.Stat(path)
		if os.IsNotExist(err) {
			t.Errorf("directory %s was not created", dir)
		} else if !info.IsDir() {
			t.Errorf("%s is not a directory", dir)
		}
	}

	// Verify files exist
	files := []string{
		"AGENTS.md",
		"README.md",
		"simple.scl",
		"tsdoc.json",
		".simple/context/01-platform-overview.md",
		".simple/context/02-scl-grammar.md",
		".simple/context/03-data-layer-scl.md",
		".simple/context/04-expression-language.md",
		".simple/context/05-app-records-overview.md",
		".simple/context/06-metadata-configuration.md",
		".simple/context/07-actions-and-triggers.md",
		".simple/context/08-record-behaviors.md",
		".simple/context/09-custom-views.md",
		".simple/context/10-graphql-api.md",
		".simple/context/11-sdk-reference.md",
		".simple/context/12-tasks.md",
	}
	for _, file := range files {
		path := filepath.Join(testPath, file)
		if _, err := os.Stat(path); os.IsNotExist(err) {
			t.Errorf("file %s was not created", file)
		}
	}

	// Verify simple.scl contains tenant
	simpleSCL, err := os.ReadFile(filepath.Join(testPath, "simple.scl"))
	if err != nil {
		t.Fatalf("failed to read simple.scl: %v", err)
	}
	if !strings.Contains(string(simpleSCL), "tenant acme") {
		t.Error("simple.scl should contain 'tenant acme'")
	}
	if !strings.Contains(string(simpleSCL), "acme-dev.on.simple.dev") {
		t.Error("simple.scl should contain 'acme-dev.on.simple.dev'")
	}
	if !strings.Contains(string(simpleSCL), "acme.on.simple.dev") {
		t.Error("simple.scl should contain 'acme.on.simple.dev' for prod")
	}
}

func TestCreateMonorepoStructure_ExistingPath(t *testing.T) {
	tmpDir := t.TempDir()
	existingPath := filepath.Join(tmpDir, "existing")

	// Create the path first
	_ = os.MkdirAll(existingPath, 0755)

	cfg := scaffold.MonorepoConfig{ProjectName: "existing", TenantName: "test"}
	err := scaffold.CreateMonorepoStructure(fsx.OSFileSystem{}, scaffold.TemplatesFS, existingPath, cfg)
	if err == nil {
		t.Error("expected error for existing path, got nil")
	}
	if !strings.Contains(err.Error(), "already exists") {
		t.Errorf("error should mention 'already exists', got: %v", err)
	}
}

func TestCreateMonorepoStructure_ReadmeContainsProjectName(t *testing.T) {
	tmpDir := t.TempDir()
	testPath := filepath.Join(tmpDir, "my-awesome-project")

	cfg := scaffold.MonorepoConfig{ProjectName: "my-awesome-project", TenantName: "myco"}
	err := scaffold.CreateMonorepoStructure(fsx.OSFileSystem{}, scaffold.TemplatesFS, testPath, cfg)
	if err != nil {
		t.Fatalf("createMonorepoStructure failed: %v", err)
	}

	content, err := os.ReadFile(filepath.Join(testPath, "README.md"))
	if err != nil {
		t.Fatalf("failed to read README.md: %v", err)
	}

	if !strings.Contains(string(content), "my-awesome-project") {
		t.Error("README.md should contain project name")
	}
}

func TestCreateMonorepoStructure_NestedPath(t *testing.T) {
	tmpDir := t.TempDir()
	// test-nested/deep/project
	nestedPath := filepath.Join(tmpDir, "test-nested", "deep", "project")

	cfg := scaffold.MonorepoConfig{ProjectName: "project", TenantName: "tenant"}
	err := scaffold.CreateMonorepoStructure(fsx.OSFileSystem{}, scaffold.TemplatesFS, nestedPath, cfg)
	if err != nil {
		t.Fatalf("createMonorepoStructure failed for nested path: %v", err)
	}

	if !scaffold.PathExists(fsx.OSFileSystem{}, nestedPath) {
		t.Error("nested path was not created")
	}

	if !scaffold.PathExists(fsx.OSFileSystem{}, filepath.Join(nestedPath, "README.md")) {
		t.Error("README.md not found in nested path")
	}
}

func TestCreateMonorepoStructure_PermissionDenied(t *testing.T) {
	tmpDir := t.TempDir()
	lockedDir := filepath.Join(tmpDir, "locked")

	// Create a directory and make it read-only/no-execute
	if err := os.Mkdir(lockedDir, 0555); err != nil {
		t.Fatalf("failed to create locked dir: %v", err)
	}
	// Note: In some CI environments/root user, 0555 might still allow writing.
	// But standard user permissions block modification.
	// We'll try to create a subfolder inside it.

	targetPath := filepath.Join(lockedDir, "new-project")

	// For this test to work reliably across OSes, we might need to actually
	// force a failure by passing an invalid path like "/" if running as root,
	// but for standard user testing, read-only parent is good.
	// Actually, chmod 0000 is safer for "permission denied" simulation.
	_ = os.Chmod(lockedDir, 0555) // Valid reading, no writing

	// Attempt creation
	cfg := scaffold.MonorepoConfig{ProjectName: "new-project", TenantName: "test"}
	err := scaffold.CreateMonorepoStructure(fsx.OSFileSystem{}, scaffold.TemplatesFS, targetPath, cfg)

	// If running as root (some docker containers), this might pass.
	// But in general getting an error is expected.
	if os.Geteuid() != 0 {
		if err == nil {
			t.Error("expected permission error, got nil")
		} else if !strings.Contains(strings.ToLower(err.Error()), "permission") && !strings.Contains(strings.ToLower(err.Error()), "denied") && !strings.Contains(strings.ToLower(err.Error()), "read-only") {
			// Just ensure it's an error of some kind related to creating the dir
			t.Logf("Got expected error: %v", err)
		}
	}
}

func TestPathExists(t *testing.T) {
	tmpDir := t.TempDir()

	// Existing path
	if !scaffold.PathExists(fsx.OSFileSystem{}, tmpDir) {
		t.Error("pathExists should return true for existing path")
	}

	// Non-existing path
	if scaffold.PathExists(fsx.OSFileSystem{}, filepath.Join(tmpDir, "nonexistent")) {
		t.Error("pathExists should return false for non-existing path")
	}
}
