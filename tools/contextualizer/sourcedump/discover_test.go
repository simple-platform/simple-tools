package sourcedump

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func build(t *testing.T, req Request) Dump {
	t.Helper()
	data, err := Build(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	return decode(t, data)
}

func keys(d Dump) []string {
	var out []string
	for k := range d.Files {
		out = append(out, k)
	}
	return out
}

func sameKeys(t *testing.T, d Dump, want ...string) {
	t.Helper()
	if len(d.Files) != len(want) {
		t.Fatalf("files = %v, want %v", keys(d), want)
	}
	for _, k := range want {
		if _, ok := d.Files[k]; !ok {
			t.Fatalf("files = %v, want %v", keys(d), want)
		}
	}
}

// stubEsbuild stands in for esbuild and writes the metafile it would write:
// inputs are named relative to its working directory.
func stubEsbuild(t *testing.T, inputs []string, err error) {
	t.Helper()
	orig := runEsbuild
	t.Cleanup(func() { runEsbuild = orig })
	runEsbuild = func(_ context.Context, actionDir, entry, metafile, _ string) error {
		if err != nil {
			return err
		}
		var b strings.Builder
		b.WriteString(`{"inputs":{`)
		for i, in := range inputs {
			if i > 0 {
				b.WriteString(",")
			}
			b.WriteString(`"` + in + `":{"bytes":1,"imports":[]}`)
		}
		b.WriteString(`},"outputs":{}}`)
		return os.WriteFile(metafile, []byte(b.String()), 0o644)
	}
}

func TestBuild_TypeScript_CarriesSharedFilesAndNoPackages(t *testing.T) {
	app, action := newApp(t)
	writeTree(t, app, map[string]string{
		"actions/greet/src/index.ts":                      "import { x } from '../../../shared/x'\nimport pad from 'left-pad'\n",
		"actions/greet/node_modules/left-pad/index.js":    "module.exports = 1\n",
		"actions/greet/node_modules/esbuild/package.json": "{}\n",
		"shared/x.ts": "export const x = 1\n",
	})
	stubEsbuild(t, []string{
		"src/index.ts",
		"../../shared/x.ts",
		"node_modules/left-pad/index.js",
		"<define:__ASYNC_BUILD__>",
	}, nil)

	d := build(t, Request{AppDir: app, ActionDir: action, Language: TypeScript})

	if d.Entry != "src/index.ts" {
		t.Fatalf("entry = %q", d.Entry)
	}
	sameKeys(t, d, "src/index.ts", "../../shared/x.ts")
	if len(d.Incomplete) != 0 {
		t.Fatalf("incomplete = %v", d.Incomplete)
	}
}

func TestBuild_TypeScript_WithoutEsbuildCarriesTheActionFolderAndSaysSo(t *testing.T) {
	app, action := newApp(t)
	writeTree(t, app, map[string]string{
		"actions/greet/index.ts":            "export {}\n",
		"actions/greet/lib/helper.ts":       "export {}\n",
		"actions/greet/node_modules/x/x.js": "dep\n",
		"actions/greet/build/bundle.js":     "out\n",
		"actions/greet/.cache/x/cached.ts":  "cache\n",
		"actions/greet/test/setup.ts":       "test\n",
	})
	stubEsbuild(t, nil, errors.New("esbuild must not run without its package"))

	d := build(t, Request{AppDir: app, ActionDir: action, Language: TypeScript})

	sameKeys(t, d, "index.ts", "lib/helper.ts")
	if got := reasons(d); len(got) != 2 || got["index.ts"] != "unresolved" || got["test/setup.ts"] != "excluded" {
		t.Fatalf("incomplete = %v", got)
	}
}

func TestBuild_Go_CarriesTheAppsPackagesAndNotVendoredOnes(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not on PATH")
	}
	app, action := newApp(t)
	writeTree(t, app, map[string]string{
		"go.mod":                        "module example.com/app\n\ngo 1.22\n\nrequire example.com/dep v1.0.0\n",
		"vendor/modules.txt":            "# example.com/dep v1.0.0\n## explicit\nexample.com/dep\n",
		"vendor/example.com/dep/dep.go": "package dep\n\nfunc D() int { return 1 }\n",
		"internal/calc/calc.go":         "package calc\n\nfunc Add(a, b int) int { return a + b }\n",
		"internal/calc/calc_test.go":    "package calc\n",
		"actions/greet/main.go":         "package main\n\nimport (\n\t\"fmt\"\n\n\t\"example.com/app/internal/calc\"\n\t\"example.com/dep\"\n)\n\nfunc main() { fmt.Println(calc.Add(dep.D(), 1)) }\n",
		"actions/greet/helper.go":       "package main\n",
		// Kept to the platform's target by its name: listed on every machine.
		"actions/greet/target_wasip1.go":         "package main\n",
		"actions/greet/host_darwin.go":           "package main\n",
		"actions/greet/unused/never_imported.go": "package unused\n",
	})

	d := build(t, Request{AppDir: app, ActionDir: action, Language: Go})

	if d.Entry != "main.go" {
		t.Fatalf("entry = %q", d.Entry)
	}
	sameKeys(t, d, "main.go", "helper.go", "target_wasip1.go", "../../internal/calc/calc.go")
	if len(d.Incomplete) != 0 {
		t.Fatalf("incomplete = %v", d.Incomplete)
	}
}

