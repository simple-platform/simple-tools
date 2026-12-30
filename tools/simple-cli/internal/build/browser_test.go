package build

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"simple-cli/internal/fsx"
)

// browserBuild is one TypeScript build with every outside tool replaced: what
// each compile and optimise was asked to do is recorded, and each writes a
// small file so the steps after it can read one. A step whose output file is
// named in failing writes half a file and fails. The build folder starts with
// the browser file of an earlier build in it.
type browserBuild struct {
	mu        sync.Mutex
	compiled  map[string]string // output file -> engine file
	sources   map[string]string // output file -> the JavaScript compiled
	optimised map[string][]string
	buildDir  string
}

func runBrowserBuild(t *testing.T, env, sdkVersion string, failing ...string) (*browserBuild, ActionBuildResult) {
	t.Helper()
	origDeps, origExtract, origBundle, origAsync := EnsureDependenciesFunc, ExtractMetadataFunc, BundleJSFunc, BundleAsyncFunc
	origCompile, origOpt, origDetect, origEnv := CompileToWasmFunc, OptimizeWasmFunc, DetectActionLanguageFunc, ParseExecutionEnvironmentFunc
	t.Cleanup(func() {
		EnsureDependenciesFunc, ExtractMetadataFunc, BundleJSFunc, BundleAsyncFunc = origDeps, origExtract, origBundle, origAsync
		CompileToWasmFunc, OptimizeWasmFunc, DetectActionLanguageFunc, ParseExecutionEnvironmentFunc = origCompile, origOpt, origDetect, origEnv
	})

	b := &browserBuild{compiled: map[string]string{}, sources: map[string]string{}, optimised: map[string][]string{}}
	write := func(path, body string) error {
		if err := os.WriteFile(path, []byte(body), 0644); err != nil {
			return err
		}
		if slices.Contains(failing, filepath.Base(path)) {
			return errors.New("cannot make " + filepath.Base(path))
		}
		return nil
	}
	EnsureDependenciesFunc = func(string) error { return nil }
	ExtractMetadataFunc = func(fsx.FileSystem, string) (string, error) { return "", nil }
	BundleJSFunc = func(_, _, out string, _ bool, _ map[string]string) error { return write(out, "SERVER_BUNDLE") }
	BundleAsyncFunc = func(_, _, out string) error { return write(out, "ASYNC_BUNDLE") }
	CompileToWasmFunc = func(_, js, plugin, out string) error {
		source, _ := os.ReadFile(js)
		b.mu.Lock()
		b.compiled[filepath.Base(out)], b.sources[filepath.Base(out)] = plugin, string(source)
		b.mu.Unlock()
		return write(out, "wasm")
	}
	OptimizeWasmFunc = func(_, _, out string, flags []string) error {
		b.mu.Lock()
		b.optimised[filepath.Base(out)] = flags
		b.mu.Unlock()
		return write(out, "wasm")
	}
	DetectActionLanguageFunc = func(string) (ActionLanguage, error) { return LanguageTypeScript, nil }
	ParseExecutionEnvironmentFunc = func(string, string) (string, error) { return env, nil }

	actionDir := filepath.Join(t.TempDir(), "lookup")
	b.buildDir = filepath.Join(actionDir, "build")
	sdkDir := filepath.Join(actionDir, "node_modules", "@simpleplatform", "sdk")
	if err := os.MkdirAll(sdkDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := write(filepath.Join(sdkDir, "package.json"), `{"version":"`+sdkVersion+`"}`); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(b.buildDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b.buildDir, BrowserFileName), []byte("earlier build"), 0644); err != nil {
		t.Fatal(err)
	}

	m := NewBuildManager(DefaultBuildOptions())
	m.tools = ToolPaths{Javy: "javy", WasmOpt: "wasm-opt", RuntimePluginSync: "sync.plugin", RuntimePluginAsync: "async.plugin", RuntimePluginBrowser: "browser.plugin"}
	return b, m.BuildAction(context.Background(), actionDir, nil)
}

// wantNoBrowserFile fails the test when the build folder holds a browser file.
func (b *browserBuild) wantNoBrowserFile(t *testing.T) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(b.buildDir, BrowserFileName)); !os.IsNotExist(err) {
		t.Errorf("a browser file was left behind (%v)", err)
	}
}

