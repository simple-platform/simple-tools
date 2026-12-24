package build

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"simple-cli/internal/fsx"
)

const cachedDemoLock = `{"name":"demo","version":"1.0.0","lockfileVersion":3,"packages":{"":{"name":"demo","version":"1.0.0","dependencies":{"is-number":"7.0.0"}},"node_modules/is-number":{"version":"7.0.0"}}}`

func stubNpmCI(t *testing.T, runs *atomic.Int32) {
	t.Helper()
	original := ExecCommandFunc
	ExecCommandFunc = func(string, ...string) *exec.Cmd {
		runs.Add(1)
		script := "mkdir -p node_modules/is-number node_modules/.bin && printf 'module.exports = 1\\n' > node_modules/is-number/index.js && printf '#!/bin/sh\\necho ok\\n' > node_modules/is-number/cli.sh && chmod 0755 node_modules/is-number/cli.sh && ln -s ../is-number/cli.sh node_modules/.bin/demo-cli && cp package-lock.json node_modules/.package-lock.json"
		return exec.Command("/bin/sh", "-c", script)
	}
	t.Cleanup(func() { ExecCommandFunc = original })
}

func TestEnsureDependencies_ClonesCachedPackagesWithoutLinking(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("APFS package cache runs on darwin")
	}
	homeDir := t.TempDir()
	t.Setenv("SIMPLE_CLI_HOME", homeDir)
	t.Setenv("SIMPLE_NO_NPM_CACHE", "")

	var runs atomic.Int32
	stubNpmCI(t, &runs)

	makeAction := func(name string) string {
		dir := filepath.Join(t.TempDir(), name)
		writeFile(t, filepath.Join(dir, "package.json"), `{"name":"`+name+`","version":"0.1.0","dependencies":{"is-number":"7.0.0"}}`)
		writeFile(t, filepath.Join(dir, "package-lock.json"), cachedDemoLock)
		return dir
	}

	first := makeAction("first")
	second := makeAction("second")
	third := makeAction("third")

	if err := EnsureDependencies(first); err != nil {
		t.Fatalf("first EnsureDependencies() error = %v", err)
	}
	if err := EnsureDependencies(second); err != nil {
		t.Fatalf("second EnsureDependencies() error = %v", err)
	}
	if got := runs.Load(); got != 1 {
		t.Fatalf("npm ran %d times across two identical package sets, want 1", got)
	}

	// Stored cache entries must never carry .simple-install.
	cacheRoot := filepath.Join(homeDir, ".simple", "cache", "npm")
	entries, err := os.ReadDir(cacheRoot)
	if err != nil || len(entries) != 1 {
		t.Fatalf("cache entries = (%v, %v), want 1 entry", entries, err)
	}
	cachedNote := filepath.Join(cacheRoot, entries[0].Name(), "node_modules", installNote)
	if _, err := os.Stat(cachedNote); !os.IsNotExist(err) {
		t.Errorf("cached copy carried %s (err=%v); want absent", installNote, err)
	}

	// Cloned .bin symlink and executable mode must survive /bin/cp -ac.
	binLink := filepath.Join(second, "node_modules", ".bin", "demo-cli")
	linkInfo, err := os.Lstat(binLink)
	if err != nil || linkInfo.Mode()&os.ModeSymlink == 0 {
		t.Errorf(".bin symlink Lstat = (%v, %v), want symlink", linkInfo, err)
	}
	targetInfo, err := os.Stat(binLink)
	if err != nil || targetInfo.Mode()&0o111 == 0 {
		t.Errorf("executable bit lost on cloned script: (%v, %v)", targetInfo, err)
	}

	// Emptying second's node_modules (as a manual npm ci does) must leave the
	// shared cache untouched for third: node_modules must never be a symlink or
	// hardlink into the cache.
	modInfo, err := os.Lstat(filepath.Join(second, "node_modules"))
	if err != nil || !modInfo.IsDir() || modInfo.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("second node_modules Lstat = (%v, %v), want real directory", modInfo, err)
	}
	if err := os.RemoveAll(filepath.Join(second, "node_modules")); err != nil {
		t.Fatalf("could not empty second node_modules: %v", err)
	}
	if err := EnsureDependencies(third); err != nil {
		t.Fatalf("third EnsureDependencies() error = %v", err)
	}
	if got := runs.Load(); got != 1 {
		t.Fatalf("npm ran %d times after emptying second, want 1 (cache intact)", got)
	}

	firstStat, err := os.Stat(filepath.Join(first, "node_modules", "is-number", "index.js"))
	if err != nil {
		t.Fatalf("stat first index.js: %v", err)
	}
	thirdStat, err := os.Stat(filepath.Join(third, "node_modules", "is-number", "index.js"))
	if err != nil {
		t.Fatalf("stat third index.js: %v", err)
	}
	if os.SameFile(firstStat, thirdStat) {
		t.Error("cloned files share the same file identity; hardlinks are forbidden")
	}
}