func TestBuild_Rust_CarriesModulesAndPathCratesButNotTheRegistry(t *testing.T) {
	root := t.TempDir()
	app := filepath.Join(root, "my app")
	action := filepath.Join(app, "actions", "greet")
	registry := filepath.Join(root, ".cargo", "registry", "src", "index.crates.io-1", "serde-1.0.0", "src", "lib.rs")
	writeTree(t, root, map[string]string{
		"my app/actions/greet/src/main.rs":                             "mod util;\n",
		"my app/actions/greet/src/util.rs":                             "pub fn u() {}\n",
		"my app/crates/money/src/lib.rs":                               "pub fn m() {}\n",
		".cargo/registry/src/index.crates.io-1/serde-1.0.0/src/lib.rs": "dep\n",
	})
	// Cargo's dep-info file: the module, then every source compiled into it,
	// with spaces in paths escaped by a backslash.
	esc := func(p string) string { return strings.ReplaceAll(p, " ", `\ `) }
	module := filepath.Join(action, "target", "wasm32-wasip1", "release", "greet.wasm")
	depInfo := esc(module) + ": " +
		esc(filepath.Join(action, "src", "main.rs")) + " " +
		esc(filepath.Join(action, "src", "util.rs")) + " \\\n " +
		esc(filepath.Join(app, "crates", "money", "src", "lib.rs")) + " " +
		esc(registry) + "\n\n" +
		esc(filepath.Join(action, "src", "main.rs")) + ":\n"

	d := build(t, Request{AppDir: app, ActionDir: action, Language: Rust, RustDepInfo: [][]byte{[]byte(depInfo)}})

	if d.Entry != "src/main.rs" {
		t.Fatalf("entry = %q", d.Entry)
	}
	sameKeys(t, d, "src/main.rs", "src/util.rs", "../../crates/money/src/lib.rs")
	if len(d.Incomplete) != 0 {
		t.Fatalf("incomplete = %v", d.Incomplete)
	}
}

func TestBuild_Rust_WithoutDepInfoCarriesTheActionFolderAndSaysSo(t *testing.T) {
	app, action := newApp(t)
	writeTree(t, app, map[string]string{
		"actions/greet/src/main.rs": "fn main() {}\n",
		"actions/greet/src/util.rs": "pub fn u() {}\n",
		"actions/greet/target/x.rs": "out\n",
	})

	d := build(t, Request{AppDir: app, ActionDir: action, Language: Rust})

	sameKeys(t, d, "src/main.rs", "src/util.rs")
	if got := reasons(d); got["src/main.rs"] != "unresolved" {
		t.Fatalf("incomplete = %v", got)
	}
}

