package cli

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"simple-cli/internal/agents"
	"simple-cli/internal/build"
	"simple-cli/internal/config"
	"simple-cli/internal/deploy"
	"simple-cli/internal/fsx"

	"github.com/gorilla/websocket"
)

func TestRunDeploy(t *testing.T) {
	originalBuild := deployAppBuild
	deployAppBuild = func(context.Context, fsx.FileSystem, string, io.Writer, string) error { return nil }
	defer func() { deployAppBuild = originalBuild }()

	// Save original flag values
	origEnv := deployEnv
	origBump := deployBump
	origDryRun := deployDryRun
	origProgress := deployProgress
	defer func() {
		deployEnv = origEnv
		deployBump = origBump
		deployDryRun = origDryRun
		deployProgress = origProgress
	}()

	tests := []struct {
		name        string
		args        []string
		env         string
		bump        string
		dryRun      bool
		progress    string
		setupDir    func(t *testing.T, dir string)
		wantErr     bool
		errContains string
	}{
		{
			name:        "missing env flag",
			args:        []string{"apps/myapp"},
			env:         "", // Missing --env
			wantErr:     true,
			errContains: "--env flag is required",
		},
		{
			name:        "invalid --progress, checked before the app path",
			args:        []string{"apps/nonexistent"},
			env:         "dev",
			progress:    "fancy",
			wantErr:     true,
			errContains: `invalid --progress value "fancy" (want auto, tty or plain)`,
		},
		{
			name:        "app not found",
			args:        []string{"apps/nonexistent"},
			env:         "dev",
			wantErr:     true,
			errContains: "not found",
		},
		{
			name: "missing simple.scl",
			args: []string{"apps/myapp"},
			env:  "dev",
			bump: "patch",
			setupDir: func(t *testing.T, dir string) {
				// Create app directory but no simple.scl
				appDir := filepath.Join(dir, "apps", "myapp")
				_ = os.MkdirAll(appDir, 0755)
				_ = os.WriteFile(filepath.Join(appDir, "app.scl"), []byte("id test\nversion 1.0.0"), 0644)
			},
			wantErr:     true,
			errContains: "simple.scl", // Now fails at simple.scl loading since scl-parser is available
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Setup directory
			tmpDir := t.TempDir()
			oldWd, _ := os.Getwd()
			_ = os.Chdir(tmpDir)
			defer func() { _ = os.Chdir(oldWd) }()

			// Set flags
			deployEnv = tt.env
			deployBump = tt.bump
			deployDryRun = tt.dryRun
			deployProgress = tt.progress
			if deployProgress == "" {
				deployProgress = "auto"
			}

			// Run setup if provided
			if tt.setupDir != nil {
				tt.setupDir(t, tmpDir)
			}

			err := runDeploy(context.Background(), fsx.OSFileSystem{}, &bytes.Buffer{}, &bytes.Buffer{}, tt.args)

			if tt.wantErr {
				if err == nil {
					t.Errorf("runDeploy() expected error, got nil")
					return
				}
				if tt.errContains != "" && !strings.Contains(err.Error(), tt.errContains) {
					t.Errorf("runDeploy() error = %v, want containing %q", err, tt.errContains)
				}
				return
			}

			if err != nil {
				t.Errorf("runDeploy() unexpected error = %v", err)
			}
		})
	}
}

func TestRunDeployWithPassesProgressSettingToBuild(t *testing.T) {
	for _, tt := range []struct {
		name    string
		setting string
	}{
		{name: "plain", setting: "plain"},
		{name: "tty", setting: "tty"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			deps := defaultDeployDeps()
			var got string
			deps.buildApp = func(_ context.Context, _ string, _ io.Writer, setting string) error {
				got = setting
				return errors.New("stop after build")
			}
			err := runDeployWith(context.Background(), &bytes.Buffer{}, deps, deployOptions{
				appPath: "apps/com.acme.demo", env: "dev", mode: progressPlain, progressSetting: tt.setting,
			})
			if err == nil || !strings.Contains(err.Error(), "stop after build") {
				t.Fatalf("runDeployWith() error = %v, want mocked build stop", err)
			}
			if got != tt.setting {
				t.Errorf("build progress setting = %q, want %q", got, tt.setting)
			}
		})
	}
}