func TestInstalledFromCurrentFiles_SwapsLegacyInstallNoteOnceOnMac(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "package.json"), `{"name":"thing","dependencies":{"is-number":"^7.0.0"}}`)
	writeFile(t, filepath.Join(dir, "package-lock.json"), lockedOne)
	writeFile(t, filepath.Join(dir, "node_modules", "is-number", "index.js"), "1\n")
	writeFile(t, filepath.Join(dir, "node_modules", ".package-lock.json"), lockedOne)

	fsys := fsx.OSFileSystem{}
	legacyNote, err := fingerprint(fsys, dir, noteFiles)
	if err != nil {
		t.Fatalf("fingerprint() error = %v", err)
	}

	origGOOS := npmCacheGOOS
	t.Cleanup(func() { npmCacheGOOS = origGOOS })

	for _, goos := range []string{"linux", "windows"} {
		npmCacheGOOS = goos
		t.Setenv("SIMPLE_NO_NPM_CACHE", "")
		writeFile(t, filepath.Join(dir, "node_modules", installNote), string(legacyNote))
		if !InstalledFromCurrentFiles(fsys, dir) {
			t.Errorf("on %s, legacy install note counted as stale; want current", goos)
		}
	}

	npmCacheGOOS = "darwin"
	writeFile(t, filepath.Join(dir, "node_modules", installNote), string(legacyNote))

	t.Setenv("SIMPLE_NO_NPM_CACHE", "1")
	if !InstalledFromCurrentFiles(fsys, dir) {
		t.Errorf("with SIMPLE_NO_NPM_CACHE=1, legacy install note counted as stale; want current")
	}

	t.Setenv("SIMPLE_NO_NPM_CACHE", "")
	if InstalledFromCurrentFiles(fsys, dir) {
		t.Fatalf("with macOS cache enabled, legacy install note counted as current; want stale once so existing worktree swaps to clone")
	}
	if err := RecordInstall(fsys, dir); err != nil {
		t.Fatalf("RecordInstall() error = %v", err)
	}
	if !InstalledFromCurrentFiles(fsys, dir) {
		t.Errorf("after RecordInstall(), install note still counted as stale; want current")
	}

	// Turning SIMPLE_NO_NPM_CACHE=1 back on must still accept the migrated note.
	t.Setenv("SIMPLE_NO_NPM_CACHE", "1")
	if !InstalledFromCurrentFiles(fsys, dir) {
		t.Errorf("with SIMPLE_NO_NPM_CACHE=1, migrated note counted as stale; want current")
	}
}