func TestBuild_TypeScript_CarriesFilesImportedOnlyForTheirTypes(t *testing.T) {
	root := t.TempDir()
	app := filepath.Join(root, "app")
	action := filepath.Join(app, "actions", "greet")
	writeTree(t, root, map[string]string{
		"app/actions/greet/src/index.ts": "import type { Input } from './types.js'\nimport { Shape } from '../../../shared/shape.js'\nimport type { X } from '../../../../outside/x'\n",
		// Compiled beside its source: the import still names types.ts.
		"app/actions/greet/src/types.js":                      "export {}\n",
		"app/actions/greet/src/types.ts":                      "import type { Deep } from './deep'\nexport type Input = { d: Deep }\n",
		"app/actions/greet/src/deep/index.ts":                 "export type Deep = string\n",
		"app/actions/greet/node_modules/esbuild/package.json": "{}\n",
		"app/shared/shape.ts":                                 "export interface Shape { a: string }\n",
		"outside/x.ts":                                        "export type X = 1\n",
	})
	// esbuild drops type-only imports before reading them: it lists the entry.
	stubEsbuild(t, []string{"src/index.ts"}, nil)

	d := build(t, Request{AppDir: app, ActionDir: action, Language: TypeScript})

	sameKeys(t, d, "src/index.ts", "src/types.ts", "src/deep/index.ts", "../../shared/shape.ts")
	if len(d.Incomplete) != 0 {
		t.Fatalf("incomplete = %v", d.Incomplete)
	}
}

func TestBuild_Go_ListsOnlyItsOwnImportsItCannotFindAsUnresolved(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not on PATH")
	}
	app, action := newApp(t)
	writeTree(t, app, map[string]string{
		"go.mod":         "module example.com/app\n\ngo 1.22\n\nrequire (\n\texample.com/dep v1.0.0\n\texample.com/loc v0.0.0\n)\n\nreplace example.com/loc => ./loc\n",
		"loc/go.mod":     "module example.com/loc\n\ngo 1.22\n",
		"loc/money/m.go": "package money\n",
		// A third-party module missing from this machine's module cache is
		// not listed: a machine that has it would list nothing.
		"actions/greet/main.go": "package main\n\nimport (\n\t_ \"example.com/app/missing\"\n\t_ \"example.com/dep\"\n\t_ \"example.com/loc/gone\"\n)\n\nfunc main() {}\n",
	})

	d := build(t, Request{AppDir: app, ActionDir: action, Language: Go})

	sameKeys(t, d, "main.go")
	got := reasons(d)
	if len(got) != 2 || got["example.com/app/missing"] != "unresolved" || got["example.com/loc/gone"] != "unresolved" {
		t.Fatalf("incomplete = %v", got)
	}
}

func TestBuild_Go_IgnoresSettingsSavedWithGoEnv(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not on PATH")
	}
	saved := filepath.Join(t.TempDir(), "env")
	if err := os.WriteFile(saved, []byte("GOFLAGS=-tags=extra\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOENV", saved)
	app, action := newApp(t)
	writeTree(t, app, map[string]string{
		"go.mod":                 "module example.com/app\n\ngo 1.22\n",
		"actions/greet/main.go":  "package main\n\nfunc main() {}\n",
		"actions/greet/extra.go": "//go:build extra\n\npackage main\n",
	})

	d := build(t, Request{AppDir: app, ActionDir: action, Language: Go})

	sameKeys(t, d, "main.go")
}

func TestBuild_Go_ListsLocalModulesReadFromVendorAsUnresolved(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not on PATH")
	}
	app, action := newApp(t)
	writeTree(t, app, map[string]string{
		"go.mod":                            "module example.com/app\n\ngo 1.22\n\nrequire example.com/loc v0.0.0\n\nreplace example.com/loc => ./loc\n",
		"loc/go.mod":                        "module example.com/loc\n\ngo 1.22\n",
		"loc/money/m.go":                    "package money\n\nfunc M() {}\n",
		"vendor/modules.txt":                "# example.com/loc v0.0.0 => ./loc\n## explicit; go 1.22\nexample.com/loc/money\n# example.com/loc => ./loc\n",
		"vendor/example.com/loc/money/m.go": "package money\n\nfunc M() {}\n",
		"actions/greet/main.go":             "package main\n\nimport \"example.com/loc/money\"\n\nfunc main() { money.M() }\n",
	})

	d := build(t, Request{AppDir: app, ActionDir: action, Language: Go})

	sameKeys(t, d, "main.go")
	if got := reasons(d); len(got) != 1 || got["example.com/loc/money"] != "unresolved" {
		t.Fatalf("incomplete = %v", got)
	}
}

