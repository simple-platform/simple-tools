package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"simple-cli/internal/fsx"
)

func TestComponentNameHelpers(t *testing.T) {
	tests := []struct {
		name       string
		component  string
		wantExport string
		valid      bool
	}{
		{name: "button", component: "button", wantExport: "Button", valid: true},
		{name: "alert-dialog", component: "alert-dialog", wantExport: "AlertDialog", valid: true},
		{name: "numbers", component: "input-2fa", wantExport: "Input2fa", valid: true},
		{name: "uppercase", component: "Button", valid: false},
		{name: "path", component: "../button", valid: false},
		{name: "empty segment", component: "button--group", valid: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := componentNamePattern.MatchString(test.component); got != test.valid {
				t.Errorf("valid component name = %v, want %v", got, test.valid)
			}
			if test.valid {
				if got := componentExportName(test.component); got != test.wantExport {
					t.Errorf("component export = %q, want %q", got, test.wantExport)
				}
			}
		})
	}
}

func TestAddComponentUsesPinnedCLIAndRollsBackStylesheetChange(t *testing.T) {
	root := "/repo/apps/com.acme.demo/spaces/dashboard"
	filesystem := newComponentTestFS(root)
	runner := &componentTestRunner{filesystem: filesystem, changeTheme: true}
	_, err := testComponentAddService(filesystem, runner, root).Add(context.Background(), root, []string{"popover"})
	if err == nil || !strings.Contains(err.Error(), "stylesheet check failed") {
		t.Fatalf("error = %v, want stylesheet check failure", err)
	}
	if !reflect.DeepEqual(filesystem.Files, componentTestFiles(root)) {
		t.Errorf("files changed after rollback:\n%v", changedTestFiles(filesystem.Files, componentTestFiles(root)))
	}
	if count := strings.Count(strings.Join(runner.addArgs, " "), "shadcn@"+shadcnVersion); count != 1 {
		t.Errorf("pinned shadcn version appeared %d times in invocation; want once", count)
	}
	if !reflect.DeepEqual(runner.addEnv, []string{"npm_config_ignore_scripts=true"}) {
		t.Errorf("shadcn environment = %v", runner.addEnv)
	}
}

func TestAddComponentPinsImportedPackagesAndLeavesThemeAlone(t *testing.T) {
	root := "/repo/apps/com.acme.demo/spaces/dashboard"
	filesystem := newComponentTestFS(root)
	runner := &componentTestRunner{filesystem: filesystem}
	result, err := testComponentAddService(filesystem, runner, root).Add(context.Background(), root, []string{"popover"})
	if err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	if got := result.Added["popover"]; !hasComponentTestValue(got, "src/components/ui/popover.tsx") || !hasComponentTestValue(got, "package-lock.json") {
		t.Errorf("added files = %v, want component source and updated package lock", got)
	}
	if !reflect.DeepEqual(result.Skipped, map[string]string{}) {
		t.Errorf("skipped = %v", result.Skipped)
	}
	if got := string(filesystem.Files[filepath.Join(root, "src/styles/theme.css")]); got != "@import 'brand';\n" {
		t.Errorf("theme changed: %q", got)
	}
	var manifest npmManifest
	if err := json.Unmarshal(filesystem.Files[filepath.Join(root, "package.json")], &manifest); err != nil {
		t.Fatalf("decode package manifest: %v", err)
	}
	if got := manifest.Dependencies["@radix-ui/react-popover"]; got != "1.1.4" {
		t.Errorf("Radix version = %q, want exact 1.1.4", got)
	}
	if !strings.Contains(string(filesystem.Files[filepath.Join(root, "package-lock.json")]), "1.1.4") {
		t.Error("package lock was not updated to the exact installed version")
	}
	if !runner.lintRan {
		t.Error("workspace ESLint was not run")
	}
	if !runner.installRan {
		t.Error("component dependencies were not installed with scripts disabled")
	}
	if !runner.installExactRan {
		t.Error("unlisted component imports were not added at exact versions")
	}
}

