package sourcedump

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeTree writes each file under root, creating folders as needed.
func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// decode reads a dump back the way the platform will.
func decode(t *testing.T, data []byte) Dump {
	t.Helper()
	var d Dump
	if err := json.Unmarshal(data, &d); err != nil {
		t.Fatalf("the dump is not JSON: %v\n%s", err, data)
	}
	return d
}

func reasons(d Dump) map[string]string {
	out := map[string]string{}
	for _, s := range d.Incomplete {
		out[s.Path] = s.Reason
	}
	return out
}

func newApp(t *testing.T) (app, action string) {
	t.Helper()
	app = t.TempDir()
	action = filepath.Join(app, "actions", "greet")
	return app, action
}

func TestCollect_KeepsExactBytesAndNamesSharedFilesFromTheActionFolder(t *testing.T) {
	app, action := newApp(t)
	content := "export const x = '<a & b>'\r\n\tconst é = \"\\u0000\"\n"
	writeTree(t, app, map[string]string{
		"actions/greet/src/index.ts": content,
		"shared/x.ts":                "export const y = 1\n",
	})

	d, err := Collect(app, action, "src/index.ts", []string{
		filepath.Join(action, "src", "index.ts"),
		filepath.Join(app, "shared", "x.ts"),
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := d.JSON()
	if err != nil {
		t.Fatal(err)
	}

	got := decode(t, data)
	if got.Format != 1 || got.Action != "greet" || got.Entry != "src/index.ts" {
		t.Fatalf("header = %d %q %q", got.Format, got.Action, got.Entry)
	}
	if got.Files["src/index.ts"] != content {
		t.Fatalf("content changed: %q", got.Files["src/index.ts"])
	}
	if _, ok := got.Files["../../shared/x.ts"]; !ok {
		t.Fatalf("shared file missing: %v", got.Files)
	}
	if len(got.Incomplete) != 0 {
		t.Fatalf("incomplete = %v", got.Incomplete)
	}
	if !bytes.HasPrefix(data, []byte(`{"action":"greet","entry":"src/index.ts","files":{"../../shared/x.ts"`)) {
		t.Fatalf("keys are not sorted: %s", data)
	}
}

func TestCollect_EmptyDumpHasEmptyListsNotNull(t *testing.T) {
	app, action := newApp(t)
	if err := os.MkdirAll(action, 0o755); err != nil {
		t.Fatal(err)
	}
	d, err := Collect(app, action, "src/index.ts", nil)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := d.JSON()
	if !strings.Contains(string(data), `"files":{}`) || !strings.Contains(string(data), `"incomplete":[]`) {
		t.Fatalf("dump = %s", data)
	}
}

func TestCollect_RefusesAndListsWhatItMayNotCarry(t *testing.T) {
	app, action := newApp(t)
	writeTree(t, app, map[string]string{
		"actions/greet/src/index.ts":       "ok\n",
		"actions/greet/src/index.test.ts":  "test\n",
		"actions/greet/src/a.spec.js":      "test\n",
		"actions/greet/main_test.go":       "package main\n",
		"actions/greet/__tests__/x.ts":     "x\n",
		"actions/greet/tests/helpers.ts":   "x\n",
		"actions/greet/test/setup.ts":      "x\n",
		"actions/greet/testdata/in.json":   "{}\n",
		"actions/greet/src/__mocks__/m.ts": "x\n",
		"actions/greet/fixtures/f.json":    "{}\n",
		"actions/greet/e2e/run.ts":         "x\n",
		"actions/greet/.env":               "SECRET=1\n",
		"actions/greet/.env.local":         "SECRET=1\n",
		"actions/greet/server.pem":         "pem\n",
		"actions/greet/credentials.json":   "{}\n",
		"actions/greet/id_rsa":             "key\n",
		"actions/greet/package-lock.json":  "{}\n",
		"actions/greet/Cargo.lock":         "lock\n",
		"actions/greet/go.sum":             "sum\n",
		"actions/greet/blob.bin":           "a\x00b",
		"actions/greet/latin1.txt":         "caf\xe9",
		// Dependency and output folders are left out without a word.
		"actions/greet/node_modules/pkg/index.js": "dep\n",
		"actions/greet/build/bundle.sync.js":      "out\n",
		"actions/greet/target/release/x.rs":       "out\n",
		"vendor/example.com/dep/dep.go":           "package dep\n",
		"build/app.js":                            "out\n",
		// So are package stores kept inside the app.
		"actions/greet/.cargo/registry/src/idx/serde-1.0.0/src/lib.rs": "dep\n",
		"actions/greet/.cargo/git/checkouts/x/src/lib.rs":              "dep\n",
		"actions/greet/.rustup/toolchains/x/lib/rustlib/src/lib.rs":    "dep\n",
		"crates/money/vendor/serde/src/lib.rs":                         "dep\n",
		"go/pkg/mod/example.com/dep@v1.0.0/dep.go":                     "package dep\n",
		// Deeper down, an output folder's name is the app's own code.
		"internal/build/build.go":       "package build\n",
		"actions/greet/src/output/x.ts": "ok\n",
	})
	var candidates []string
	_ = filepath.WalkDir(app, func(path string, e os.DirEntry, err error) error {
		if err == nil && !e.IsDir() {
			candidates = append(candidates, path)
		}
		return nil
	})
	// Something that does not exist is unresolved.
	candidates = append(candidates, filepath.Join(action, "src", "gone.ts"))

	d, err := Collect(app, action, "src/index.ts", candidates)
	if err != nil {
		t.Fatal(err)
	}

	if len(d.Files) != 3 || d.Files["src/index.ts"] != "ok\n" ||
		d.Files["src/output/x.ts"] != "ok\n" || d.Files["../../internal/build/build.go"] != "package build\n" {
		t.Fatalf("files = %v", d.Files)
	}
	want := map[string]string{
		"src/index.test.ts":  "excluded",
		"src/a.spec.js":      "excluded",
		"main_test.go":       "excluded",
		"__tests__/x.ts":     "excluded",
		"tests/helpers.ts":   "excluded",
		"test/setup.ts":      "excluded",
		"testdata/in.json":   "excluded",
		"src/__mocks__/m.ts": "excluded",
		"fixtures/f.json":    "excluded",
		"e2e/run.ts":         "excluded",
		".env":               "excluded",
		".env.local":         "excluded",
		"server.pem":         "excluded",
		"credentials.json":   "excluded",
		"id_rsa":             "excluded",
		"package-lock.json":  "excluded",
		"Cargo.lock":         "excluded",
		"go.sum":             "excluded",
		"blob.bin":           "not_text",
		"latin1.txt":         "not_text",
		"src/gone.ts":        "unresolved",
	}
	got := reasons(*d)
	if len(got) != len(want) {
		t.Fatalf("incomplete = %v", got)
	}
	for path, reason := range want {
		if got[path] != reason {
			t.Errorf("%s: reason %q, want %q", path, got[path], reason)
		}
	}
}

func TestCollect_Caps(t *testing.T) {
	app, action := newApp(t)
	big := strings.Repeat("a", MaxFileBytes+1)
	fill := strings.Repeat("b", MaxFileBytes)
	files := map[string]string{
		"actions/greet/src/index.ts": "entry\n",
		"actions/greet/src/big.ts":   big,
	}
	// Nine files at the per-file cap pass it, and together pass the per-action
	// cap: the ninth in path order is the one left out.
	for i := range 9 {
		files["actions/greet/src/f"+string(rune('0'+i))+".ts"] = fill
	}
	writeTree(t, app, files)

	var candidates []string
	for rel := range files {
		candidates = append(candidates, filepath.Join(app, filepath.FromSlash(rel)))
	}
	d, err := Collect(app, action, "src/index.ts", candidates)
	if err != nil {
		t.Fatal(err)
	}
	got := reasons(*d)
	if got["src/big.ts"] != "too_large" {
		t.Fatalf("per-file cap: %v", got)
	}
	if got["src/f7.ts"] != "too_large" || got["src/f8.ts"] != "too_large" {
		t.Fatalf("per-action cap: %v", got)
	}
	if _, ok := d.Files["src/index.ts"]; !ok {
		t.Fatal("the entry is carried first, whatever the cap")
	}
	total := 0
	for _, c := range d.Files {
		total += len(c)
	}
	if total > MaxTotalBytes {
		t.Fatalf("total %d over cap", total)
	}
}

func TestCollect_RefusesSymbolicLinksAndFilesOutsideTheApp(t *testing.T) {
	root := t.TempDir()
	app := filepath.Join(root, "app")
	action := filepath.Join(app, "actions", "greet")
	writeTree(t, root, map[string]string{
		"app/actions/greet/src/index.ts": "ok\n",
		"outside/secret.ts":              "nope\n",
	})
	if err := os.Symlink(filepath.Join(root, "outside", "secret.ts"), filepath.Join(action, "src", "link.ts")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "outside"), filepath.Join(app, "linked")); err != nil {
		t.Fatal(err)
	}

	d, err := Collect(app, action, "src/index.ts", []string{
		filepath.Join(action, "src", "index.ts"),
		filepath.Join(action, "src", "link.ts"),
		filepath.Join(app, "linked", "secret.ts"),
		filepath.Join(root, "outside", "secret.ts"),
	})
	if err != nil {
		t.Fatal(err)
	}
	got := reasons(*d)
	if got["src/link.ts"] != "symlink" || got["../../linked/secret.ts"] != "symlink" {
		t.Fatalf("symlinks: %v", got)
	}
	if got[".../secret.ts"] != "outside_app" {
		t.Fatalf("outside: %v", got)
	}
	for _, c := range d.Files {
		if strings.Contains(c, "nope") {
			t.Fatal("a file outside the app was carried")
		}
	}
}

func TestCollect_IsDeterministic(t *testing.T) {
	app, action := newApp(t)
	writeTree(t, app, map[string]string{
		"actions/greet/src/index.ts": "a\n",
		"actions/greet/src/b.ts":     "b\n",
		"actions/greet/src/c.ts":     "c\n",
		"actions/greet/.env":         "x\n",
		"shared/d.ts":                "d\n",
	})
	in := []string{
		filepath.Join(app, "shared", "d.ts"),
		filepath.Join(action, ".env"),
		filepath.Join(action, "src", "c.ts"),
		filepath.Join(action, "src", "index.ts"),
		filepath.Join(action, "src", "b.ts"),
		filepath.Join(action, "src", "b.ts"),
	}
	first, _ := Collect(app, action, "src/index.ts", in)
	reversed := make([]string, len(in))
	for i, p := range in {
		reversed[len(in)-1-i] = p
	}
	second, _ := Collect(app, action, "src/index.ts", reversed)
	a, _ := first.JSON()
	b, _ := second.JSON()
	if !bytes.Equal(a, b) {
		t.Fatalf("two runs differ:\n%s\n%s", a, b)
	}
}

func TestCollect_ActionFolderLinkedFromOutsideTheAppCarriesTheEntry(t *testing.T) {
	root := t.TempDir()
	app := filepath.Join(root, "app")
	action := filepath.Join(app, "actions", "greet")
	writeTree(t, root, map[string]string{
		"elsewhere/greet/src/index.ts": "ok\n",
		"elsewhere/greet/src/b.ts":     "b\n",
	})
	if err := os.MkdirAll(filepath.Dir(action), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "elsewhere", "greet"), action); err != nil {
		t.Fatal(err)
	}

	d, err := Collect(app, action, "src/index.ts", []string{
		filepath.Join(action, "src", "index.ts"),
		filepath.Join(action, "src", "b.ts"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Files) != 1 || d.Files["src/index.ts"] != "ok\n" {
		t.Fatalf("files = %v", d.Files)
	}
	if got := reasons(*d); len(got) != 1 || got["src/index.ts"] != "unresolved" {
		t.Fatalf("incomplete = %v", got)
	}
}

// Folder rules apply below the action folder, not to its own name.
func TestCollect_ActionFolderNamedLikeASkippedFolderIsCarried(t *testing.T) {
	for _, name := range []string{"vendor", "test", "tests", "e2e", "fixtures"} {
		t.Run(name, func(t *testing.T) {
			app := t.TempDir()
			action := filepath.Join(app, "actions", name)
			writeTree(t, app, map[string]string{
				"actions/" + name + "/main.go":         "package main\n",
				"actions/" + name + "/lib/x.go":        "package lib\n",
				"actions/" + name + "/vendor/dep/d.go": "package dep\n",
				"actions/" + name + "/test/setup.go":   "package test\n",
			})
			candidates := []string{
				filepath.Join(action, "main.go"),
				filepath.Join(action, "lib", "x.go"),
				filepath.Join(action, "vendor", "dep", "d.go"),
				filepath.Join(action, "test", "setup.go"),
			}

			d, err := Collect(app, action, "main.go", candidates)
			if err != nil {
				t.Fatal(err)
			}

			if len(d.Files) != 2 || d.Files["main.go"] == "" || d.Files["lib/x.go"] == "" {
				t.Fatalf("files = %v", d.Files)
			}
			if got := reasons(*d); len(got) != 1 || got["test/setup.go"] != "excluded" {
				t.Fatalf("incomplete = %v", got)
			}
		})
	}
}