func TestPrepareDeployBuildOutputs(t *testing.T) {
	tests := []struct {
		name         string
		makeAction   bool
		staleAction  bool
		staleSpace   bool
		rebuiltSpace bool
		neverBuilt   bool
		wantErr      string
	}{
		// A first deploy: nothing was built yet, so there is no old output to
		// remove. A missing file or dist folder must not fail the deploy.
		{name: "first deploy of an action and a space never built", neverBuilt: true},
		{name: "remove browser artifact from rebuilt server action", makeAction: true},
		{name: "remove old files from rebuilt space", rebuiltSpace: true},
		{name: "refuse old space output when package manifest is missing", staleSpace: true, wantErr: `space "legacy"`},
		{name: "refuse artifacts for an action the build skips", staleAction: true, wantErr: `action "legacy"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := filepath.Join(t.TempDir(), "apps", "com.acme.demo")
			action := filepath.Join(app, "actions", "lookup")
			if tt.makeAction {
				if err := os.MkdirAll(filepath.Join(action, "build"), 0755); err != nil {
					t.Fatal(err)
				}
				for path, data := range map[string]string{
					filepath.Join(action, "action.scl"):                  "action lookup\n",
					filepath.Join(action, "package.json"):                `{"name":"lookup"}`,
					filepath.Join(action, "action.json"):                 "old metadata",
					filepath.Join(action, "build", "release.wasm"):       "server",
					filepath.Join(action, "build", "release.async.wasm"): "old browser",
				} {
					if err := os.WriteFile(path, []byte(data), 0644); err != nil {
						t.Fatal(err)
					}
				}
			}
			if tt.staleAction {
				path := filepath.Join(app, "actions", "legacy", "build", "release.wasm")
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("stale"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			if tt.staleSpace {
				path := filepath.Join(app, "spaces", "legacy", "dist", "index.html")
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("stale"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			if tt.neverBuilt {
				space := filepath.Join(app, "spaces", "portal")
				for _, dir := range []string{action, space} {
					if err := os.MkdirAll(dir, 0755); err != nil {
						t.Fatal(err)
					}
				}
				for path, data := range map[string]string{
					filepath.Join(action, "action.scl"):   "action lookup\n",
					filepath.Join(action, "package.json"): `{"name":"lookup"}`,
					filepath.Join(space, "package.json"):  `{"name":"portal"}`,
					filepath.Join(space, "index.html"):    "<html></html>",
				} {
					if err := os.WriteFile(path, []byte(data), 0644); err != nil {
						t.Fatal(err)
					}
				}
			}
			var oldSpaceOutput string
			if tt.rebuiltSpace {
				space := filepath.Join(app, "spaces", "portal")
				oldSpaceOutput = filepath.Join(space, "dist", "nested", "index.html")
				if err := os.MkdirAll(filepath.Dir(oldSpaceOutput), 0755); err != nil {
					t.Fatal(err)
				}
				for path, data := range map[string]string{
					filepath.Join(space, "package.json"): `{"name":"portal"}`,
					filepath.Join(space, "index.html"):   "<html></html>",
					oldSpaceOutput:                       "old space output",
				} {
					if err := os.WriteFile(path, []byte(data), 0644); err != nil {
						t.Fatal(err)
					}
				}
			}

			fsys := &trackingDeployFileSystem{}
			err := prepareDeployBuildOutputs(fsys, app)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("prepareDeployBuildOutputs() error = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("prepareDeployBuildOutputs() error = %v", err)
			}
			if tt.neverBuilt && !slices.Contains(fsys.removed, filepath.Join(action, "build", "release.async.wasm")) {
				t.Errorf("filesystem Remove calls = %v, want the missing old outputs removed without an error", fsys.removed)
			}
			if tt.rebuiltSpace {
				if _, statErr := os.Stat(oldSpaceOutput); !errors.Is(statErr, os.ErrNotExist) {
					t.Errorf("old space output %s still exists, stat error = %v", oldSpaceOutput, statErr)
				}
				if !slices.Contains(fsys.readDirs, filepath.Dir(oldSpaceOutput)) {
					t.Errorf("filesystem ReadDir calls = %v, want nested dist reads", fsys.readDirs)
				}
				if !slices.Contains(fsys.removed, oldSpaceOutput) {
					t.Errorf("filesystem Remove calls = %v, want %s", fsys.removed, oldSpaceOutput)
				}
			}
			if tt.makeAction {
				for _, oldOutput := range []string{
					filepath.Join(action, "build", "release.wasm"),
					filepath.Join(action, "build", "release.async.wasm"),
				} {
					if _, statErr := os.Stat(oldOutput); !errors.Is(statErr, os.ErrNotExist) {
						t.Errorf("old output %s still exists, stat error = %v", oldOutput, statErr)
					}
				}
				// action.json stays: the build rewrites it, and a repository may track it.
				if metadata, readErr := os.ReadFile(filepath.Join(action, "action.json")); readErr != nil || string(metadata) != "old metadata" {
					t.Errorf("action.json = %q, %v; want it left in place for the build to rewrite", metadata, readErr)
				}
				if err := os.WriteFile(filepath.Join(action, "action.json"), []byte("new metadata"), 0644); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(action, "build", "release.wasm"), []byte("new server"), 0644); err != nil {
					t.Fatal(err)
				}
				files, err := deploy.NewFileCollector().CollectFiles(app)
				if err != nil {
					t.Fatalf("CollectFiles() error = %v", err)
				}
				if _, ok := files[filepath.Join("actions", "lookup", "build", "release.async.wasm")]; ok {
					t.Error("collector included the stale browser artifact")
				}
				for _, current := range []string{
					filepath.Join("actions", "lookup", "action.json"),
					filepath.Join("actions", "lookup", "build", "release.wasm"),
				} {
					if _, ok := files[current]; !ok {
						t.Errorf("collector omitted build output %s", current)
					}
				}
			}
		})
	}
}

type trackingDeployFileSystem struct {
	fsx.OSFileSystem
	readDirs []string
	removed  []string
}

func (f *trackingDeployFileSystem) ReadDir(name string) ([]os.DirEntry, error) {
	f.readDirs = append(f.readDirs, filepath.Clean(name))
	return f.OSFileSystem.ReadDir(name)
}

func (f *trackingDeployFileSystem) Remove(name string) error {
	f.removed = append(f.removed, filepath.Clean(name))
	return f.OSFileSystem.Remove(name)
}

func TestRunDeployWithAgentProblemsStopsBeforeCollecting(t *testing.T) {
	originalCheck := checkBuildAgents
	defer func() { checkBuildAgents = originalCheck }()
	problem := agents.Problem{File: "apps/com.acme.shop/records/71_agents.scl", Line: 8, Rule: "replace the remaining guidance."}
	tests := []struct {
		name   string
		dryRun bool
	}{
		{name: "deploy", dryRun: false},
		{name: "dry run", dryRun: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				checkCalls := 0
				checkBuildAgents = func(_ fsx.FileSystem, _, appID string) ([]agents.Problem, error) {
					checkCalls++
					if appID != "com.acme.shop" {
						t.Errorf("checked app = %q, want com.acme.shop", appID)
					}
					return []agents.Problem{problem}, nil
				}
				f := newDeployFixture()
				f.versioner.id = "com.acme.shop"
				collected := false
				f.collect = func(func(int, int)) (map[string]deploy.FileInfo, error) {
					collected = true
					return smallApp, nil
				}
				fsys := &fsx.MockFileSystem{Files: map[string][]byte{"apps/com.acme.shop/records": nil}}
				opts := deployOptions{appPath: "apps/com.acme.shop", env: "dev", dryRun: tt.dryRun, mode: progressPlain, fsys: fsys}
				var out bytes.Buffer
				err := runDeployWith(context.Background(), &out, f.deps(), opts)
				if err == nil || !strings.Contains(err.Error(), "1 app problem remains") {
					t.Fatalf("runDeployWith() error = %v, want agent check failure", err)
				}
				if checkCalls != 1 {
					t.Errorf("agent checker calls = %d, want 1", checkCalls)
				}
				if collected || f.versioner.bumped() != 0 {
					t.Errorf("collected = %v, version bumps = %d; want neither", collected, f.versioner.bumped())
				}
				for _, want := range []string{
					"com.acme.shop: 1 thing left:",
					"apps/com.acme.shop/records/71_agents.scl:8: replace the remaining guidance.",
					"Nothing was uploaded.",
				} {
					if !strings.Contains(out.String(), want) {
						t.Errorf("output missing %q:\n%s", want, out.String())
					}
				}
			})
		})
	}
}

func TestRunDeployWithTwoAgentProblemsStopsBeforeCollecting(t *testing.T) {
	originalCheck := checkBuildAgents
	defer func() { checkBuildAgents = originalCheck }()
	problems := []agents.Problem{
		{File: "apps/com.acme.shop/records/71_agents.scl", Line: 8, Rule: "replace the remaining guidance."},
		{File: "apps/com.acme.shop/records/72_agent_links.scl", Line: 12, Rule: "repair the broken link."},
	}
	checkBuildAgents = func(_ fsx.FileSystem, _, appID string) ([]agents.Problem, error) {
		if appID != "com.acme.shop" {
			t.Errorf("checked app = %q, want com.acme.shop", appID)
		}
		return problems, nil
	}
	synctest.Test(t, func(t *testing.T) {
		fixture := newDeployFixture()
		fixture.versioner.id = "com.acme.shop"
		collected := false
		fixture.collect = func(func(int, int)) (map[string]deploy.FileInfo, error) {
			collected = true
			return smallApp, nil
		}
		opts := deployOptions{appPath: "apps/com.acme.shop", env: "dev", dryRun: true, mode: progressPlain,
			fsys: &fsx.MockFileSystem{Files: map[string][]byte{"apps/com.acme.shop/records": nil}}}
		var out bytes.Buffer
		err := runDeployWith(context.Background(), &out, fixture.deps(), opts)
		if err == nil || !strings.Contains(err.Error(), "2 app problems remain") {
			t.Fatalf("runDeployWith() error = %v, want two app problems", err)
		}
		if collected || fixture.versioner.bumped() != 0 {
			t.Errorf("collected = %v, version bumps = %d; want neither", collected, fixture.versioner.bumped())
		}
		for _, want := range []string{
			"com.acme.shop: 2 things left:",
			"apps/com.acme.shop/records/71_agents.scl:8: replace the remaining guidance.",
			"apps/com.acme.shop/records/72_agent_links.scl:12: repair the broken link.",
			"Nothing was uploaded.",
		} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("output missing %q:\n%s", want, out.String())
			}
		}
	})
}

func TestRunDeployWithNoAgentProblemsKeepsOutput(t *testing.T) {
	originalCheck := checkBuildAgents
	defer func() { checkBuildAgents = originalCheck }()
	checkCalls := 0
	checkBuildAgents = func(_ fsx.FileSystem, _, _ string) ([]agents.Problem, error) {
		checkCalls++
		return nil, nil
	}
	var outputs [2]string
	for i, withCheck := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			f := newDeployFixture()
			f.versioner.id = "com.acme.shop"
			f.files = smallApp
			opts := deployOptions{appPath: "apps/com.acme.shop", env: "dev", dryRun: true, mode: progressPlain}
			if withCheck {
				opts.fsys = &fsx.MockFileSystem{Files: map[string][]byte{"apps/com.acme.shop/records": nil}}
			}
			var out bytes.Buffer
			if err := runDeployWith(context.Background(), &out, f.deps(), opts); err != nil {
				t.Fatal(err)
			}
			outputs[i] = out.String()
		})
	}
	if checkCalls != 1 {
		t.Errorf("agent checker calls = %d, want 1", checkCalls)
	}
	if outputs[0] != outputs[1] {
		t.Errorf("deploy output changed with an empty agent check:\n%s\nwant:\n%s", outputs[1], outputs[0])
	}
}

func TestRunDeployWithBuildFirst(t *testing.T) {
	tests := []struct {
		name        string
		dryRun      bool
		json        bool
		buildErr    error
		wantErr     string
		wantEvents  []string
		wantBuild   int
		wantJSONOut bool
	}{
		{
			name:       "builds before collection and server access",
			wantEvents: []string{"build", "collect", "network"},
			wantBuild:  1,
		},
		{
			name:       "a failed build stops before collection and server access",
			buildErr:   errors.New("TypeScript compile error"),
			wantErr:    "TypeScript compile error",
			wantEvents: []string{"build"},
			wantBuild:  1,
		},
		{
			name:       "dry run builds before collection",
			dryRun:     true,
			wantEvents: []string{"build", "collect"},
			wantBuild:  1,
		},
		{
			name:        "json dry run keeps one valid JSON document",
			dryRun:      true,
			json:        true,
			wantEvents:  []string{"build", "collect"},
			wantBuild:   1,
			wantJSONOut: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newDeployFixture()
				f.versioner.id = "com.acme.shop"
				var events []string
				buildCalls := 0
				deps := f.deps()
				deps.buildApp = func(_ context.Context, appPath string, _ io.Writer, _ string) error {
					buildCalls++
					if appPath != "apps/com.acme.shop" {
						t.Errorf("build app path = %q, want apps/com.acme.shop", appPath)
					}
					if f.auth.calls != 0 || len(f.dials) != 0 {
						t.Errorf("build started after network access: auth calls = %d, dials = %v", f.auth.calls, f.dials)
					}
					events = append(events, "build")
					return tt.buildErr
				}
				f.collect = func(func(int, int)) (map[string]deploy.FileInfo, error) {
					events = append(events, "collect")
					return smallApp, nil
				}
				f.dial = func(int) (devopsClient, error) {
					events = append(events, "network")
					return f.client, nil
				}
				mode := progressPlain
				if tt.json {
					mode = progressNone
				}
				opts := deployOptions{
					appPath: "apps/com.acme.shop", env: "dev", dryRun: tt.dryRun,
					json: tt.json, mode: mode,
				}
				var out bytes.Buffer
				err := runDeployWith(context.Background(), &out, deps, opts)
				if tt.wantErr != "" {
					if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
						t.Fatalf("runDeployWith() error = %v, want containing %q", err, tt.wantErr)
					}
				} else if err != nil {
					t.Fatalf("runDeployWith() error = %v", err)
				}
				if buildCalls != tt.wantBuild {
					t.Errorf("build calls = %d, want %d", buildCalls, tt.wantBuild)
				}
				if !reflect.DeepEqual(events, tt.wantEvents) {
					t.Errorf("events = %v, want %v", events, tt.wantEvents)
				}
				if tt.wantErr != "" && (f.auth.calls != 0 || len(f.dials) != 0 || slices.Contains(events, "collect")) {
					t.Errorf("failed build continued: auth calls = %d, dials = %v, events = %v", f.auth.calls, f.dials, events)
				}
				if tt.wantJSONOut {
					var got map[string]any
					if err := json.Unmarshal(out.Bytes(), &got); err != nil {
						t.Fatalf("deploy output is not valid JSON: %v\n%s", err, out.String())
					}
					if got["dry_run"] != true {
						t.Errorf("JSON output = %v, want dry_run true", got)
					}
				}
			})
		})
	}
}

func TestRunDeployWithJSONBuildFailureKeepsBuildReport(t *testing.T) {
	tests := []struct {
		name      string
		buildJSON string
		buildErr  string
	}{
		{name: "compiler error", buildJSON: `{"status":"failed","errors":{"lookup":"compiler failed"}}`, buildErr: "1 action(s) failed to build"},
		{name: "agent finding", buildJSON: `{"status":"failed","agent_problems":[{"file":"records/agents.scl","line":4,"rule":"fix guidance"}]}`, buildErr: "build failed because of 1 app problem"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newDeployFixture()
			deps := f.deps()
			deps.buildApp = func(_ context.Context, _ string, buildJSON io.Writer, _ string) error {
				_, _ = io.WriteString(buildJSON, tt.buildJSON)
				return errors.New(tt.buildErr)
			}
			var out bytes.Buffer
			opts := deployOptions{appPath: "apps/com.acme.shop", env: "dev", json: true, mode: progressNone}
			err := runDeployWith(context.Background(), &out, deps, opts)
			if err == nil || !strings.Contains(err.Error(), tt.buildErr) {
				t.Fatalf("runDeployWith() error = %v, want %q", err, tt.buildErr)
			}
			var got map[string]any
			if err := json.Unmarshal(out.Bytes(), &got); err != nil {
				t.Fatalf("deploy stdout is not one JSON document containing the build report: %v\n%s", err, out.String())
			}
			if got["status"] != "error" || got["build"] == nil {
				t.Fatalf("deploy JSON = %#v, want error status and nested build report %s", got, tt.buildJSON)
			}
			buildDocument, ok := got["build"].(map[string]any)
			if !ok || buildDocument["errors"] == nil && buildDocument["agent_problems"] == nil {
				t.Fatalf("nested build JSON = %#v, want compiler errors or agent findings", got["build"])
			}
		})
	}
}

func TestRunDeployWithRealBuildJSONFailureIncludesCompilerDetails(t *testing.T) {
	oldJSON := jsonOutput
	oldMetadataPackages, oldTools := ensureMetadataPackages, ensureBuildTools
	oldDetect, oldEnvironment := build.DetectActionLanguageFunc, build.ParseExecutionEnvironmentFunc
	oldMetadata, oldBundle, oldDependencies := build.ExtractMetadataFunc, build.BundleJSFunc, build.EnsureDependenciesFunc
	t.Cleanup(func() {
		jsonOutput = oldJSON
		ensureMetadataPackages, ensureBuildTools = oldMetadataPackages, oldTools
		build.DetectActionLanguageFunc, build.ParseExecutionEnvironmentFunc = oldDetect, oldEnvironment
		build.ExtractMetadataFunc, build.BundleJSFunc, build.EnsureDependenciesFunc = oldMetadata, oldBundle, oldDependencies
	})
	jsonOutput = true
	ensureMetadataPackages = func() error { return nil }
	ensureBuildTools = func(*build.BuildManager, build.ProgressReporter) error { return nil }
	build.DetectActionLanguageFunc = func(string) (build.ActionLanguage, error) { return build.LanguageTypeScript, nil }
	build.ParseExecutionEnvironmentFunc = func(string, string) (string, error) { return "server", nil }
	build.ExtractMetadataFunc = func(fsx.FileSystem, string) (string, error) { return "", nil }
	build.EnsureDependenciesFunc = func(string) error { return nil }
	build.BundleJSFunc = func(string, string, string, bool, map[string]string) error {
		return errors.New("mock compiler failure")
	}

	root := t.TempDir()
	app := filepath.Join(root, "apps", "com.acme.shop")
	action := filepath.Join(app, "actions", "lookup")
	if err := os.MkdirAll(filepath.Join(action, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	for path, contents := range map[string]string{
		filepath.Join(action, "action.scl"):        "action lookup\n",
		filepath.Join(action, "src", "index.ts"):   "export const run = () => 1\n",
		filepath.Join(action, "package.json"):      `{"name":"lookup"}`,
		filepath.Join(action, "package-lock.json"): "{}\n",
	} {
		if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(root)

	f := newDeployFixture()
	deps := f.deps()
	deps.buildApp = func(ctx context.Context, appPath string, buildJSON io.Writer, progressSetting string) error {
		return runBuildForDeploy(ctx, fsx.OSFileSystem{}, appPath, buildJSON, progressSetting)
	}
	var out bytes.Buffer
	err := runDeployWith(context.Background(), &out, deps, deployOptions{
		appPath: "apps/com.acme.shop", env: "dev", json: true, mode: progressNone,
	})
	if err == nil || !strings.Contains(err.Error(), "1 action(s) failed to build") {
		t.Fatalf("deploy error = %v, want failing build", err)
	}
	var got struct {
		Status string `json:"status"`
		Build  struct {
			Status string            `json:"status"`
			Errors map[string]string `json:"errors"`
		} `json:"build"`
	}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("deploy stdout is not one JSON document: %v\n%s", err, out.String())
	}
	if got.Status != "error" || got.Build.Status != "failed" || !strings.Contains(got.Build.Errors["lookup"], "mock compiler failure") {
		t.Errorf("deploy failure report = %+v, want nested compiler failure", got)
	}
}

func TestDeployAllowsUnrelatedUnparseableRecordsWithoutAgentsAndKeepsMarkerCheck(t *testing.T) {
	oldCheck := checkBuildAgents
	defer func() { checkBuildAgents = oldCheck }()
	checkBuildAgents = agents.Check
	tests := []struct {
		name    string
		marker  bool
		wantErr string
	}{
		{name: "unrelated malformed record deploys"},
		{name: "action marker still blocks deploy", marker: true, wantErr: "1 app problem remains"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newDeployFixture()
				f.versioner.id = "com.acme.crm"
				fsys := newAgentCheckFS(tt.marker)
				opts := deployOptions{appPath: "apps/com.acme.crm", env: "dev", dryRun: true, mode: progressPlain, fsys: fsys}
				var out bytes.Buffer
				err := runDeployWith(context.Background(), &out, f.deps(), opts)
				if (err != nil) != (tt.wantErr != "") || err != nil && !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("runDeployWith() error = %v, want containing %q", err, tt.wantErr)
				}
				if tt.marker && !strings.Contains(out.String(), "apps/com.acme.crm/actions/prepare/src/index.ts:1") {
					t.Errorf("deploy output omitted the action marker location: %s", out.String())
				}
			})
		})
	}
}

func TestDeployDryRunRefusesRecordFileNamesThePlatformCannotLoad(t *testing.T) {
	oldCheck := checkBuildAgents
	defer func() { checkBuildAgents = oldCheck }()
	checkBuildAgents = agents.Check
	synctest.Test(t, func(t *testing.T) {
		f := newDeployFixture()
		f.versioner.id = "com.acme.crm"
		collected := false
		f.collect = func(func(int, int)) (map[string]deploy.FileInfo, error) {
			collected = true
			return smallApp, nil
		}
		fsys := newAgentCheckFS(false)
		fsys.Files["apps/com.acme.crm/records/sales/r20_triggers.scl"] = []byte("not valid SCL\n")
		opts := deployOptions{appPath: "apps/com.acme.crm", env: "dev", dryRun: true, mode: progressPlain, fsys: fsys}
		var out bytes.Buffer
		err := runDeployWith(context.Background(), &out, f.deps(), opts)
		if err == nil || !strings.Contains(err.Error(), "1 app problem remains") {
			t.Fatalf("runDeployWith() error = %v, want the record name problem", err)
		}
		if collected || f.versioner.bumped() != 0 {
			t.Errorf("collected = %v, version bumps = %d; want neither", collected, f.versioner.bumped())
		}
		if !strings.Contains(out.String(), "apps/com.acme.crm/records/sales/r20_triggers.scl") {
			t.Errorf("deploy output does not name the record file: %s", out.String())
		}
	})
}

func TestRunDeployChecksTheSuppliedAppFolder(t *testing.T) {
	originalCanonical, originalAt := checkBuildAgents, checkBuildAgentsAt
	defer func() { checkBuildAgents, checkBuildAgentsAt = originalCanonical, originalAt }()
	checkBuildAgents = func(fsx.FileSystem, string, string) ([]agents.Problem, error) {
		return nil, errors.New("deploy checked the app-ID-derived folder")
	}
	problem := agents.Problem{File: "apps/deployed-copy/records/71_agents.scl", Line: 4, Rule: "finish the guidance"}
	checkCalls := 0
	var checkedFolder string
	checkBuildAgentsAt = func(_ fsx.FileSystem, _, appID, appDir string) ([]agents.Problem, error) {
		checkCalls++
		if appID != "com.acme.shop" {
			t.Errorf("checked app ID = %q, want parsed ID", appID)
		}
		checkedFolder = appDir
		return []agents.Problem{problem}, nil
	}
	synctest.Test(t, func(t *testing.T) {
		fixture := newDeployFixture()
		fixture.versioner.id = "com.acme.shop"
		collected := false
		fixture.collect = func(func(int, int)) (map[string]deploy.FileInfo, error) {
			collected = true
			return smallApp, nil
		}
		opts := deployOptions{appPath: "apps/deployed-copy", env: "dev", dryRun: true, mode: progressPlain,
			fsys: &fsx.MockFileSystem{Files: map[string][]byte{"apps/deployed-copy": nil}}}
		var out bytes.Buffer
		err := runDeployWith(context.Background(), &out, fixture.deps(), opts)
		if err == nil || !strings.Contains(err.Error(), "1 app problem remains") {
			t.Fatalf("runDeployWith() error = %v, want agent check failure", err)
		}
		if collected {
			t.Error("deploy collected files before the agent check passed")
		}
	})
	wantFolder := "apps/deployed-copy"
	if checkCalls != 1 || checkedFolder != wantFolder {
		t.Errorf("checked folder = %q in %d checks, want %q once", checkedFolder, checkCalls, wantFolder)
	}
}

func TestDeployAgentProblemsUseJSONOutput(t *testing.T) {
	problem := agents.Problem{File: "apps/com.acme.shop/records/71_agents.scl", Line: 8, Rule: "replace the remaining guidance"}
	d := &deployRun{opts: deployOptions{json: true}, facts: &deployFacts{}, agentProblems: []agents.Problem{problem}}
	d.facts.set(func(facts *deployFactsSnapshot) { facts.appID = "com.acme.shop" })
	var out bytes.Buffer
	err := d.reportFailure(&out, stepRunResult{err: errors.New("deploy stopped because 1 app problem remains")})
	if err == nil || !strings.Contains(err.Error(), "1 app problem remains") {
		t.Fatalf("reportFailure() error = %v, want the original deploy error", err)
	}
	var result struct {
		Status        string             `json:"status"`
		AppID         string             `json:"app_id"`
		AgentProblems []agentProblemJSON `json:"agent_problems"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatalf("agent problem output is not JSON: %v: %s", err, out.String())
	}
	if result.Status != "failed" || result.AppID != "com.acme.shop" || len(result.AgentProblems) != 1 || result.AgentProblems[0].File != problem.File || result.AgentProblems[0].Line != problem.Line {
		t.Fatalf("JSON result = %#v, want the build agent_problems shape", result)
	}
	if strings.Contains(out.String(), "Nothing was uploaded") || strings.Contains(out.String(), "still") {
		t.Errorf("JSON output included plain text: %s", out.String())
	}
}

func TestRunDeploy_AuthRetry(t *testing.T) {
	originalBuild := deployAppBuild
	deployAppBuild = func(context.Context, fsx.FileSystem, string, io.Writer, string) error { return nil }
	defer func() { deployAppBuild = originalBuild }()

	// Temporarily bypass cryptographic verification since we are returning mock JWTs
	origVerify := deploy.VerifyEd25519
	deploy.VerifyEd25519 = func(pub, msg, sig []byte) bool { return true }
	defer func() { deploy.VerifyEd25519 = origVerify }()

	// Enforce clean baseline defaults (include deployNoInstall so a preceding test can't silently skip the install phase)
	origEnv, origBump, origDryRun, origNoInstall := deployEnv, deployBump, deployDryRun, deployNoInstall
	defer func() {
		deployEnv, deployBump, deployDryRun, deployNoInstall = origEnv, origBump, origDryRun, origNoInstall
	}()
	deployNoInstall = false // ensure install phase runs

	// Bypass HTTPS TLS checking for local mock
	if t, ok := http.DefaultTransport.(*http.Transport); ok {
		oldTLS := t.TLSClientConfig
		t.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
		defer func() { t.TLSClientConfig = oldTLS }()
	}

	oldWSDialerTLS := websocket.DefaultDialer.TLSClientConfig
	websocket.DefaultDialer.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	defer func() { websocket.DefaultDialer.TLSClientConfig = oldWSDialerTLS }()

	var authAttempts int
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "login") || strings.Contains(r.URL.Path, "enroll") {
			w.Header().Set("Content-Type", "application/json")
			// Return a mock JWT signed natively mapping back directly against our fake JWKS.
			// header: {"alg":"EdDSA","kid":"test-key"} -> eyJhbGciOiJFZERTQSIsImtpZCI6InRlc3Qta2V5In0
			_, _ = w.Write([]byte(`{"access_token": "eyJhbGciOiJFZERTQSIsImtpZCI6InRlc3Qta2V5In0.e30.ZmFrZQ"}`))
			return
		}
		if strings.Contains(r.URL.Path, ".well-known/jwks.json") {
			w.Header().Set("Content-Type", "application/json")
			// 32-byte public key padding mapping explicitly correctly
			_, _ = w.Write([]byte(`{"keys":[{"kty":"OKP","crv":"Ed25519","kid":"test-key","x":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}]}`))
			return
		}
		if strings.Contains(r.URL.Path, "/websocket") {
			authAttempts++
			if authAttempts == 1 {
				// Eject immediately returning 401 Unauthorized mapping an AuthFailedError
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			// Connection 2 - accept upgrade mapping standard Deploy channels natively.
			upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}
			conn, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer func() { _ = conn.Close() }()
			for {
				msgType, data, err := conn.ReadMessage()
				if err != nil {
					return
				}
				if msgType == websocket.TextMessage {
					var msg []interface{}
					if err := json.Unmarshal(data, &msg); err == nil && len(msg) == 5 {
						ref := msg[1]
						topic := msg[2]
						event, _ := msg[3].(string)
						switch event {
						case "phx_join":
							reply, _ := json.Marshal([]interface{}{msg[0], ref, topic, "phx_reply", map[string]interface{}{"status": "ok", "response": map[string]interface{}{}}})
							_ = conn.WriteMessage(websocket.TextMessage, reply)
						case "manifest":
							reply, _ := json.Marshal([]interface{}{msg[0], ref, topic, "phx_reply", map[string]interface{}{"status": "ok", "response": map[string]interface{}{"need_files": []string{}}}})
							_ = conn.WriteMessage(websocket.TextMessage, reply)
						case "deploy":
							reply, _ := json.Marshal([]interface{}{msg[0], ref, topic, "phx_reply", map[string]interface{}{"status": "ok", "response": map[string]interface{}{"version": "1.0.0", "file_count": 0}}})
							_ = conn.WriteMessage(websocket.TextMessage, reply)
						case "install":
							reply, _ := json.Marshal([]interface{}{msg[0], ref, topic, "phx_reply", map[string]interface{}{"status": "ok", "response": map[string]interface{}{"version": "1.0.0"}}})
							_ = conn.WriteMessage(websocket.TextMessage, reply)
							return
						}
					}
				}
			}
		}
	}))
	defer server.Close()

	port := strings.Split(server.URL, ":")[2]

	tmpDir := t.TempDir()
	appDir := filepath.Join(tmpDir, "apps", "myapp")
	_ = os.MkdirAll(appDir, 0755)

	sclContent := fmt.Sprintf("tenant \"test\"\nenv \"dev\" {\n\tendpoint \"localhost:%s\"\n\tapi_key \"si_testkey12345ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789XX\"\n}\n", port)
	_ = os.WriteFile(filepath.Join(tmpDir, "simple.scl"), []byte(sclContent), 0644)
	_ = os.WriteFile(filepath.Join(appDir, "app.scl"), []byte("id \"myapp\"\nversion \"1.0.0\""), 0644)

	oldWd, _ := os.Getwd()
	_ = os.Chdir(tmpDir)
	defer func() { _ = os.Chdir(oldWd) }()

	deployEnv = "dev"
	deployBump = "patch"
	deployDryRun = false

	var out bytes.Buffer
	if err := runDeploy(context.Background(), fsx.OSFileSystem{}, &out, &bytes.Buffer{}, []string{"apps/myapp"}); err != nil {
		t.Fatalf("runDeploy failed unexpectedly: %v", err)
	}
	if authAttempts < 2 {
		t.Errorf("expected at least 2 auth attempts (retry on 401), got %d", authAttempts)
	}
	if !strings.Contains(out.String(), "✅ Deployed myapp@1.0.0 (Installed) in ") {
		t.Errorf("output does not report the deploy:\n%s", out.String())
	}
}