func hasComponentTestValue(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestAddComponentUsesExistingKitExportsWithoutRunningShadcn(t *testing.T) {
	root := "/repo/apps/com.acme.demo/spaces/dashboard"
	filesystem := newComponentTestFS(root)
	runner := &componentTestRunner{filesystem: filesystem, exports: []string{"Button"}}
	result, err := testComponentAddService(filesystem, runner, root).Add(context.Background(), root, []string{"button"})
	if err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	if got := result.Skipped["button"]; !strings.Contains(got, `import { Button } from "@simpleplatform/ui-kit/react"`) {
		t.Errorf("kit guidance = %q", got)
	}
	if runner.addArgs != nil {
		t.Errorf("shadcn ran for kit component: %v", runner.addArgs)
	}
	if !reflect.DeepEqual(filesystem.Files, componentTestFiles(root)) {
		t.Error("kit export path modified the space")
	}
}

func TestAddComponentRejectsExistingComponentsPathsOutsideSpace(t *testing.T) {
	tests := []struct {
		name   string
		config string
	}{
		{
			name:   "stylesheet traversal",
			config: `{"tailwind":{"css":"../../outside.css"},"aliases":{"components":"@/components","utils":"@/lib/utils","ui":"@/components/ui","lib":"@/lib","hooks":"@/hooks"}}`,
		},
		{
			name:   "alias traversal",
			config: `{"tailwind":{"css":"src/styles/theme.css"},"aliases":{"components":"../../outside","utils":"@/lib/utils","ui":"@/components/ui","lib":"@/lib","hooks":"@/hooks"}}`,
		},
		{
			name:   "tailwind config traversal",
			config: `{"tailwind":{"css":"src/styles/theme.css","config":"../../outside/tailwind.config.ts"},"aliases":{"components":"@/components","utils":"@/lib/utils","ui":"@/components/ui","lib":"@/lib","hooks":"@/hooks"}}`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := "/repo/apps/com.acme.demo/spaces/dashboard"
			filesystem := newComponentTestFS(root)
			filesystem.Files[filepath.Join(root, "components.json")] = []byte(test.config)
			runner := &componentTestRunner{filesystem: filesystem}
			_, err := testComponentAddService(filesystem, runner, root).Add(context.Background(), root, []string{"popover"})
			if err == nil || !strings.Contains(err.Error(), "components.json") || !strings.Contains(err.Error(), "outside") {
				t.Fatalf("Add() error = %v, want components.json path confinement error", err)
			}
			if runner.addArgs != nil {
				t.Errorf("shadcn ran with an unsafe components.json: %v", runner.addArgs)
			}
		})
	}
}

func TestAddComponentProtectsConfiguredStylesheet(t *testing.T) {
	root := "/repo/apps/com.acme.demo/spaces/dashboard"
	filesystem := newComponentTestFS(root)
	configuredPath := filepath.Join(root, "src/styles/custom.css")
	filesystem.Files[filepath.Join(root, "components.json")] = []byte(`{"tailwind":{"css":"src/styles/custom.css"},"aliases":{"components":"@/components","utils":"@/lib/utils","ui":"@/components/ui","lib":"@/lib","hooks":"@/hooks"}}`)
	filesystem.Files[configuredPath] = []byte("@import 'brand';\n")
	runner := &componentTestRunner{filesystem: filesystem, changeConfiguredTheme: true}
	_, err := testComponentAddService(filesystem, runner, root).Add(context.Background(), root, []string{"popover"})
	if err == nil || !strings.Contains(err.Error(), "stylesheet check failed") {
		t.Fatalf("Add() error = %v, want configured stylesheet check failure", err)
	}
	if got := string(filesystem.Files[configuredPath]); got != "@import 'brand';\n" {
		t.Errorf("rollback left configured stylesheet content %q", got)
	}
}

func TestAddComponentProtectsEveryStylesheet(t *testing.T) {
	tests := []struct {
		name       string
		path       string
		before     string
		createFile bool
	}{
		{name: "changed stylesheet outside the named paths", path: "src/styles/extra.css", before: ":root { --brand: red; }\n"},
		{name: "new stylesheet", path: "src/components/ui/generated.css", createFile: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := "/repo/apps/com.acme.demo/spaces/dashboard"
			filesystem := newComponentTestFS(root)
			path := filepath.Join(root, filepath.FromSlash(test.path))
			if !test.createFile {
				filesystem.Files[path] = []byte(test.before)
			}
			before := cloneComponentTestFiles(filesystem.Files)
			runner := &componentTestRunner{filesystem: filesystem, cssMutations: map[string]string{test.path: "/* generated brand */\n"}}
			_, err := testComponentAddService(filesystem, runner, root).Add(context.Background(), root, []string{"popover"})
			if err == nil || !strings.Contains(err.Error(), "stylesheet check failed") || !strings.Contains(err.Error(), "every .css file") {
				t.Fatalf("Add() error = %v, want all-stylesheet check failure", err)
			}
			if got, want := filesystem.Files, before; !reflect.DeepEqual(got, want) {
				t.Errorf("files changed after stylesheet rollback: %v", changedTestFiles(got, want))
			}
		})
	}
}