func TestNpmCacheKey_Table(t *testing.T) {
	baseFiles := func() map[string]string {
		return map[string]string{
			"/act/package.json":      `{"name":"alpha","version":"1.0.0","description":"first","scripts":{"test":"vitest"},"dependencies":{"is-number":"^7.0.0"}}`,
			"/act/package-lock.json": `{"name":"alpha","version":"1.0.0","lockfileVersion":3,"packages":{"":{"name":"alpha","version":"1.0.0","dependencies":{"is-number":"^7.0.0"}},"node_modules/is-number":{"version":"7.0.0"}}}`,
		}
	}

	origToolVer := npmToolVersionsFunc
	npmToolVersionsFunc = func() string { return "v25.9.0\n11.5.1" }
	t.Cleanup(func() { npmToolVersionsFunc = origToolVer })

	baseKey, err := npmCacheKey(&MockFileSystem{files: baseFiles()}, "/act")
	if err != nil {
		t.Fatalf("base npmCacheKey() error = %v", err)
	}

	cases := []struct {
		name     string
		mutate   func(files map[string]string)
		toolVers string
		wantSame bool
	}{
		{
			name: "different name version description and scripts share key",
			mutate: func(files map[string]string) {
				files["/act/package.json"] = `{"name":"beta","version":"9.9.9","description":"second","scripts":{"build":"tsc"},"dependencies":{"is-number":"^7.0.0"}}`
				files["/act/package-lock.json"] = `{"name":"beta","version":"9.9.9","lockfileVersion":3,"packages":{"":{"name":"beta","version":"9.9.9","dependencies":{"is-number":"^7.0.0"}},"node_modules/is-number":{"version":"7.0.0"}}}`
			},
			wantSame: true,
		},
		{
			name: "hand-edited package.json dependency range misses cache",
			mutate: func(files map[string]string) {
				files["/act/package.json"] = `{"name":"alpha","version":"1.0.0","dependencies":{"is-number":"^6.0.0"}}`
			},
			wantSame: false,
		},
		{
			name: "package.json overrides change key",
			mutate: func(files map[string]string) {
				files["/act/package.json"] = `{"name":"alpha","version":"1.0.0","dependencies":{"is-number":"^7.0.0"},"overrides":{"is-number":"7.0.1"}}`
			},
			wantSame: false,
		},
		{
			name: "adding workspaces field without updating lockfile changes key",
			mutate: func(files map[string]string) {
				files["/act/package.json"] = `{"name":"alpha","version":"1.0.0","workspaces":["packages/*"],"dependencies":{"is-number":"^7.0.0"}}`
			},
			wantSame: false,
		},
		{
			name: ".npmrc presence changes key",
			mutate: func(files map[string]string) {
				files["/act/.npmrc"] = "install-strategy=linked\n"
			},
			wantSame: false,
		},
		{
			name:     "different node or npm version changes key",
			mutate:   func(map[string]string) {},
			toolVers: "v23.11.0\n10.9.2",
			wantSame: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := baseFiles()
			tc.mutate(files)
			if tc.toolVers != "" {
				npmToolVersionsFunc = func() string { return tc.toolVers }
			} else {
				npmToolVersionsFunc = func() string { return "v25.9.0\n11.5.1" }
			}
			got, err := npmCacheKey(&MockFileSystem{files: files}, "/act")
			if err != nil {
				t.Fatalf("npmCacheKey() error = %v", err)
			}
			if (got == baseKey) != tc.wantSame {
				t.Errorf("key equality = %v (%s vs %s), want %v", got == baseKey, got, baseKey, tc.wantSame)
			}
		})
	}
}

// An interrupted deletion must never leave a half-deleted entry at its live
// key path where the next build can clone and trust it.
func TestSweepNpmCache_RenamesEntryBeforeDeletingFiles(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("APFS package cache runs on darwin")
	}
	homeDir := t.TempDir()
	t.Setenv("SIMPLE_CLI_HOME", homeDir)
	t.Setenv("SIMPLE_NO_NPM_CACHE", "")

	clock := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	origNow := npmCacheNow
	npmCacheNow = func() time.Time { return clock }
	t.Cleanup(func() { npmCacheNow = origNow })

	var runs atomic.Int32
	stubNpmCI(t, &runs)

	seed := filepath.Join(t.TempDir(), "seed")
	writeFile(t, filepath.Join(seed, "package.json"), `{"name":"s","dependencies":{"is-number":"7.0.0"}}`)
	writeFile(t, filepath.Join(seed, "package-lock.json"), cachedDemoLock)
	if err := EnsureDependencies(seed); err != nil {
		t.Fatal(err)
	}

	cacheRoot := filepath.Join(homeDir, ".simple", "cache", "npm")
	t.Cleanup(func() {
		_ = filepath.WalkDir(cacheRoot, func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				_ = os.Chmod(p, 0o755)
			}
			return nil
		})
	})

	key, err := npmCacheKey(fsx.OSFileSystem{}, seed)
	if err != nil {
		t.Fatal(err)
	}
	entryDir := filepath.Join(cacheRoot, key)

	// Simulate an interrupted deletion: lockedDir stops RemoveAll partway after
	// sibling index.js has already been unlinked.
	lockedSub := filepath.Join(entryDir, "node_modules", "is-number", "zzz-locked")
	writeFile(t, filepath.Join(lockedSub, "hold.js"), "1\n")
	if err := os.Chmod(lockedSub, 0o500); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(entryDir, clock, clock)

	sweepNpmCache(cacheRoot, clock.Add(25*24*time.Hour))

	next := filepath.Join(t.TempDir(), "next")
	t.Cleanup(func() {
		_ = filepath.WalkDir(next, func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				_ = os.Chmod(p, 0o755)
			}
			return nil
		})
	})
	writeFile(t, filepath.Join(next, "package.json"), `{"name":"n","dependencies":{"is-number":"7.0.0"}}`)
	writeFile(t, filepath.Join(next, "package-lock.json"), cachedDemoLock)
	if err := EnsureDependencies(next); err != nil {
		t.Fatalf("next EnsureDependencies() error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(next, "node_modules", "is-number", "index.js")); err != nil {
		t.Fatalf("next build trusted a half-deleted cache entry: index.js missing (%v)", err)
	}
}