// fakeVersioner serves app.scl's id and version and records bumps.
type fakeVersioner struct {
	mu        sync.Mutex
	id        string
	current   string
	next      string
	parseErr  error
	bumpErr   error
	bumpTakes time.Duration
	bumps     int
}

func (v *fakeVersioner) ParseAppSCL(string) (*deploy.AppSCL, error) {
	if v.parseErr != nil {
		return nil, v.parseErr
	}
	return &deploy.AppSCL{ID: v.id, Version: v.current}, nil
}

func (v *fakeVersioner) BumpVersion(string, string, string) (string, error) {
	time.Sleep(v.bumpTakes)
	v.mu.Lock()
	defer v.mu.Unlock()
	v.bumps++
	if v.bumpErr != nil {
		return "", v.bumpErr
	}
	return v.next, nil
}

func (v *fakeVersioner) bumped() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.bumps
}

type fakeDeploymentFileCollector struct {
	collect func() (map[string]deploy.FileInfo, error)
}

func (c *fakeDeploymentFileCollector) CollectFiles(string) (map[string]deploy.FileInfo, error) {
	return c.collect()
}

// Sizes that add up to the design's app: 312 new files making 12.4 MB, and
// 184 the server has, 18.2 MB in all.
const (
	specNewFiles    = 312
	specNewSize     = 39_744
	specCachedFiles = 184
	specCachedSize  = 31_521
)