func TestAddComponentRollbackPreservesEditsMadeDuringRun(t *testing.T) {
	tests := []struct {
		name string
		path string
	}{
		{name: "generated component", path: "src/components/ui/popover.tsx"},
		{name: "pre-existing source", path: "src/App.tsx"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := "/repo/apps/com.acme.demo/spaces/dashboard"
			filesystem := newComponentTestFS(root)
			edited := []byte("// person's edit\n")
			runner := &componentTestRunner{
				filesystem: filesystem,
				lintErr:    errors.New("deliberate lint failure"),
				checkEdits: map[string][]byte{test.path: edited},
			}
			_, err := testComponentAddService(filesystem, runner, root).Add(context.Background(), root, []string{"popover"})
			if err == nil || !strings.Contains(err.Error(), "need a look") || !strings.Contains(err.Error(), test.path) {
				t.Fatalf("Add() error = %v, want manual review path", err)
			}
			if got := filesystem.Files[filepath.Join(root, filepath.FromSlash(test.path))]; !reflect.DeepEqual(got, edited) {
				t.Errorf("rollback overwrote person's edit: got %q, want %q", got, edited)
			}
			if _, exists := filesystem.Files[filepath.Join(root, "src/components/ui/popover.tsx")]; test.path != "src/components/ui/popover.tsx" && exists {
				t.Error("rollback left generated component files behind")
			}
		})
	}
}

func TestImportedPackagesReadsEveryImportForm(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    []string
	}{
		{name: "static from", content: `import { Button } from "@scope/static/subpath"`, want: []string{"@scope/static"}},
		{name: "side effect", content: `import "side-effect-package/setup"`, want: []string{"side-effect-package"}},
		{name: "dynamic", content: `const module = import("dynamic-package/subpath")`, want: []string{"dynamic-package"}},
		{name: "require", content: `const module = require("@scope/required/subpath")`, want: []string{"@scope/required"}},
		{name: "relative and space aliases are ignored", content: `import "./local.css"; const a = import("../local"); const b = require("@/lib/utils"); import x from "@/components/ui/button"`, want: []string{}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := "/repo/apps/com.acme.demo/spaces/dashboard"
			filesystem := newComponentTestFS(root)
			file := filepath.Join(root, "src/components/ui/imports.tsx")
			filesystem.Files[file] = []byte(test.content)
			got, err := importedPackages(filesystem, root, []string{"src/components/ui/imports.tsx"})
			if err != nil {
				t.Fatalf("importedPackages() error = %v", err)
			}
			if !reflect.DeepEqual(got, test.want) {
				t.Errorf("imported packages = %v, want %v", got, test.want)
			}
		})
	}
}

func TestAddComponentRollbackUndoesESLintFixes(t *testing.T) {
	root := "/repo/apps/com.acme.demo/spaces/dashboard"
	filesystem := newComponentTestFS(root)
	runner := &componentTestRunner{
		filesystem: filesystem,
		lintErr:    errors.New("deliberate lint failure"),
		lintEdits:  map[string][]byte{"src/components/ui/popover.tsx": []byte("// fixed by ESLint\n")},
	}
	_, err := testComponentAddService(filesystem, runner, root).Add(context.Background(), root, []string{"popover"})
	if err == nil || !strings.Contains(err.Error(), "ESLint check failed") {
		t.Fatalf("Add() error = %v, want ESLint failure", err)
	}
	if strings.Contains(err.Error(), "need a look") {
		t.Errorf("rollback reported ESLint's own fix as a person's edit: %v", err)
	}
	if _, exists := filesystem.Files[filepath.Join(root, "src/components/ui/popover.tsx")]; exists {
		t.Error("rollback left the generated component that ESLint fixed")
	}
}

func TestAddComponentRollbackClearsInstallNoteAndNamesNextBuild(t *testing.T) {
	root := "/repo/apps/com.acme.demo/spaces/dashboard"
	filesystem := newComponentTestFS(root)
	beforeDirectories, err := snapshotDirectories(filesystem, root)
	if err != nil {
		t.Fatalf("snapshot directories: %v", err)
	}
	installNote := filepath.Join(root, "node_modules/.simple-install")
	filesystem.Files[installNote] = []byte("old package fingerprint")
	runner := &componentTestRunner{filesystem: filesystem, lintErr: errors.New("deliberate lint failure"), createEmptyDir: true}
	_, err = testComponentAddService(filesystem, runner, root).Add(context.Background(), root, []string{"popover"})
	if err == nil || !strings.Contains(err.Error(), "ESLint check failed") {
		t.Fatalf("Add() error = %v, want ESLint failure", err)
	}
	if _, exists := filesystem.Files[installNote]; exists {
		t.Error("rollback left the node_modules install note in place")
	}
	afterDirectories, snapshotErr := snapshotDirectories(filesystem, root)
	if snapshotErr != nil {
		t.Fatalf("snapshot directories after rollback: %v", snapshotErr)
	}
	if !reflect.DeepEqual(beforeDirectories, afterDirectories) {
		t.Errorf("rollback left created directories: before %v, after %v", beforeDirectories, afterDirectories)
	}
	if !strings.Contains(err.Error(), "next simple build reinstalls") || !strings.Contains(err.Error(), "restored lock file") {
		t.Errorf("rollback message does not describe the next build: %v", err)
	}
}