// An incomplete install (e.g. NODE_ENV=production omitting devDependencies)
// must not poison the cache, and an already-corrupted entry must be evicted on
// failed restore without refreshing its mtime so the very next normal build
// repairs the cache.
func TestEnsureDependencies_IncompleteInstallDoesNotPoisonAndBadEntryRepairs(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("APFS package cache runs on darwin")
	}
	homeDir := t.TempDir()
	t.Setenv("SIMPLE_CLI_HOME", homeDir)
	t.Setenv("SIMPLE_NO_NPM_CACHE", "")

	pkg := `{"name":"act","dependencies":{"is-number":"7.0.0"},"devDependencies":{"vitest":"3.2.4"}}`
	lock := `{"lockfileVersion":3,"packages":{"":{"dependencies":{"is-number":"7.0.0"},"devDependencies":{"vitest":"3.2.4"}},"node_modules/is-number":{"version":"7.0.0"},"node_modules/vitest":{"version":"3.2.4"}}}`

	var prodMode atomic.Bool
	var runs atomic.Int32
	original := ExecCommandFunc
	ExecCommandFunc = func(string, ...string) *exec.Cmd {
		runs.Add(1)
		if prodMode.Load() {
			// Simulates NODE_ENV=production: omits devDependencies (vitest).
			return exec.Command("/bin/sh", "-c", "mkdir -p node_modules/is-number && echo 1 > node_modules/is-number/index.js && cp package-lock.json node_modules/.package-lock.json")
		}
		return exec.Command("/bin/sh", "-c", "mkdir -p node_modules/is-number node_modules/vitest && echo 1 > node_modules/is-number/index.js && echo 1 > node_modules/vitest/index.js && cp package-lock.json node_modules/.package-lock.json")
	}
	t.Cleanup(func() { ExecCommandFunc = original })

	makeDir := func(name string) string {
		d := filepath.Join(t.TempDir(), name)
		writeFile(t, filepath.Join(d, "package.json"), pkg)
		writeFile(t, filepath.Join(d, "package-lock.json"), lock)
		return d
	}

	// 1. Incomplete NODE_ENV=production run must not save into the cache.
	prodMode.Store(true)
	d1 := makeDir("d1")
	if err := EnsureDependencies(d1); err != nil {
		t.Fatalf("prod install error = %v", err)
	}
	cacheRoot := filepath.Join(homeDir, ".simple", "cache", "npm")
	key, err := npmCacheKey(fsx.OSFileSystem{}, d1)
	if err != nil {
		t.Fatal(err)
	}
	entryDir := filepath.Join(cacheRoot, key)
	if _, err := os.Stat(entryDir); !os.IsNotExist(err) {
		t.Errorf("incomplete install saved entry %s (err=%v); want not saved", entryDir, err)
	}

	// 2. Even if an incomplete entry already exists on disk, a failed restore
	// must not refresh its mtime and must evict it so the fallback npm ci repairs
	// it for subsequent builds.
	_ = os.RemoveAll(entryDir)
	writeFile(t, filepath.Join(entryDir, "node_modules", "is-number", "index.js"), "1\n")
	oldMtime := time.Now().Add(-5 * 24 * time.Hour).Truncate(time.Second)
	_ = os.Chtimes(entryDir, oldMtime, oldMtime)

	// Hold cacheRoot read-only for one restore call so eviction cannot delete
	// entryDir yet, proving a failed restore does not refresh entryDir's mtime.
	_ = os.Chmod(cacheRoot, 0o500)
	_, _ = restoreFromNpmCache(t.Context(), fsx.OSFileSystem{}, makeDir("probe"), cacheRoot, entryDir)
	_ = os.Chmod(cacheRoot, 0o755)
	if info, err := os.Stat(entryDir); err != nil || !info.ModTime().Equal(oldMtime) {
		t.Errorf("failed restore changed entry mtime: got (%v, %v), want %v", info, err, oldMtime)
	}

	prodMode.Store(false)
	runs.Store(0)
	for _, name := range []string{"d2", "d3", "d4"} {
		if err := EnsureDependencies(makeDir(name)); err != nil {
			t.Fatalf("%s EnsureDependencies() error = %v", name, err)
		}
	}
	if got := runs.Load(); got != 1 {
		t.Fatalf("normal builds ran npm %d times after bad entry, want 1 (self-repaired on d2, cached on d3 & d4)", got)
	}
}