// An action marked for the browser gets the browser file: the server's bundle
// on the browser engine, optimised without asyncify. The other two files are
// made as for any action.
func TestBuildAction_BrowserFile(t *testing.T) {
	for _, env := range []string{"client", "both"} {
		t.Run(env, func(t *testing.T) {
			b, result := runBrowserBuild(t, env, "2.3.0")
			if result.Error != nil {
				t.Fatalf("BuildAction() error = %v", result.Error)
			}
			if got := b.compiled["release.ori.browser.wasm"]; got != "browser.plugin" {
				t.Fatalf("browser file compiled on %q, want the browser engine", got)
			}
			if got := b.sources["release.ori.browser.wasm"]; got != "SERVER_BUNDLE" {
				t.Errorf("browser file compiled from %q, want the server's bundle", got)
			}
			flags, ok := b.optimised[BrowserFileName]
			if !ok {
				t.Fatalf("%s was not written", BrowserFileName)
			}
			if !slices.Equal(flags, []string{"-Oz", "--disable-gc"}) {
				t.Errorf("browser file optimised with %v, want the server's flags without asyncify", flags)
			}
			if b.compiled["release.ori.async.wasm"] != "async.plugin" || !slices.Contains(b.optimised["release.async.wasm"], "--asyncify") {
				t.Errorf("release.async.wasm is not made as for any action: %v %v", b.compiled, b.optimised)
			}
			if _, made := b.optimised["release.wasm"]; made != (env == "both") {
				t.Errorf("release.wasm made = %v for %s", made, env)
			}
			if result.Notes != "" {
				t.Errorf("Notes = %q, want none", result.Notes)
			}
		})
	}
}

// An action on an SDK below 2.0, or with none, gets no browser file and is
// told so in one line, and the build still succeeds with the other files.
func TestBuildAction_BrowserFileNeedsSDK2(t *testing.T) {
	for _, version := range []string{"1.9.4", "not-a-version"} {
		t.Run(version, func(t *testing.T) {
			b, result := runBrowserBuild(t, "both", version)
			if result.Error != nil {
				t.Fatalf("BuildAction() error = %v", result.Error)
			}
			if _, made := b.optimised[BrowserFileName]; made {
				t.Errorf("%s was made for SDK %s", BrowserFileName, version)
			}
			b.wantNoBrowserFile(t)
			if _, made := b.optimised["release.async.wasm"]; !made {
				t.Error("release.async.wasm was not made")
			}
			if !strings.Contains(result.Notes, BrowserFileName) || !strings.Contains(result.Notes, "2.0") || strings.Contains(result.Notes, "\n") {
				t.Errorf("Notes = %q, want one line naming the file and the SDK it needs", result.Notes)
			}
		})
	}
}

// Whichever step of the browser file fails, the build succeeds as it does
// without that file, says why, and leaves no browser file behind.
func TestBuildAction_FailedBrowserFileDoesNotStopTheBuild(t *testing.T) {
	for _, step := range []string{"bundle.sync.js", "release.ori.browser.wasm", BrowserFileName} {
		t.Run(step, func(t *testing.T) {
			b, result := runBrowserBuild(t, "client", "2.3.0", step)
			if result.Error != nil {
				t.Fatalf("BuildAction() error = %v", result.Error)
			}
			if _, made := b.optimised["release.async.wasm"]; !made {
				t.Error("release.async.wasm was not made")
			}
			if !strings.Contains(result.Notes, BrowserFileName) || !strings.Contains(result.Notes, "cannot make "+step) {
				t.Errorf("Notes = %q, want the file and the reason", result.Notes)
			}
			b.wantNoBrowserFile(t)
		})
	}
}

// The server's file is not optional: an action marked for both still fails when
// the bundle that file is made from fails.
func TestBuildAction_FailedServerBundleStopsTheBuild(t *testing.T) {
	_, result := runBrowserBuild(t, "both", "2.3.0", "bundle.sync.js")
	if result.Error == nil || !strings.Contains(result.Error.Error(), "sync bundle") {
		t.Errorf("BuildAction() error = %v, want the failed bundle", result.Error)
	}
}

// A server-only action is untouched: no browser file, no note.
func TestBuildAction_ServerActionHasNoBrowserFile(t *testing.T) {
	b, result := runBrowserBuild(t, "server", "2.3.0")
	if result.Error != nil {
		t.Fatalf("BuildAction() error = %v", result.Error)
	}
	if _, made := b.optimised[BrowserFileName]; made || result.Notes != "" {
		t.Errorf("server action: browser file made = %v, notes %q", made, result.Notes)
	}
	b.wantNoBrowserFile(t)
}

// When the list of which actions run where cannot be read, the action fails
// before anything is built, rather than being built for the server only.
func TestBuildAction_UnreadableEnvironmentStopsTheBuild(t *testing.T) {
	origDetect, origEnv, origExtract := DetectActionLanguageFunc, ParseExecutionEnvironmentFunc, ExtractMetadataFunc
	t.Cleanup(func() {
		DetectActionLanguageFunc, ParseExecutionEnvironmentFunc, ExtractMetadataFunc = origDetect, origEnv, origExtract
	})
	DetectActionLanguageFunc = func(string) (ActionLanguage, error) { return LanguageTypeScript, nil }
	ParseExecutionEnvironmentFunc = func(string, string) (string, error) { return "", errors.New("cannot read the list") }
	described := false
	ExtractMetadataFunc = func(fsx.FileSystem, string) (string, error) { described = true; return "", nil }

	result := NewBuildManager(DefaultBuildOptions()).BuildAction(context.Background(), t.TempDir(), nil)
	if result.Error == nil || !strings.Contains(result.Error.Error(), "cannot read the list") {
		t.Errorf("BuildAction() error = %v, want the parser's error", result.Error)
	}
	if described {
		t.Error("the build went on after the list could not be read")
	}
}