func TestAddComponentRunsESLintLikeSimpleLintAndBoundsPrograms(t *testing.T) {
	root := "/repo/apps/com.acme.demo/spaces/dashboard"
	filesystem := newComponentTestFS(root)
	runner := &componentTestRunner{filesystem: filesystem}
	_, err := testComponentAddService(filesystem, runner, root).Add(context.Background(), root, []string{"popover"})
	if err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	if len(runner.lintArgs) == 0 || runner.lintArgs[0] != "npx" || !hasComponentTestValue(runner.lintArgs, "--no-error-on-unmatched-pattern") {
		t.Errorf("ESLint invocation = %v, want simple lint's npx invocation", runner.lintArgs)
	}
	if !runner.lintPrepRan {
		t.Error("simple lint ESLint preparation was not called")
	}
	for _, test := range []struct {
		command string
		want    time.Duration
	}{
		{command: "kit", want: 30 * time.Second},
		{command: "shadcn", want: 10 * time.Minute},
		{command: "npm", want: 10 * time.Minute},
		{command: "lint", want: 10 * time.Minute},
	} {
		got, exists := runner.deadlineByCommand[test.command]
		if !exists || got > test.want || got < test.want-time.Second {
			t.Errorf("%s deadline = %s, want about %s", test.command, got, test.want)
		}
	}
}

func TestAddComponentCancellationRollsBack(t *testing.T) {
	root := "/repo/apps/com.acme.demo/spaces/dashboard"
	filesystem := newComponentTestFS(root)
	ctx, cancel := context.WithCancel(context.Background())
	runner := &componentTestRunner{filesystem: filesystem, cancelAfterKitRead: cancel}
	_, err := testComponentAddService(filesystem, runner, root).Add(ctx, root, []string{"popover"})
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "cancel") {
		t.Fatalf("Add() error = %v, want cancellation cause", err)
	}
	if !reflect.DeepEqual(filesystem.Files, componentTestFiles(root)) {
		t.Errorf("cancelled run left files behind: %v", changedTestFiles(filesystem.Files, componentTestFiles(root)))
	}
}

func TestAddComponentNamesKitReactEntryWhenExportReadFails(t *testing.T) {
	root := "/repo/apps/com.acme.demo/spaces/dashboard"
	filesystem := newComponentTestFS(root)
	runner := &componentTestRunner{filesystem: filesystem, exportErr: errors.New("ERR_PACKAGE_PATH_NOT_EXPORTED")}
	_, err := testComponentAddService(filesystem, runner, root).Add(context.Background(), root, []string{"popover"})
	if err == nil || !strings.Contains(err.Error(), "ERR_PACKAGE_PATH_NOT_EXPORTED") || !strings.Contains(err.Error(), "@simpleplatform/ui-kit/react") {
		t.Fatalf("Add() error = %v, want cause and UI kit entry", err)
	}
	if runner.addArgs != nil {
		t.Errorf("shadcn ran after kit export read failed: %v", runner.addArgs)
	}
}

func TestPrepareSpacePreservesExistingSettingsAndAddsMissingAliases(t *testing.T) {
	root := "/repo/apps/com.acme.demo/spaces/dashboard"
	filesystem := newComponentTestFS(root)
	componentsPath := filepath.Join(root, "components.json")
	utilsPath := filepath.Join(root, "src/lib/utils.ts")
	filesystem.Files[componentsPath] = []byte("{\"person\":true}\n")
	filesystem.Files[utilsPath] = []byte("// person's helper\n")
	filesystem.Files[filepath.Join(root, "tsconfig.json")] = []byte(`{"compilerOptions":{"strict":true,"paths":{"@models/*":["./models/*"]}}}`)
	filesystem.Files[filepath.Join(root, "vite.config.ts")] = []byte("import { defineConfig } from 'vite'\nexport default defineConfig({\n  plugins: [],\n})\n")
	filesystem.Files[filepath.Join(root, "vitest.config.ts")] = []byte("import { defineConfig } from 'vitest/config'\nexport default defineConfig({\n  test: { environment: 'happy-dom' },\n})\n")
	if err := prepareSpace(filesystem, root); err != nil {
		t.Fatalf("prepareSpace() error = %v", err)
	}
	if got := string(filesystem.Files[componentsPath]); got != "{\"person\":true}\n" {
		t.Errorf("components.json was replaced: %q", got)
	}
	if got := string(filesystem.Files[utilsPath]); got != "// person's helper\n" {
		t.Errorf("utils.ts was replaced: %q", got)
	}
	if !strings.Contains(string(filesystem.Files[filepath.Join(root, "tsconfig.json")]), `"@/*": ["./src/*"]`) {
		t.Error("TypeScript alias was not added alongside the existing path")
	}
	if !strings.Contains(string(filesystem.Files[filepath.Join(root, "vite.config.ts")]), "fileURLToPath(new URL('./src', import.meta.url))") {
		t.Error("Vite alias was not added")
	}
	if !strings.Contains(string(filesystem.Files[filepath.Join(root, "vitest.config.ts")]), "fileURLToPath(new URL('./src', import.meta.url))") {
		t.Error("Vitest alias was not added")
	}
}