// Linux must keep exact existing behavior and never remove a linked
// node_modules before npm runs.
func TestEnsureDependencies_DoesNotRemoveLinkedNodeModulesOnLinux(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink test uses POSIX sh")
	}
	origGOOS := npmCacheGOOS
	npmCacheGOOS = "linux"
	t.Cleanup(func() { npmCacheGOOS = origGOOS })

	shared := t.TempDir()
	writeFile(t, filepath.Join(shared, "is-number", "index.js"), "1\n")

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "package.json"), `{"name":"thing"}`)
	writeFile(t, filepath.Join(dir, "package-lock.json"), lockedOne)
	if err := os.Symlink(shared, filepath.Join(dir, "node_modules")); err != nil {
		t.Fatal(err)
	}

	original := ExecCommandFunc
	ExecCommandFunc = func(string, ...string) *exec.Cmd {
		return exec.Command("true")
	}
	t.Cleanup(func() { ExecCommandFunc = original })

	if err := EnsureDependencies(dir); err != nil {
		t.Fatalf("EnsureDependencies() error = %v", err)
	}
	info, err := os.Lstat(filepath.Join(dir, "node_modules"))
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("Linux EnsureDependencies removed node_modules symlink: Lstat=(%v, %v)", info, err)
	}
}

// If node --version or npm --version fails, skip the shared cache rather than
// building a key with a blank version.
func TestEnsureDependencies_SkipsCacheWhenToolVersionBlank(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("APFS package cache runs on darwin")
	}
	homeDir := t.TempDir()
	t.Setenv("SIMPLE_CLI_HOME", homeDir)
	t.Setenv("SIMPLE_NO_NPM_CACHE", "")

	origToolVer := npmToolVersionsFunc
	npmToolVersionsFunc = func() string { return "" }
	t.Cleanup(func() { npmToolVersionsFunc = origToolVer })

	var runs atomic.Int32
	stubNpmCI(t, &runs)

	a := filepath.Join(t.TempDir(), "a")
	b := filepath.Join(t.TempDir(), "b")
	for _, d := range []string{a, b} {
		writeFile(t, filepath.Join(d, "package.json"), `{"name":"p","dependencies":{"is-number":"7.0.0"}}`)
		writeFile(t, filepath.Join(d, "package-lock.json"), cachedDemoLock)
		if err := EnsureDependencies(d); err != nil {
			t.Fatalf("EnsureDependencies() error = %v", err)
		}
	}
	if got := runs.Load(); got != 2 {
		t.Errorf("npm ran %d times, want 2 (cache must be skipped)", got)
	}
}