// specApp returns the design's 496-file app and the 312 paths the server
// asks for.
func specApp() (map[string]deploy.FileInfo, []string) {
	files := make(map[string]deploy.FileInfo, specNewFiles+specCachedFiles)
	needed := make([]string, 0, specNewFiles)
	for i := range specNewFiles {
		path := fmt.Sprintf("actions/a%03d/build/release.wasm", i)
		files[path] = deploy.FileInfo{Path: path, Hash: fmt.Sprintf("%064x", i), Size: specNewSize}
		needed = append(needed, path)
	}
	for i := range specCachedFiles {
		path := fmt.Sprintf("records/r%03d.scl", i)
		files[path] = deploy.FileInfo{Path: path, Hash: fmt.Sprintf("%064x", 1000+i), Size: specCachedSize}
	}
	return files, needed
}

// uploadChunks is how the fake server acknowledges an upload: 12 bursts of
// 26 files, 2.33s apart. The odd interval keeps every burst off the plain
// reporter's whole-second ticks, so no transcript depends on which of two
// simultaneous events runs first.
const (
	uploadChunks     = 12
	uploadChunkFiles = specNewFiles / uploadChunks
	uploadChunkEvery = 2330 * time.Millisecond
)

// deployFixture deploys com.acme.crm from 1.4.3-dev.4 to 1.4.3-dev.5 with
// fakes for every side effect. Each fake takes the time the design's
// example shows (0.4s to load the config, 41.2s to compare, and so on), so
// under synctest the plain transcripts read like a real run.
type deployFixture struct {
	auth       *fakeAuthenticator
	client     *fakeDevopsClient
	versioner  *fakeVersioner
	signals    *fakeSignals
	files      map[string]deploy.FileInfo
	collect    func(onProgress func(done, total int)) (map[string]deploy.FileInfo, error)
	ensure     func(onStatus func(string)) (string, error)
	loadConfig func(parserPath string, warn func(string)) (*config.SimpleSCL, error)
	dial       func(n int) (devopsClient, error)
	dials      []string
}

func newDeployFixture() *deployFixture {
	files, needed := specApp()
	f := &deployFixture{
		auth:      &fakeAuthenticator{wait: 900 * time.Millisecond},
		versioner: &fakeVersioner{id: "com.acme.crm", current: "1.4.3-dev.4", next: "1.4.3-dev.5", bumpTakes: 200 * time.Millisecond},
		signals:   &fakeSignals{},
		files:     files,
	}
	f.client = &fakeDevopsClient{
		manifest: func(context.Context, map[string]deploy.FileInfo, string) ([]string, error) {
			time.Sleep(41200 * time.Millisecond)
			return needed, nil
		},
		upload: func(_ context.Context, files map[string]deploy.FileInfo, needed []string, onProgress func(deploy.UploadProgress)) error {
			var p deploy.UploadProgress
			for _, path := range needed {
				p.FilesTotal++
				p.BytesTotal += files[path].Size
			}
			for chunk := range uploadChunks {
				time.Sleep(uploadChunkEvery)
				for _, path := range needed[chunk*uploadChunkFiles : (chunk+1)*uploadChunkFiles] {
					p.FilesDone++
					p.BytesDone += files[path].Size
					onProgress(p)
				}
			}
			return nil
		},
		publish: func(context.Context) (*deploy.DeployResult, error) {
			time.Sleep(18300 * time.Millisecond)
			return &deploy.DeployResult{AppID: "com.acme.crm", Version: "1.4.3-dev.5", FileCount: specNewFiles + specCachedFiles}, nil
		},
		install: func(context.Context) (*deploy.InstallResult, error) {
			time.Sleep(112 * time.Second)
			return &deploy.InstallResult{AppID: "com.acme.crm", Version: "1.4.3-dev.5", Success: true}, nil
		},
	}
	return f
}