func TestBuild_Go_FollowsTheAppsOwnWorkspace(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not on PATH")
	}
	root := t.TempDir()
	app := filepath.Join(root, "app")
	action := filepath.Join(app, "actions", "greet")
	writeTree(t, root, map[string]string{
		"app/go.work":               "go 1.22\n\nuse (\n\t./actions/greet\n\t./lib\n\t../outside\n)\n",
		"app/actions/greet/go.mod":  "module example.com/greet\n\ngo 1.22\n",
		"app/actions/greet/main.go": "package main\n\nimport (\n\t\"example.com/lib/money\"\n\t_ \"example.com/lib/gone\"\n\t\"example.com/out/o\"\n)\n\nfunc main() { money.M(); o.O() }\n",
		"app/lib/go.mod":            "module example.com/lib\n\ngo 1.22\n",
		"app/lib/money/m.go":        "package money\n\nfunc M() {}\n",
		"app/lib/money/m_test.go":   "package money\n",
		"outside/go.mod":            "module example.com/out\n\ngo 1.22\n",
		"outside/o/o.go":            "package o\n\nfunc O() {}\n",
	})

	d := build(t, Request{AppDir: app, ActionDir: action, Language: Go})

	sameKeys(t, d, "main.go", "../../lib/money/m.go")
	got := reasons(d)
	if len(got) != 2 || got["example.com/lib/gone"] != "unresolved" || got[".../o.go"] != "outside_app" {
		t.Fatalf("incomplete = %v", got)
	}
}

func TestBuild_FallbackCarriesOnlyTheLanguagesSourceFiles(t *testing.T) {
	app, action := newApp(t)
	writeTree(t, app, map[string]string{
		"actions/greet/index.ts":             "export {}\n",
		"actions/greet/lib/helper.ts":        "export {}\n",
		"actions/greet/config.json":          "{\"key\":\"k\"}\n",
		"actions/greet/.dev.vars":            "KEY=k\n",
		"actions/greet/.yarnrc.yml":          "npmAuthToken: k\n",
		"actions/greet/prod.tfvars":          "key = \"k\"\n",
		"actions/greet/kubeconfig":           "token: k\n",
		"actions/greet/service-account.json": "{}\n",
		"actions/greet/.git-credentials":     "https://u:k@example.com\n",
		"actions/greet/.eslintrc.js":         "module.exports = {}\n",
		"actions/greet/README.md":            "readme\n",
	})
	stubEsbuild(t, nil, errors.New("esbuild must not run without its package"))

	d := build(t, Request{AppDir: app, ActionDir: action, Language: TypeScript})

	sameKeys(t, d, "index.ts", "lib/helper.ts")
	if got := reasons(d); len(got) != 1 || got["index.ts"] != "unresolved" {
		t.Fatalf("incomplete = %v", got)
	}
}

func TestBuild_Go_CarriesEmbeddedFiles(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not on PATH")
	}
	app, action := newApp(t)
	writeTree(t, app, map[string]string{
		"go.mod":                          "module example.com/app\n\ngo 1.22\n",
		"actions/greet/main.go":           "package main\n\nimport _ \"embed\"\n\n//go:embed prompts/hello.txt\nvar hello string\n\nfunc main() { println(hello) }\n",
		"actions/greet/prompts/hello.txt": "hello\n",
	})

	d := build(t, Request{AppDir: app, ActionDir: action, Language: Go})

	sameKeys(t, d, "main.go", "prompts/hello.txt")
	if len(d.Incomplete) != 0 {
		t.Fatalf("incomplete = %v", d.Incomplete)
	}
}

// The dump resolves the SDK as the real build does, or shared code reaching
// it only through the build's alias would fail here and fall back.
func TestEsbuildArgs_AliasTheSDKAsTheBuildDoes(t *testing.T) {
	args := esbuildArgs("src/index.ts", "meta.json", "out.js")
	if !slices.Contains(args, "--alias:@simpleplatform/sdk=@simpleplatform/sdk") {
		t.Errorf("esbuild arguments %v lack the SDK alias", args)
	}
}