func TestEnsureDependencies_ParallelSameKeyAndGuards(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("APFS package cache runs on darwin")
	}

	t.Run("parallel installs share one npm ci run", func(t *testing.T) {
		homeDir := t.TempDir()
		t.Setenv("SIMPLE_CLI_HOME", homeDir)
		t.Setenv("SIMPLE_NO_NPM_CACHE", "")

		var runs atomic.Int32
		stubNpmCI(t, &runs)

		var wg sync.WaitGroup
		for i := range 6 {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				dir := filepath.Join(t.TempDir(), "act")
				writeFile(t, filepath.Join(dir, "package.json"), `{"name":"p","dependencies":{"is-number":"7.0.0"}}`)
				writeFile(t, filepath.Join(dir, "package-lock.json"), cachedDemoLock)
				if err := EnsureDependencies(dir); err != nil {
					t.Errorf("worker %d error = %v", i, err)
				}
			}(i)
		}
		wg.Wait()
		if got := runs.Load(); got != 1 {
			t.Errorf("parallel npm runs = %d, want 1", got)
		}
	})

	t.Run("unwritable cache falls back to normal npm ci", func(t *testing.T) {
		roHome := filepath.Join(t.TempDir(), "ro")
		if err := os.MkdirAll(roHome, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(roHome, 0o700) })
		t.Setenv("SIMPLE_CLI_HOME", roHome)
		t.Setenv("SIMPLE_NO_NPM_CACHE", "")

		var runs atomic.Int32
		stubNpmCI(t, &runs)

		dir := filepath.Join(t.TempDir(), "act")
		writeFile(t, filepath.Join(dir, "package.json"), `{"name":"p","dependencies":{"is-number":"7.0.0"}}`)
		writeFile(t, filepath.Join(dir, "package-lock.json"), cachedDemoLock)
		if err := EnsureDependencies(dir); err != nil {
			t.Fatalf("EnsureDependencies() with read-only cache home failed: %v", err)
		}
		if runs.Load() != 1 {
			t.Errorf("npm runs = %d, want 1", runs.Load())
		}
	})

	t.Run("hit refreshes mtime while sweep removes entries idle past 21 days", func(t *testing.T) {
		homeDir := t.TempDir()
		t.Setenv("SIMPLE_CLI_HOME", homeDir)
		t.Setenv("SIMPLE_NO_NPM_CACHE", "")

		clock := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
		origNow := npmCacheNow
		npmCacheNow = func() time.Time { return clock }
		t.Cleanup(func() { npmCacheNow = origNow })

		var runs atomic.Int32
		stubNpmCI(t, &runs)

		hotDir := filepath.Join(t.TempDir(), "hot1")
		writeFile(t, filepath.Join(hotDir, "package.json"), `{"name":"h1","dependencies":{"is-number":"7.0.0"}}`)
		writeFile(t, filepath.Join(hotDir, "package-lock.json"), cachedDemoLock)
		if err := EnsureDependencies(hotDir); err != nil {
			t.Fatal(err)
		}

		coldLock := `{"lockfileVersion":3,"packages":{"":{"dependencies":{"is-number":"6.0.0"}},"node_modules/is-number":{"version":"6.0.0"}}}`
		coldDir := filepath.Join(t.TempDir(), "cold1")
		writeFile(t, filepath.Join(coldDir, "package.json"), `{"name":"c1","dependencies":{"is-number":"6.0.0"}}`)
		writeFile(t, filepath.Join(coldDir, "package-lock.json"), coldLock)
		if err := EnsureDependencies(coldDir); err != nil {
			t.Fatal(err)
		}

		cacheRoot := filepath.Join(homeDir, ".simple", "cache", "npm")
		hotKey, _ := npmCacheKey(fsx.OSFileSystem{}, hotDir)
		coldKey, _ := npmCacheKey(fsx.OSFileSystem{}, coldDir)
		oldTime := clock
		_ = os.Chtimes(filepath.Join(cacheRoot, hotKey), oldTime, oldTime)
		_ = os.Chtimes(filepath.Join(cacheRoot, coldKey), oldTime, oldTime)

		// Day 15: hit hotKey so its mtime moves forward.
		clock = clock.Add(15 * 24 * time.Hour)
		hotHit := filepath.Join(t.TempDir(), "hot2")
		writeFile(t, filepath.Join(hotHit, "package.json"), `{"name":"h2","dependencies":{"is-number":"7.0.0"}}`)
		writeFile(t, filepath.Join(hotHit, "package-lock.json"), cachedDemoLock)
		if err := EnsureDependencies(hotHit); err != nil {
			t.Fatal(err)
		}

		// Day 23: coldKey is 23 days idle (>21d), while hotKey was hit 8 days ago.
		clock = clock.Add(8 * 24 * time.Hour)
		thirdLock := `{"lockfileVersion":3,"packages":{"":{"dependencies":{"is-number":"5.0.0"}},"node_modules/is-number":{"version":"5.0.0"}}}`
		missDir := filepath.Join(t.TempDir(), "miss")
		writeFile(t, filepath.Join(missDir, "package.json"), `{"name":"m","dependencies":{"is-number":"5.0.0"}}`)
		writeFile(t, filepath.Join(missDir, "package-lock.json"), thirdLock)
		if err := EnsureDependencies(missDir); err != nil {
			t.Fatal(err)
		}

		if _, err := os.Stat(filepath.Join(cacheRoot, hotKey)); err != nil {
			t.Errorf("hot entry was swept despite Day 15 hit: %v", err)
		}
		if _, err := os.Stat(filepath.Join(cacheRoot, coldKey)); !os.IsNotExist(err) {
			t.Errorf("stale 23-day entry survived sweep (err=%v)", err)
		}
	})
}