func (f *deployFixture) deps() deployDeps {
	devops := fakeDevopsDeps(f.auth, &f.dials, func(n int) (devopsClient, error) {
		time.Sleep(300 * time.Millisecond)
		if f.dial != nil {
			return f.dial(n)
		}
		return f.client, nil
	})
	devops.ensureParser = func(onStatus func(string)) (string, error) {
		time.Sleep(400 * time.Millisecond)
		if f.ensure != nil {
			return f.ensure(onStatus)
		}
		return "/fake/scl-parser", nil
	}
	if f.loadConfig != nil {
		devops.loadConfig = f.loadConfig
	}
	return deployDeps{
		devops:       devops,
		runner:       runnerDeps{notifySignals: f.signals.notify},
		newVersioner: func(string) appVersioner { return f.versioner },
		newCollector: func(onProgress func(done, total int)) deploymentFileCollector {
			return &fakeDeploymentFileCollector{collect: func() (map[string]deploy.FileInfo, error) {
				if f.collect != nil {
					return f.collect(onProgress)
				}
				for i := range len(f.files) {
					onProgress(i+1, len(f.files))
				}
				time.Sleep(600 * time.Millisecond)
				return f.files, nil
			}}
		},
	}
}

// interruptAfter is a fake server call that runs for d, is interrupted, and
// returns when the work's context is cancelled, as a real request does.
func (f *deployFixture) interruptAfter(ctx context.Context, d time.Duration) error {
	time.Sleep(d)
	f.signals.interrupt()
	<-ctx.Done()
	return ctx.Err()
}

// smallApp is a three-file app for the dry-run listings.
var smallApp = map[string]deploy.FileInfo{
	"tables.scl":                  {Path: "tables.scl", Hash: "bbbbbbbb22", Size: 880},
	"app.scl":                     {Path: "app.scl", Hash: "aaaaaaaa11", Size: 120},
	"actions/a001/build/app.wasm": {Path: "actions/a001/build/app.wasm", Hash: "cccccccc33", Size: 4000},
}

// throughPublish is the transcript of a deploy up to a successful publish.
const throughPublish = `🚀 Deploying apps/com.acme.crm to dev
[1/9] Load project config
[1/9] ✓ Load project config: com.acme.crm · tenant acme (0.4s)
[2/9] Authenticate
[2/9] ✓ Authenticate (0.9s)
[3/9] Bump version
[3/9] ✓ Bump version: 1.4.3-dev.5 · app.scl updated (0.2s)
[4/9] Collect files
[4/9] ✓ Collect files: 496 files · 18.2 MB (0.6s)
[5/9] Connect
[5/9] ✓ Connect: devops.acme.simple.dev (0.3s)
[6/9] Compare with server
      still running (30s)
[6/9] ✓ Compare with server: 312 to upload · 184 already on server (41.2s)
[7/9] Upload files
      104/312 files · 4.1/12.4 MB (33%)
      208/312 files · 8.3/12.4 MB (66%)
[7/9] ✓ Upload files: 312 files · 12.4 MB (28s)
[8/9] Publish version
[8/9] ✓ Publish version: com.acme.crm@1.4.3-dev.5 (18.3s)
[9/9] Install to dev
`