func TestResolveMissingUIComponentsUsesKitExportsOrAddsShadcnComponent(t *testing.T) {
	tests := []struct {
		name        string
		kitExports  map[string]bool
		wantMissing []string
		wantImport  string
	}{
		{name: "add missing component", kitExports: map[string]bool{}, wantMissing: []string{"button"}, wantImport: `from '@/components/ui/button'`},
		{name: "use kit export", kitExports: map[string]bool{"Button": true}, wantMissing: []string{}, wantImport: `from '@simpleplatform/ui-kit/react'`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := "/repo/apps/com.acme.demo/spaces/dashboard"
			filesystem := newComponentTestFS(root)
			componentPath := filepath.Join(root, "src/components/ui/dialog.tsx")
			filesystem.Files[componentPath] = []byte("import { Button } from '@/components/ui/button'\n")
			missing, err := resolveMissingUIComponents(filesystem, root, []string{"src/components/ui/dialog.tsx"}, test.kitExports)
			if err != nil {
				t.Fatalf("resolveMissingUIComponents() error = %v", err)
			}
			if !reflect.DeepEqual(missing, test.wantMissing) {
				t.Errorf("missing components = %v, want %v", missing, test.wantMissing)
			}
			if got := string(filesystem.Files[componentPath]); !strings.Contains(got, test.wantImport) {
				t.Errorf("resolved import = %q, want it to contain %q", got, test.wantImport)
			}
		})
	}
}

func TestAddComponentAddsMissingTransitiveUIComponent(t *testing.T) {
	root := "/repo/apps/com.acme.demo/spaces/dashboard"
	filesystem := newComponentTestFS(root)
	runner := &componentTestRunner{filesystem: filesystem, transitiveButton: true}
	result, err := testComponentAddService(filesystem, runner, root).Add(context.Background(), root, []string{"popover"})
	if err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	if len(runner.addCalls) != 2 {
		t.Fatalf("shadcn calls = %v, want requested component plus missing Button dependency", runner.addCalls)
	}
	for _, args := range runner.addCalls {
		if count := strings.Count(strings.Join(args, " "), "shadcn@"+shadcnVersion); count != 1 {
			t.Errorf("pinned shadcn version appeared %d times in call %v; want once", count, args)
		}
	}
	if !hasComponentTestValue(result.Added["popover"], "src/components/ui/button.tsx") {
		t.Errorf("component files = %v, want transitive button file", result.Added["popover"])
	}
}

func TestAppendJSONObjectEntryHandlesEmptyAndExistingObjects(t *testing.T) {
	tests := []struct {
		name  string
		text  string
		entry string
		want  string
	}{
		{name: "empty", text: "{}", entry: `"alias": {}`, want: `"alias": {}`},
		{name: "existing", text: `{"paths": {"@models/*": ["./models/*"]}}`, entry: `"@/*": ["./src/*"]`, want: `"@/*": ["./src/*"]`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			open := strings.Index(test.text, "{")
			if test.name == "existing" {
				open = strings.Index(test.text[strings.Index(test.text, "\"paths\""):], "{") + strings.Index(test.text, "\"paths\"")
			}
			close, err := matchingBrace(test.text, open)
			if err != nil {
				t.Fatalf("matchingBrace() error = %v", err)
			}
			got, err := appendJSONObjectEntry(test.text, open, close, test.entry)
			if err != nil {
				t.Fatalf("appendJSONObjectEntry() error = %v", err)
			}
			if !strings.Contains(got, test.want) {
				t.Errorf("updated object %q does not contain %q", got, test.want)
			}
		})
	}
}