func TestRunDeployWith(t *testing.T) {
	t.Setenv(unsetKeyVar, "")
	stale := errors.New("Version `1.4.3-dev.4` of application `com.acme.crm` is already installed")
	tests := []struct {
		name    string
		opts    deployOptions
		setup   func(f *deployFixture)
		want    string
		wantErr string
		// errHasStack: the error is a recovered panic, whose first line is
		// wantErr and whose stack follows.
		errHasStack bool
		// wantJSON, when set, is the only thing out may hold.
		wantJSON map[string]any
	}{
		{
			name: "deploys and installs",
			want: throughPublish + `      still running (30s)
      still running (1m00s)
      still running (1m30s)
[9/9] ✓ Install to dev: 1.4.3-dev.5 (1m52s)
✅ Deployed com.acme.crm@1.4.3-dev.5 (Installed) in 3m21.86s
`,
		},
		{
			name: "--no-install stops after the publish",
			opts: deployOptions{noInstall: true},
			want: throughPublish[:len(throughPublish)-len("[9/9] Install to dev\n")] + `[9/9] - Install to dev: --no-install
✅ Deployed com.acme.crm@1.4.3-dev.5 in 1m29.86s
   Install it with: simple install com.acme.crm --env dev
`,
		},
		{
			name: "--json prints only the result",
			opts: deployOptions{json: true, mode: progressNone},
			wantJSON: map[string]any{
				"status":          "success",
				"app_id":          "com.acme.crm",
				"version":         "1.4.3-dev.5",
				"files":           map[string]any{"total": 496.0, "new": 312.0, "cached": 184.0},
				"duration_ms":     201860.0,
				"installed":       true,
				"install_success": true,
			},
		},
		{
			name: "the parser download and a rejected session are noted",
			setup: func(f *deployFixture) {
				f.ensure = func(onStatus func(string)) (string, error) {
					onStatus("Downloading...")
					onStatus("Downloading 50%...")
					return "/fake/scl-parser", nil
				}
				f.dial = func(n int) (devopsClient, error) {
					if n == 1 {
						return nil, &deploy.AuthFailedError{StatusCode: 401}
					}
					return f.client, nil
				}
				f.client.manifest = func(context.Context, map[string]deploy.FileInfo, string) ([]string, error) {
					return nil, errors.New("manifest rejected: quota")
				}
			},
			want: `🚀 Deploying apps/com.acme.crm to dev
[1/9] Load project config
      downloading scl-parser
[1/9] ✓ Load project config: com.acme.crm · tenant acme (0.4s)
[2/9] Authenticate
[2/9] ✓ Authenticate (0.9s)
[3/9] Bump version
[3/9] ✓ Bump version: 1.4.3-dev.5 · app.scl updated (0.2s)
[4/9] Collect files
[4/9] ✓ Collect files: 496 files · 18.2 MB (0.6s)
[5/9] Connect
      server rejected the saved session; signing in again
[5/9] ✓ Connect: devops.acme.simple.dev (1.5s)
[6/9] Compare with server
[6/9] ✗ Compare with server: manifest rejected: quota (0s)
Nothing was published. app.scl was already bumped to 1.4.3-dev.5 on disk.
`,
			wantErr: "manifest rejected: quota",
		},
		{
			name: "a .env that fails to load is noted and the deploy goes on",
			setup: func(f *deployFixture) {
				f.loadConfig = func(_ string, warn func(string)) (*config.SimpleSCL, error) {
					warn("warning: failed to load .env file .env, continuing without it: unterminated quoted value")
					return testSCL(), nil
				}
				f.versioner.bumpErr = errors.New("stop here")
			},
			want: `🚀 Deploying apps/com.acme.crm to dev
[1/9] Load project config
      warning: failed to load .env file .env, continuing without it: unterminated quoted value
[1/9] ✓ Load project config: com.acme.crm · tenant acme (0.4s)
[2/9] Authenticate
[2/9] ✓ Authenticate (0.9s)
[3/9] Bump version
[3/9] ✗ Bump version: stop here (0.2s)
`,
			wantErr: "stop here",
		},
		{
			name: "a bad app.scl fails before anything is written or dialled",
			setup: func(f *deployFixture) {
				f.versioner.parseErr = errors.New("failed to parse app.scl: id not found in app.scl")
			},
			want: `🚀 Deploying apps/com.acme.crm to dev
[1/9] Load project config
[1/9] ✗ Load project config: failed to parse app.scl: id not found in app.scl (0.4s)
`,
			wantErr: "failed to parse app.scl: id not found in app.scl",
		},
		{
			name:  "sign-in fails",
			setup: func(f *deployFixture) { f.auth.errs = []error{errors.New("key revoked")} },
			want: `🚀 Deploying apps/com.acme.crm to dev
[1/9] Load project config
[1/9] ✓ Load project config: com.acme.crm · tenant acme (0.4s)
[2/9] Authenticate
[2/9] ✗ Authenticate: authentication failed: key revoked (0.9s)
`,
			wantErr: "authentication failed: key revoked",
		},
		{
			name: "collecting fails after the bump",
			setup: func(f *deployFixture) {
				f.collect = func(func(done, total int)) (map[string]deploy.FileInfo, error) {
					return nil, errors.New("failed to read actions/a/build/release.wasm: permission denied")
				}
			},
			want: `🚀 Deploying apps/com.acme.crm to dev
[1/9] Load project config
[1/9] ✓ Load project config: com.acme.crm · tenant acme (0.4s)
[2/9] Authenticate
[2/9] ✓ Authenticate (0.9s)
[3/9] Bump version
[3/9] ✓ Bump version: 1.4.3-dev.5 · app.scl updated (0.2s)
[4/9] Collect files
[4/9] ✗ Collect files: failed to read actions/a/build/release.wasm: permission denied (0s)
Nothing was published. app.scl was already bumped to 1.4.3-dev.5 on disk.
`,
			wantErr: "failed to read actions/a/build/release.wasm: permission denied",
		},
		{
			name: "connecting fails after the bump",
			setup: func(f *deployFixture) {
				f.dial = func(int) (devopsClient, error) { return nil, errors.New("dial tcp: no route to host") }
			},
			want: `🚀 Deploying apps/com.acme.crm to dev
[1/9] Load project config
[1/9] ✓ Load project config: com.acme.crm · tenant acme (0.4s)
[2/9] Authenticate
[2/9] ✓ Authenticate (0.9s)
[3/9] Bump version
[3/9] ✓ Bump version: 1.4.3-dev.5 · app.scl updated (0.2s)
[4/9] Collect files
[4/9] ✓ Collect files: 496 files · 18.2 MB (0.6s)
[5/9] Connect
[5/9] ✗ Connect: dial tcp: no route to host (0.3s)
Nothing was published. app.scl was already bumped to 1.4.3-dev.5 on disk.
`,
			wantErr: "dial tcp: no route to host",
		},
		{
			name: "a failure before the bump leaves nothing behind",
			setup: func(f *deployFixture) {
				f.versioner.bumpErr = errors.New("--bump required for first deploy after prod release")
			},
			want: `🚀 Deploying apps/com.acme.crm to dev
[1/9] Load project config
[1/9] ✓ Load project config: com.acme.crm · tenant acme (0.4s)
[2/9] Authenticate
[2/9] ✓ Authenticate (0.9s)
[3/9] Bump version
[3/9] ✗ Bump version: --bump required for first deploy after prod release (0.2s)
`,
			wantErr: "--bump required for first deploy after prod release",
		},
		{
			name: "nothing to upload",
			setup: func(f *deployFixture) {
				f.client.manifest = func(context.Context, map[string]deploy.FileInfo, string) ([]string, error) {
					return nil, nil
				}
				f.client.upload = func(context.Context, map[string]deploy.FileInfo, []string, func(deploy.UploadProgress)) error {
					return errors.New("SendFiles called with nothing to upload")
				}
				f.client.install = func(context.Context) (*deploy.InstallResult, error) {
					return &deploy.InstallResult{AppID: "com.acme.crm", Version: "1.4.3-dev.5", Success: true}, nil
				}
			},
			want: `🚀 Deploying apps/com.acme.crm to dev
[1/9] Load project config
[1/9] ✓ Load project config: com.acme.crm · tenant acme (0.4s)
[2/9] Authenticate
[2/9] ✓ Authenticate (0.9s)
[3/9] Bump version
[3/9] ✓ Bump version: 1.4.3-dev.5 · app.scl updated (0.2s)
[4/9] Collect files
[4/9] ✓ Collect files: 496 files · 18.2 MB (0.6s)
[5/9] Connect
[5/9] ✓ Connect: devops.acme.simple.dev (0.3s)
[6/9] Compare with server
[6/9] ✓ Compare with server: nothing to upload · 496 already on server (0s)
[7/9] - Upload files: all files already on server
[8/9] Publish version
[8/9] ✓ Publish version: com.acme.crm@1.4.3-dev.5 (18.3s)
[9/9] Install to dev
[9/9] ✓ Install to dev: 1.4.3-dev.5 (0s)
✅ Deployed com.acme.crm@1.4.3-dev.5 (Installed) in 20.7s
`,
		},
		{
			name: "the connection drops during the upload",
			setup: func(f *deployFixture) {
				f.client.upload = func(context.Context, map[string]deploy.FileInfo, []string, func(deploy.UploadProgress)) error {
					time.Sleep(4200 * time.Millisecond)
					return fmt.Errorf("upload actions/crm/build/release.wasm: %w: websocket: close 1006 (abnormal closure): unexpected EOF", deploy.ErrConnectionLost)
				}
			},
			want: throughPublish[:strings.Index(throughPublish, "[7/9] Upload files")] + `[7/9] Upload files
[7/9] ✗ Upload files: upload actions/crm/build/release.wasm: connection to the devops server was lost: websocket: close 1006 (abnormal closure): unexpected EOF (4.2s)
Nothing was published. app.scl was already bumped to 1.4.3-dev.5 on disk.
`,
			wantErr: "upload actions/crm/build/release.wasm: connection to the devops server was lost: websocket: close 1006 (abnormal closure): unexpected EOF",
		},
		{
			name: "the server rejects the publish",
			setup: func(f *deployFixture) {
				f.client.publish = func(context.Context) (*deploy.DeployResult, error) {
					time.Sleep(1200 * time.Millisecond)
					return nil, errors.New("deploy failed: manifest hash mismatch")
				}
			},
			want: throughPublish[:strings.Index(throughPublish, "[8/9] ✓")] + `[8/9] ✗ Publish version: deploy failed: manifest hash mismatch (1.2s)
com.acme.crm@1.4.3-dev.5 was not published. app.scl was already bumped to 1.4.3-dev.5 on disk.
`,
			wantErr: "deploy failed: manifest hash mismatch",
		},
		{
			name: "the publish reply times out",
			setup: func(f *deployFixture) {
				f.client.publish = func(context.Context) (*deploy.DeployResult, error) {
					time.Sleep(1200 * time.Millisecond)
					return nil, fmt.Errorf("deploy: %w after 15m0s", deploy.ErrReplyTimeout)
				}
			},
			want: throughPublish[:strings.Index(throughPublish, "[8/9] ✓")] + `[8/9] ✗ Publish version: deploy: reply timeout after 15m0s (1.2s)
The CLI stopped waiting, but the server may still finish publishing com.acme.crm@1.4.3-dev.5. If it does, install it with: simple install com.acme.crm --env dev
`,
			wantErr: "deploy: reply timeout after 15m0s",
		},
		{
			name: "the install fails",
			setup: func(f *deployFixture) {
				f.client.install = func(context.Context) (*deploy.InstallResult, error) {
					time.Sleep(72 * time.Second)
					return nil, errors.New("record sync failed: field `owner` references missing table `users`")
				}
			},
			want: throughPublish + `      still running (30s)
      still running (1m00s)
[9/9] ✗ Install to dev: record sync failed: field ` + "`owner`" + ` references missing table ` + "`users`" + ` (1m12s)
⚠️  Deploy successful but install failed: record sync failed: field ` + "`owner`" + ` references missing table ` + "`users`" + `
   com.acme.crm@1.4.3-dev.5 is published. Retry the install with: simple install com.acme.crm --env dev
`,
			wantErr: "record sync failed: field `owner` references missing table `users`",
		},
		{
			name: "the connection drops during the install",
			setup: func(f *deployFixture) {
				f.client.install = func(context.Context) (*deploy.InstallResult, error) {
					time.Sleep(12 * time.Second)
					return nil, fmt.Errorf("install: %w: EOF", deploy.ErrConnectionLost)
				}
			},
			want: throughPublish + `[9/9] ✗ Install to dev: install: connection to the devops server was lost: EOF (12s)
⚠️  Deploy successful but the install result is unknown: install: connection to the devops server was lost: EOF
   The CLI stopped waiting, but the server may still be installing com.acme.crm@1.4.3-dev.5. Let it finish before retrying with: simple install com.acme.crm --env dev
`,
			wantErr: "install: connection to the devops server was lost: EOF",
		},
		{
			name: "the install fails under --json",
			opts: deployOptions{json: true, mode: progressNone},
			setup: func(f *deployFixture) {
				f.client.install = func(context.Context) (*deploy.InstallResult, error) {
					return nil, errors.New("record sync failed")
				}
			},
			wantErr: "record sync failed",
			wantJSON: map[string]any{
				"status":  "error",
				"error":   "deploy successful but install failed: record sync failed",
				"app_id":  "com.acme.crm",
				"version": "1.4.3-dev.5",
			},
		},
		{
			name: "the install result is unknown under --json",
			opts: deployOptions{json: true, mode: progressNone},
			setup: func(f *deployFixture) {
				f.client.install = func(context.Context) (*deploy.InstallResult, error) {
					return nil, fmt.Errorf("install: %w after 15m0s", deploy.ErrReplyTimeout)
				}
			},
			wantErr: "install: reply timeout after 15m0s",
			wantJSON: map[string]any{
				"status":  "error",
				"error":   "deploy successful but the install result is unknown: install: reply timeout after 15m0s",
				"app_id":  "com.acme.crm",
				"version": "1.4.3-dev.5",
			},
		},
		{
			name: "a panic during the install keeps its stack off stdout",
			setup: func(f *deployFixture) {
				f.client.install = func(context.Context) (*deploy.InstallResult, error) { panic("boom") }
			},
			want: throughPublish + `[9/9] ✗ Install to dev: internal error: boom (0s)
⚠️  Deploy successful but install failed: internal error: boom
   com.acme.crm@1.4.3-dev.5 is published. Retry the install with: simple install com.acme.crm --env dev
`,
			wantErr:     "internal error: boom",
			errHasStack: true,
		},
		{
			name: "a panic during the install keeps its stack out of the JSON",
			opts: deployOptions{json: true, mode: progressNone},
			setup: func(f *deployFixture) {
				f.client.install = func(context.Context) (*deploy.InstallResult, error) { panic("boom") }
			},
			wantErr:     "internal error: boom",
			errHasStack: true,
			wantJSON: map[string]any{
				"status":  "error",
				"error":   "deploy successful but install failed: internal error: boom",
				"app_id":  "com.acme.crm",
				"version": "1.4.3-dev.5",
			},
		},
		{
			name: "an interrupt under --json prints no document",
			opts: deployOptions{json: true, mode: progressNone},
			setup: func(f *deployFixture) {
				f.client.install = func(ctx context.Context) (*deploy.InstallResult, error) {
					return nil, f.interruptAfter(ctx, 3*time.Second)
				}
			},
			wantErr: `deploy interrupted during "Install to dev" after 3s`,
		},
		{
			name: "interrupted while comparing",
			setup: func(f *deployFixture) {
				f.client.manifest = func(ctx context.Context, _ map[string]deploy.FileInfo, _ string) ([]string, error) {
					return nil, f.interruptAfter(ctx, 12300*time.Millisecond)
				}
			},
			want: throughPublish[:strings.Index(throughPublish, "      still running")] + `[6/9] ■ Compare with server: interrupted (12.3s)
Nothing was published. app.scl was already bumped to 1.4.3-dev.5 on disk.
`,
			wantErr: `deploy interrupted during "Compare with server" after 12.3s`,
		},
		{
			name: "interrupted while publishing",
			setup: func(f *deployFixture) {
				f.client.publish = func(ctx context.Context) (*deploy.DeployResult, error) {
					return nil, f.interruptAfter(ctx, 5*time.Second)
				}
			},
			want: throughPublish[:strings.Index(throughPublish, "[8/9] ✓")] + `[8/9] ■ Publish version: interrupted (5s)
The server does not cancel a publish when the CLI disconnects: com.acme.crm@1.4.3-dev.5 may still be published, but it will not be installed. If it is, install it with: simple install com.acme.crm --env dev
`,
			wantErr: `deploy interrupted during "Publish version" after 5s`,
		},
		{
			name: "interrupted while installing",
			setup: func(f *deployFixture) {
				f.client.install = func(ctx context.Context) (*deploy.InstallResult, error) {
					return nil, f.interruptAfter(ctx, 48200*time.Millisecond)
				}
			},
			want: throughPublish + `      still running (30s)
[9/9] ■ Install to dev: interrupted (48.2s)
The server does not cancel an install when the CLI disconnects: it will keep installing com.acme.crm@1.4.3-dev.5 on dev, and its result is not reported here. Let it finish before running simple install again.
`,
			wantErr: `deploy interrupted during "Install to dev" after 48.2s`,
		},
		{
			name: "interrupted while waiting to retry the install",
			setup: func(f *deployFixture) {
				f.client.install = func(context.Context) (*deploy.InstallResult, error) {
					time.Sleep(3 * time.Second)
					go func() {
						time.Sleep(time.Second)
						f.signals.interrupt()
					}()
					return nil, stale
				}
			},
			want: throughPublish + `      ↻ server resolved 1.4.3-dev.4; retrying install of 1.4.3-dev.5 in 2s (1/4)
[9/9] ■ Install to dev: interrupted (4s)
No install is running: com.acme.crm@1.4.3-dev.5 is published but not installed. Install it with: simple install com.acme.crm --env dev
`,
			wantErr: `deploy interrupted during "Install to dev" after 4s`,
		},
		{
			name: "a stale install is retried",
			setup: func(f *deployFixture) {
				calls := 0
				f.client.install = func(context.Context) (*deploy.InstallResult, error) {
					calls++
					time.Sleep(3 * time.Second)
					if calls == 1 {
						return nil, stale
					}
					return &deploy.InstallResult{AppID: "com.acme.crm", Version: "1.4.3-dev.5", Success: true}, nil
				}
			},
			want: throughPublish + `      ↻ server resolved 1.4.3-dev.4; retrying install of 1.4.3-dev.5 in 2s (1/4)
[9/9] ✓ Install to dev: 1.4.3-dev.5 (8s)
✅ Deployed com.acme.crm@1.4.3-dev.5 (Installed) in 1m37.86s
`,
		},
		{
			name: "dry run",
			opts: deployOptions{dryRun: true},
			setup: func(f *deployFixture) {
				f.files = smallApp
			},
			want: `🔍 Dry run: apps/com.acme.crm to dev (nothing is written or uploaded)
[1/3] Load project config
[1/3] ✓ Load project config: com.acme.crm · tenant acme (0.4s)
[2/3] Bump version
[2/3] ✓ Bump version: 1.4.3-dev.5 · app.scl not changed (0s)
[3/3] Collect files
[3/3] ✓ Collect files: 3 files · 5.0 kB (0.6s)
📋 Dry run - files to deploy:
  actions/a001/build/app.wasm (4000 bytes, hash: cccccccc...)
  app.scl (120 bytes, hash: aaaaaaaa...)
  tables.scl (880 bytes, hash: bbbbbbbb...)

Total: 3 files, version: 1.4.3-dev.5
app.scl is listed as it is on disk; a real deploy uploads it with version 1.4.3-dev.5.
`,
		},
		{
			name: "dry run under --json",
			opts: deployOptions{dryRun: true, json: true, mode: progressNone},
			setup: func(f *deployFixture) {
				f.files = smallApp
			},
			wantJSON: map[string]any{
				"dry_run": true,
				"version": "1.4.3-dev.5",
				"files": []any{
					map[string]any{"path": "actions/a001/build/app.wasm", "hash": "cccccccc33", "size": 4000.0},
					map[string]any{"path": "app.scl", "hash": "aaaaaaaa11", "size": 120.0},
					map[string]any{"path": "tables.scl", "hash": "bbbbbbbb22", "size": 880.0},
				},
			},
		},
		{
			name: "a dry run needs no API key",
			opts: deployOptions{dryRun: true, env: "preview"},
			setup: func(f *deployFixture) {
				f.files = smallApp
			},
			want: `🔍 Dry run: apps/com.acme.crm to preview (nothing is written or uploaded)
[1/3] Load project config
[1/3] ✓ Load project config: com.acme.crm · tenant acme (0.4s)
[2/3] Bump version
[2/3] ✓ Bump version: 1.4.3-preview.1 · app.scl not changed (0s)
[3/3] Collect files
[3/3] ✓ Collect files: 3 files · 5.0 kB (0.6s)
📋 Dry run - files to deploy:
  actions/a001/build/app.wasm (4000 bytes, hash: cccccccc...)
  app.scl (120 bytes, hash: aaaaaaaa...)
  tables.scl (880 bytes, hash: bbbbbbbb...)

Total: 3 files, version: 1.4.3-preview.1
app.scl is listed as it is on disk; a real deploy uploads it with version 1.4.3-preview.1.
`,
		},
		{
			name: "a dry run fails where the version cannot be computed",
			opts: deployOptions{dryRun: true},
			setup: func(f *deployFixture) {
				f.versioner.current = "1.4.2"
			},
			want: `🔍 Dry run: apps/com.acme.crm to dev (nothing is written or uploaded)
[1/3] Load project config
[1/3] ✓ Load project config: com.acme.crm · tenant acme (0.4s)
[2/3] Bump version
[2/3] ✗ Bump version: --bump required for first deploy after prod release (0s)
`,
			wantErr: "--bump required for first deploy after prod release",
		},
		{
			name: "an interrupted dry run leaves nothing behind",
			opts: deployOptions{dryRun: true},
			setup: func(f *deployFixture) {
				// The collector cannot be cancelled: after the grace period
				// the run gives up on it.
				f.collect = func(func(done, total int)) (map[string]deploy.FileInfo, error) {
					time.Sleep(300 * time.Millisecond)
					f.signals.interrupt()
					time.Sleep(5 * time.Second)
					return smallApp, nil
				}
			},
			want: `🔍 Dry run: apps/com.acme.crm to dev (nothing is written or uploaded)
[1/3] Load project config
[1/3] ✓ Load project config: com.acme.crm · tenant acme (0.4s)
[2/3] Bump version
[2/3] ✓ Bump version: 1.4.3-dev.5 · app.scl not changed (0s)
[3/3] Collect files
[3/3] ■ Collect files: interrupted (0.3s)
`,
			wantErr: `deploy interrupted during "Collect files" after 0.3s`,
		},
		{
			name: "a dry run the interrupt came too late for completes",
			opts: deployOptions{dryRun: true},
			setup: func(f *deployFixture) {
				f.collect = func(func(done, total int)) (map[string]deploy.FileInfo, error) {
					f.signals.interrupt()
					time.Sleep(300 * time.Millisecond)
					return map[string]deploy.FileInfo{"app.scl": smallApp["app.scl"]}, nil
				}
			},
			want: `🔍 Dry run: apps/com.acme.crm to dev (nothing is written or uploaded)
[1/3] Load project config
[1/3] ✓ Load project config: com.acme.crm · tenant acme (0.4s)
[2/3] Bump version
[2/3] ✓ Bump version: 1.4.3-dev.5 · app.scl not changed (0s)
[3/3] Collect files
[3/3] ✓ Collect files: 1 file · 120 B (0.3s)
📋 Dry run - files to deploy:
  app.scl (120 bytes, hash: aaaaaaaa...)

Total: 1 files, version: 1.4.3-dev.5
app.scl is listed as it is on disk; a real deploy uploads it with version 1.4.3-dev.5.
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newDeployFixture()
				if tt.setup != nil {
					tt.setup(f)
				}
				opts := tt.opts
				opts.appPath = "apps/com.acme.crm"
				if opts.env == "" {
					opts.env = "dev"
				}
				if !opts.json {
					opts.mode = progressPlain
				}
				var out bytes.Buffer
				err := runDeployWith(context.Background(), &out, f.deps(), opts)

				switch {
				case tt.wantErr == "" && err != nil:
					t.Errorf("err = %v, want nil", err)
				case tt.wantErr != "" && err == nil:
					t.Errorf("err = nil, want %q", tt.wantErr)
				case tt.errHasStack:
					if first, stack, _ := strings.Cut(err.Error(), "\n"); first != tt.wantErr || !strings.Contains(stack, "goroutine") {
						t.Errorf("err = %q, want %q and a stack", err, tt.wantErr)
					}
				case tt.wantErr != "" && err.Error() != tt.wantErr:
					t.Errorf("err = %v, want %q", err, tt.wantErr)
				}
				if tt.wantJSON != nil {
					assertOneJSONDocument(t, out.Bytes(), tt.wantJSON)
				} else if got := out.String(); got != tt.want {
					t.Errorf("transcript:\n%s\nwant:\n%s", got, tt.want)
				}
				if opts.dryRun && (f.versioner.bumped() != 0 || f.auth.calls != 0 || len(f.dials) != 0) {
					t.Errorf("the dry run bumped %d times, signed in %d times, dialled %q", f.versioner.bumped(), f.auth.calls, f.dials)
				}

				// A work abandoned after an interrupt runs on; whatever it
				// reports once it ends must not reach the output.
				printed := out.String()
				time.Sleep(time.Minute)
				if out.String() != printed {
					t.Errorf("an abandoned work printed:\n%s", strings.TrimPrefix(out.String(), printed))
				}
			})
		})
	}
}

// assertOneJSONDocument fails t unless data is exactly one JSON object equal
// to want.
func assertOneJSONDocument(t *testing.T, data []byte, want map[string]any) {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(data))
	var got map[string]any
	if err := dec.Decode(&got); err != nil {
		t.Fatalf("output is not a JSON document: %v\n%s", err, data)
	}
	if dec.More() {
		t.Fatalf("output has more than one JSON document:\n%s", data)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("JSON = %v, want %v", got, want)
	}
}

// failingWriter fails every write.
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("stdout closed") }

func TestRunDeployWith_JSONWriteFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newDeployFixture()
		f.client.install = func(context.Context) (*deploy.InstallResult, error) { return nil, errors.New("record sync failed") }
		opts := deployOptions{appPath: "apps/com.acme.crm", env: "dev", json: true, mode: progressNone}
		// The encoder's own error comes back when the document cannot be
		// written; the install error it would have carried is lost with it.
		if err := runDeployWith(context.Background(), failingWriter{}, f.deps(), opts); err == nil || err.Error() != "stdout closed" {
			t.Errorf("err = %v, want the write error", err)
		}
	})
}

func TestRunDeployWith_ConfigWarningDestination(t *testing.T) {
	// Under --json a .env warning must reach stderr through the loader (a
	// nil warn), not vanish into the no-op reporter; with a view it is a note.
	tests := []struct {
		name     string
		opts     deployOptions
		wantNil  bool
		wantNote bool
	}{
		{name: "--json", opts: deployOptions{json: true, mode: progressNone}, wantNil: true},
		{name: "plain", opts: deployOptions{mode: progressPlain}, wantNote: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newDeployFixture()
				var gotNil bool
				f.loadConfig = func(_ string, warn func(string)) (*config.SimpleSCL, error) {
					gotNil = warn == nil
					if warn != nil {
						warn("warning: bad .env")
					}
					return nil, errors.New("stop here")
				}
				var out bytes.Buffer
				opts := tt.opts
				opts.appPath, opts.env = "apps/com.acme.crm", "dev"
				if err := runDeployWith(context.Background(), &out, f.deps(), opts); err == nil {
					t.Fatal("runDeployWith() error = nil, want the config error")
				}
				if gotNil != tt.wantNil {
					t.Errorf("loader got nil warn = %v, want %v", gotNil, tt.wantNil)
				}
				if got := strings.Contains(out.String(), "warning: bad .env"); got != tt.wantNote {
					t.Errorf("note in output = %v, want %v; output:\n%s", got, tt.wantNote, out.String())
				}
			})
		})
	}
}

func TestRunDeployWith_BumpsBeforeCollect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newDeployFixture()
		f.collect = func(func(done, total int)) (map[string]deploy.FileInfo, error) {
			if f.versioner.bumped() != 1 {
				t.Error("file collection started before app.scl was bumped")
			}
			return smallApp, nil
		}
		opts := deployOptions{appPath: "apps/com.acme.crm", env: "dev", noInstall: true, mode: progressNone}
		if err := runDeployWith(context.Background(), io.Discard, f.deps(), opts); err != nil {
			t.Fatal(err)
		}
	})
}

func TestRunDeployWith_WritesOnlyToOut(t *testing.T) {
	// Progress, results and aftermath go to out, which RunE sets to cobra's
	// stdout; nothing may bypass it, or --json output and tests break.
	stdoutReader, stdoutWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stderrReader, stderrWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	origStdout, origStderr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = stdoutWriter, stderrWriter
	restore := func() {
		os.Stdout, os.Stderr = origStdout, origStderr
		_ = stdoutWriter.Close()
		_ = stderrWriter.Close()
	}
	defer restore()

	for _, opts := range []deployOptions{
		{mode: progressPlain},
		{mode: progressNone, json: true},
		{mode: progressPlain, dryRun: true},
	} {
		synctest.Test(t, func(t *testing.T) {
			f := newDeployFixture()
			f.client.install = func(context.Context) (*deploy.InstallResult, error) { return nil, errors.New("record sync failed") }
			opts.appPath, opts.env = "apps/com.acme.crm", "dev"
			var out bytes.Buffer
			_ = runDeployWith(context.Background(), &out, f.deps(), opts)
			if out.Len() == 0 {
				t.Errorf("%+v wrote nothing to out", opts)
			}
		})
	}

	restore()
	for name, r := range map[string]*os.File{"stdout": stdoutReader, "stderr": stderrReader} {
		leaked, _ := io.ReadAll(r)
		if len(leaked) > 0 {
			t.Errorf("deploy wrote to os.%s:\n%s", name, leaked)
		}
		_ = r.Close()
	}
}

func TestInstallDeployedVersion(t *testing.T) {
	stale := errors.New("Version `1.4.3-dev.4` of application `com.acme.crm` is already installed")
	current := errors.New("Version `1.4.3-dev.5` of application `com.acme.crm` is already installed")
	ok := &deploy.InstallResult{AppID: "com.acme.crm", Version: "1.4.3-dev.5", Success: true}
	tests := []struct {
		name        string
		replies     []error
		cancelAfter time.Duration // cancel ctx this long in, when set
		wantErr     error
		wantCalls   int
		wantRetries []string
		wantElapsed time.Duration
	}{
		{name: "first try", replies: []error{nil}, wantCalls: 1},
		{name: "already installed at the deployed version", replies: []error{current}, wantCalls: 1},
		{
			name:        "stale then installed",
			replies:     []error{stale, stale, nil},
			wantCalls:   3,
			wantRetries: []string{"1.4.3-dev.4 1/4 2s", "1.4.3-dev.4 2/4 5s"},
			wantElapsed: 7 * time.Second,
		},
		{
			name:        "stale until the attempts run out",
			replies:     []error{stale, stale, stale, stale},
			wantErr:     stale,
			wantCalls:   4,
			wantRetries: []string{"1.4.3-dev.4 1/4 2s", "1.4.3-dev.4 2/4 5s", "1.4.3-dev.4 3/4 10s"},
			wantElapsed: 17 * time.Second,
		},
		{name: "other errors are not retried", replies: []error{errors.New("boom")}, wantErr: errors.New("boom"), wantCalls: 1},
		{
			name:        "a cancel during the wait sends no more installs",
			replies:     []error{stale, stale, nil},
			cancelAfter: 3 * time.Second,
			wantErr:     context.Canceled,
			wantCalls:   2,
			wantRetries: []string{"1.4.3-dev.4 1/4 2s", "1.4.3-dev.4 2/4 5s"},
			wantElapsed: 3 * time.Second,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				if tt.cancelAfter > 0 {
					time.AfterFunc(tt.cancelAfter, cancel)
				}
				calls := 0
				inst := installerFunc(func(context.Context) (*deploy.InstallResult, error) {
					err := tt.replies[calls]
					calls++
					if err != nil {
						return nil, err
					}
					return ok, nil
				})
				var retries []string
				began := time.Now()
				got, err := installDeployedVersion(ctx, inst, "1.4.3-dev.5", func(resolved string, attempt, attempts int, wait time.Duration) {
					retries = append(retries, fmt.Sprintf("%s %d/%d %s", resolved, attempt, attempts, wait))
				})
				if tt.wantErr != nil {
					if err == nil || err.Error() != tt.wantErr.Error() {
						t.Fatalf("err = %v, want %v", err, tt.wantErr)
					}
				} else if err != nil || got == nil || !got.Success || got.Version != "1.4.3-dev.5" {
					t.Fatalf("installDeployedVersion() = %+v, %v", got, err)
				}
				if calls != tt.wantCalls {
					t.Errorf("Install called %d times, want %d", calls, tt.wantCalls)
				}
				if !reflect.DeepEqual(retries, tt.wantRetries) {
					t.Errorf("retries = %q, want %q", retries, tt.wantRetries)
				}
				if elapsed := time.Since(began); elapsed != tt.wantElapsed {
					t.Errorf("waited %s, want %s", elapsed, tt.wantElapsed)
				}
			})
		})
	}
}

// installerFunc adapts a function to the installer interface.
type installerFunc func(ctx context.Context) (*deploy.InstallResult, error)

func (f installerFunc) Install(ctx context.Context) (*deploy.InstallResult, error) { return f(ctx) }

func TestDryRunOutput(t *testing.T) {
	files := map[string]deploy.FileInfo{
		"tables.scl":     {Hash: "bbbbbbbb22", Size: 880},
		"app.scl":        {Hash: "0123456789abcdef", Size: 42},
		"actions/a.wasm": {Hash: "cccccccc33", Size: 4000},
		"records/r.scl":  {Hash: "short", Size: 7},
	}
	tests := []struct {
		name string
		json bool
		want string
	}{
		{
			name: "text is sorted by path",
			want: "📋 Dry run - files to deploy:\n" +
				"  actions/a.wasm (4000 bytes, hash: cccccccc...)\n" +
				"  app.scl (42 bytes, hash: 01234567...)\n" +
				"  records/r.scl (7 bytes, hash: short...)\n" +
				"  tables.scl (880 bytes, hash: bbbbbbbb...)\n" +
				"\nTotal: 4 files, version: 1.0.1-dev.1\n" +
				"app.scl is listed as it is on disk; a real deploy uploads it with version 1.0.1-dev.1.\n",
		},
		{
			name: "json is sorted by path",
			json: true,
			want: `{
  "dry_run": true,
  "files": [
    {
      "hash": "cccccccc33",
      "path": "actions/a.wasm",
      "size": 4000
    },
    {
      "hash": "0123456789abcdef",
      "path": "app.scl",
      "size": 42
    },
    {
      "hash": "short",
      "path": "records/r.scl",
      "size": 7
    },
    {
      "hash": "bbbbbbbb22",
      "path": "tables.scl",
      "size": 880
    }
  ],
  "version": "1.0.1-dev.1"
}
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Map iteration order is random; several runs make an unsorted
			// listing all but certain to show up.
			for range 20 {
				var out bytes.Buffer
				if err := dryRunOutput(&out, files, "1.0.1-dev.1", tt.json); err != nil {
					t.Fatal(err)
				}
				if out.String() != tt.want {
					t.Fatalf("output =\n%s\nwant:\n%s", out.String(), tt.want)
				}
			}
		})
	}
}

func TestManifestSummary(t *testing.T) {
	tests := []struct {
		toUpload, total int
		want            string
	}{
		{312, 496, "312 to upload · 184 already on server"},
		{0, 496, "nothing to upload · 496 already on server"},
		{3, 3, "3 to upload · 0 already on server"},
	}
	for _, tt := range tests {
		if got := manifestSummary(tt.toUpload, tt.total); got != tt.want {
			t.Errorf("manifestSummary(%d, %d) = %q, want %q", tt.toUpload, tt.total, got, tt.want)
		}
	}
}

func TestCountFiles(t *testing.T) {
	if got := countFiles(1) + ", " + countFiles(2) + ", " + countUploadedFiles(1) + ", " + countUploadedFiles(312); got != "1 file, 2 files, 1 uploaded file, 312 uploaded files" {
		t.Errorf("got %q", got)
	}
}

func TestNewUploadPlan(t *testing.T) {
	files := map[string]deploy.FileInfo{"a": {Size: 10}, "b": {Size: 20}}
	got := newUploadPlan(files, []string{"a", "missing", "b"})
	if got != (uploadPlan{files: 2, bytes: 30}) {
		t.Errorf("newUploadPlan() = %+v; a path missing from the collection must not count", got)
	}
}