func TestInsertJSONPropertyAfterKeepsJSONValid(t *testing.T) {
	tests := []struct {
		name string
		text string
	}{
		{name: "property before another property", text: "{\n  \"compilerOptions\": {\n    \"moduleResolution\": \"bundler\",\n    \"strict\": true\n  }\n}\n"},
		{name: "last property", text: "{\n  \"compilerOptions\": {\n    \"moduleResolution\": \"bundler\"\n  }\n}\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := insertJSONPropertyAfter(test.text, "moduleResolution", `"paths": { "@/*": ["./src/*"] }`)
			if err != nil {
				t.Fatalf("insertJSONPropertyAfter() error = %v", err)
			}
			var decoded map[string]any
			if err := json.Unmarshal([]byte(got), &decoded); err != nil {
				t.Fatalf("updated JSON is invalid: %v\n%s", err, got)
			}
			if !strings.Contains(got, `"@/*": ["./src/*"]`) {
				t.Errorf("updated JSON has no alias: %s", got)
			}
		})
	}
}

type componentTestRunner struct {
	filesystem            *componentTestFS
	exports               []string
	changeTheme           bool
	changeConfiguredTheme bool
	cssMutations          map[string]string
	lintEdits             map[string][]byte
	// checkEdits land during ESLint's check pass (no --fix), which writes
	// nothing itself: they stand for a person editing while the command runs.
	checkEdits         map[string][]byte
	addArgs            []string
	addCalls           [][]string
	addEnv             []string
	lintArgs           []string
	deadlineByCommand  map[string]time.Duration
	exportErr          error
	lintErr            error
	cancelAfterKitRead context.CancelFunc
	installRan         bool
	installExactRan    bool
	lintRan            bool
	lintPrepRan        bool
	transitiveButton   bool
	createEmptyDir     bool
}

func testComponentAddService(filesystem *componentTestFS, runner *componentTestRunner, root string) componentAddService {
	return componentAddService{
		fsx:           filesystem,
		runner:        runner,
		workspaceRoot: root,
		lintPrep: func(ctx context.Context, _ string) error {
			runner.lintPrepRan = true
			return ctx.Err()
		},
	}
}

func (runner *componentTestRunner) Run(ctx context.Context, directory string, env []string, args ...string) ([]byte, error) {
	if runner.deadlineByCommand == nil {
		runner.deadlineByCommand = make(map[string]time.Duration)
	}
	commandKind := ""
	if args[0] == "node" && len(args) > 1 && args[1] == "--input-type=module" {
		commandKind = "kit"
	} else if args[0] == "npx" {
		if hasComponentTestValue(args, "eslint") {
			commandKind = "lint"
		} else {
			commandKind = "shadcn"
		}
	} else if args[0] == "npm" {
		commandKind = "npm"
	} else {
		commandKind = args[0]
	}
	if deadline, ok := ctx.Deadline(); ok {
		runner.deadlineByCommand[commandKind] = time.Until(deadline)
	}
	if args[0] == "node" && len(args) > 1 && args[1] == "--input-type=module" {
		if runner.exportErr != nil {
			return nil, runner.exportErr
		}
		encoded, _ := json.Marshal(runner.exports)
		if runner.cancelAfterKitRead != nil {
			runner.cancelAfterKitRead()
		}
		return encoded, nil
	}
	if args[0] == "npx" && hasComponentTestValue(args, "eslint") {
		runner.lintRan = true
		runner.lintArgs = append([]string(nil), args...)
		edits, lintErr := runner.lintEdits, runner.lintErr
		if hasComponentTestValue(args, "--fix") {
			if runner.checkEdits != nil {
				// Only the check pass fails when a person's edit is simulated.
				lintErr = nil
			}
		} else {
			edits = runner.checkEdits
		}
		for relative, contents := range edits {
			if err := runner.filesystem.WriteFile(filepath.Join(directory, filepath.FromSlash(relative)), contents, fsx.FilePerm); err != nil {
				return nil, err
			}
		}
		return nil, lintErr
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if args[0] == "npx" {
		runner.addArgs = append([]string(nil), args...)
		runner.addCalls = append(runner.addCalls, append([]string(nil), args...))
		runner.addEnv = append([]string(nil), env...)
		if !strings.Contains(strings.Join(args, " "), "shadcn@"+shadcnVersion) {
			return nil, errors.New("wrong shadcn version")
		}
		popover := "import * as React from 'react'\nimport { Popover } from '@radix-ui/react-popover'\nimport { cn } from '@/lib/utils'\nexport function PopoverTrigger(props: React.ComponentProps<'button'>) { return <button className={cn('x')} {...props} /> }\n"
		if runner.transitiveButton && hasComponentTestValue(args, "popover") {
			popover = "import { Button } from '@/components/ui/button'\nexport function PopoverTrigger() { return <Button /> }\n"
		}
		if err := runner.filesystem.WriteFile(filepath.Join(directory, "src/components/ui/popover.tsx"), []byte(popover), fsx.FilePerm); err != nil {
			return nil, err
		}
		if runner.transitiveButton && hasComponentTestValue(args, "button") {
			if err := runner.filesystem.WriteFile(filepath.Join(directory, "src/components/ui/button.tsx"), []byte("export function Button() { return <button /> }\n"), fsx.FilePerm); err != nil {
				return nil, err
			}
		}
		if err := runner.filesystem.WriteFile(filepath.Join(directory, "node_modules/@radix-ui/react-popover/package.json"), []byte(`{"version":"1.1.4"}`), fsx.FilePerm); err != nil {
			return nil, err
		}
		if runner.changeTheme {
			if err := runner.filesystem.WriteFile(filepath.Join(directory, "src/styles/theme.css"), []byte("overwritten\n"), fsx.FilePerm); err != nil {
				return nil, err
			}
		}
		if runner.changeConfiguredTheme {
			if err := runner.filesystem.WriteFile(filepath.Join(directory, "src/styles/custom.css"), []byte("overwritten\n"), fsx.FilePerm); err != nil {
				return nil, err
			}
		}
		for relative, contents := range runner.cssMutations {
			if err := runner.filesystem.WriteFile(filepath.Join(directory, filepath.FromSlash(relative)), []byte(contents), fsx.FilePerm); err != nil {
				return nil, err
			}
		}
		if runner.createEmptyDir {
			if err := runner.filesystem.MkdirAll(filepath.Join(directory, "src/components/ui/empty-only"), fsx.DirPerm); err != nil {
				return nil, err
			}
		}
		return nil, nil
	}
	if args[0] == "npm" {
		runner.installRan = true
		if hasComponentTestValue(args, "--save-exact") {
			runner.installExactRan = true
		}
		if !hasComponentTestValue(args, "--ignore-scripts") {
			return nil, errors.New("npm install scripts were not disabled")
		}
		return nil, runner.filesystem.WriteFile(filepath.Join(directory, "package-lock.json"), []byte(`{"packages":{"node_modules/@radix-ui/react-popover":{"version":"1.1.4"},"node_modules/react":{"version":"19.3.1"},"node_modules/clsx":{"version":"2.1.1"},"node_modules/tailwind-merge":{"version":"3.7.1"}}}`), fsx.FilePerm)
	}
	return nil, errors.New("unexpected command: " + strings.Join(args, " "))
}

type componentTestFS struct {
	*fsx.MockFileSystem
	directories map[string]bool
}

func newComponentTestFS(root string) *componentTestFS {
	filesystem := &componentTestFS{MockFileSystem: &fsx.MockFileSystem{Files: componentTestFiles(root)}, directories: make(map[string]bool)}
	for path := range filesystem.Files {
		filesystem.addParents(filepath.Dir(path))
	}
	filesystem.Files[filepath.Join(root, "node_modules/eslint/bin/eslint.js")] = []byte("eslint")
	filesystem.Files[filepath.Join(root, "node_modules/react/package.json")] = []byte(`{"version":"19.3.1"}`)
	filesystem.Files[filepath.Join(root, "node_modules/clsx/package.json")] = []byte(`{"version":"2.1.1"}`)
	filesystem.Files[filepath.Join(root, "node_modules/tailwind-merge/package.json")] = []byte(`{"version":"3.7.1"}`)
	return filesystem
}

func componentTestFiles(root string) map[string][]byte {
	return map[string][]byte{
		filepath.Join(root, "package.json"):                                      []byte(`{"name":"dashboard","dependencies":{"react":"19.3.1","react-dom":"19.3.1","clsx":"2.1.1","tailwind-merge":"3.7.1"}}`),
		filepath.Join(root, "src/styles/theme.css"):                              []byte("@import 'brand';\n"),
		filepath.Join(root, "vite.config.ts"):                                    []byte("import { defineConfig } from 'vite'\nexport default defineConfig({\n  plugins: [],\n})\n"),
		filepath.Join(root, "vitest.config.ts"):                                  []byte("import { defineConfig } from 'vitest/config'\nexport default defineConfig({\n  test: { environment: 'happy-dom' },\n})\n"),
		filepath.Join(root, "tsconfig.json"):                                     []byte(`{"compilerOptions":{"strict":true}}`),
		filepath.Join(root, "src/App.tsx"):                                       []byte("export default function App() { return null }\n"),
		filepath.Join(root, "node_modules/eslint/bin/eslint.js"):                 []byte("eslint"),
		filepath.Join(root, "node_modules/react/package.json"):                   []byte(`{"version":"19.3.1"}`),
		filepath.Join(root, "node_modules/clsx/package.json"):                    []byte(`{"version":"2.1.1"}`),
		filepath.Join(root, "node_modules/tailwind-merge/package.json"):          []byte(`{"version":"3.7.1"}`),
		filepath.Join(root, "node_modules/@radix-ui/react-popover/package.json"): []byte(`{"version":"1.1.4"}`),
	}
}

func cloneComponentTestFiles(files map[string][]byte) map[string][]byte {
	copy := make(map[string][]byte, len(files))
	for path, contents := range files {
		copy[path] = append([]byte(nil), contents...)
	}
	return copy
}

func (filesystem *componentTestFS) Stat(name string) (fs.FileInfo, error) {
	if info, err := filesystem.MockFileSystem.Stat(name); err == nil {
		return info, nil
	}
	if filesystem.directories[filepath.Clean(name)] {
		return componentTestFileInfo{name: filepath.Base(name), dir: true}, nil
	}
	for path := range filesystem.Files {
		if strings.HasPrefix(filepath.Clean(path), filepath.Clean(name)+string(filepath.Separator)) {
			return componentTestFileInfo{name: filepath.Base(name), dir: true}, nil
		}
	}
	return nil, os.ErrNotExist
}

func (filesystem *componentTestFS) MkdirAll(path string, perm os.FileMode) error {
	if err := filesystem.MockFileSystem.MkdirAll(path, perm); err != nil {
		return err
	}
	filesystem.addParents(filepath.Clean(path))
	return nil
}

func (filesystem *componentTestFS) WriteFile(path string, data []byte, perm os.FileMode) error {
	if err := filesystem.MockFileSystem.WriteFile(path, data, perm); err != nil {
		return err
	}
	filesystem.addParents(filepath.Dir(filepath.Clean(path)))
	return nil
}

func (filesystem *componentTestFS) Remove(path string) error {
	path = filepath.Clean(path)
	if _, exists := filesystem.Files[path]; exists {
		return filesystem.MockFileSystem.Remove(path)
	}
	if filesystem.directories[path] {
		for file := range filesystem.Files {
			if strings.HasPrefix(filepath.Clean(file), path+string(filepath.Separator)) {
				return errors.New("directory not empty")
			}
		}
		for directory := range filesystem.directories {
			if strings.HasPrefix(directory, path+string(filepath.Separator)) {
				return errors.New("directory not empty")
			}
		}
		delete(filesystem.directories, path)
	}
	return nil
}

func (filesystem *componentTestFS) addParents(directory string) {
	for directory != "." && directory != string(filepath.Separator) {
		filesystem.directories[directory] = true
		parent := filepath.Dir(directory)
		if parent == directory {
			return
		}
		directory = parent
	}
}

func (filesystem *componentTestFS) ReadDir(name string) ([]os.DirEntry, error) {
	name = filepath.Clean(name)
	entries := make(map[string]bool)
	for path := range filesystem.Files {
		relative, err := filepath.Rel(name, filepath.Clean(path))
		if err != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			continue
		}
		parts := strings.Split(relative, string(filepath.Separator))
		entries[parts[0]] = len(parts) > 1
	}
	for directory := range filesystem.directories {
		relative, err := filepath.Rel(name, filepath.Clean(directory))
		if err != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			continue
		}
		parts := strings.Split(relative, string(filepath.Separator))
		entries[parts[0]] = true
	}
	result := make([]os.DirEntry, 0, len(entries))
	for name, directory := range entries {
		result = append(result, componentTestDirEntry{name: name, dir: directory})
	}
	return result, nil
}

type componentTestFileInfo struct {
	name string
	dir  bool
}

func (info componentTestFileInfo) Name() string { return info.name }
func (info componentTestFileInfo) Size() int64  { return 0 }
func (info componentTestFileInfo) Mode() os.FileMode {
	if info.dir {
		return os.ModeDir | fsx.DirPerm
	}
	return fsx.FilePerm
}
func (info componentTestFileInfo) ModTime() time.Time { return time.Time{} }
func (info componentTestFileInfo) IsDir() bool        { return info.dir }
func (info componentTestFileInfo) Sys() any           { return nil }

type componentTestDirEntry struct {
	name string
	dir  bool
}

func (entry componentTestDirEntry) Name() string { return entry.name }
func (entry componentTestDirEntry) IsDir() bool  { return entry.dir }
func (entry componentTestDirEntry) Type() fs.FileMode {
	if entry.dir {
		return fs.ModeDir
	}
	return 0
}
func (entry componentTestDirEntry) Info() (fs.FileInfo, error) {
	return componentTestFileInfo(entry), nil
}

func changedTestFiles(got, want map[string][]byte) []string {
	changed := make([]string, 0)
	for name, contents := range got {
		if old, ok := want[name]; !ok || string(old) != string(contents) {
			changed = append(changed, name)
		}
	}
	for name := range want {
		if _, ok := got[name]; !ok {
			changed = append(changed, name)
		}
	}
	return changed
}
