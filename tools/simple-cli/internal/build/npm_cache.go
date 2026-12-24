package build

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"simple-cli/internal/fsx"
	"simple-cli/internal/home"
)

const (
	// clonedInstallPrefix marks an install note written while the shared macOS
	// package cache is enabled. Notes written before this change carry only the
	// hex digest, so on a Mac with the cache enabled they count as stale once
	// and the next build replaces the unshared folder with an APFS clone.
	clonedInstallPrefix = "cloned\n"

	npmCacheMaxAge = 21 * 24 * time.Hour
)

var (
	npmCacheGOOS  = runtime.GOOS
	npmCacheNow   = time.Now
	npmCacheLocks sync.Map

	npmToolVersionsFunc = sync.OnceValue(func() string {
		nodeOut, err := exec.Command("node", "--version").Output()
		if err != nil {
			return ""
		}
		npmOut, err := exec.Command("npm", "--version").Output()
		if err != nil {
			return ""
		}
		nodeVer := strings.TrimSpace(string(nodeOut))
		npmVer := strings.TrimSpace(string(npmOut))
		if nodeVer == "" || npmVer == "" {
			return ""
		}
		return nodeVer + "\n" + npmVer
	})
)

func npmCacheActive() bool {
	return npmCacheGOOS == "darwin" && os.Getenv("SIMPLE_NO_NPM_CACHE") != "1"
}

func npmCacheKey(fsys fsx.FileSystem, dir string) (string, error) {
	versions := npmToolVersionsFunc()
	if versions == "" {
		return "", errors.New("node or npm version unavailable")
	}

	rawPkg, err := fsys.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return "", err
	}
	var manifest map[string]any
	if err := json.Unmarshal(bytes.TrimPrefix(rawPkg, []byte("\xef\xbb\xbf")), &manifest); err != nil {
		return "", err
	}
	delete(manifest, "name")
	delete(manifest, "version")
	delete(manifest, "description")
	delete(manifest, "scripts")
	manifestBytes, err := json.Marshal(manifest)
	if err != nil {
		return "", err
	}

	rawLock, err := fsys.ReadFile(filepath.Join(dir, "package-lock.json"))
	if err != nil {
		return "", err
	}
	var lock map[string]any
	if err := json.Unmarshal(bytes.TrimPrefix(rawLock, []byte("\xef\xbb\xbf")), &lock); err != nil {
		return "", err
	}
	delete(lock, "name")
	delete(lock, "version")
	if pkgs, ok := lock["packages"].(map[string]any); ok {
		if root, ok := pkgs[""].(map[string]any); ok {
			delete(root, "name")
			delete(root, "version")
		}
	}
	lockBytes, err := json.Marshal(lock)
	if err != nil {
		return "", err
	}

	digest := sha256.New()
	digest.Write(fmt.Appendf(nil, "manifest %d\n", len(manifestBytes)))
	digest.Write(manifestBytes)
	digest.Write(fmt.Appendf(nil, "\nlock %d\n", len(lockBytes)))
	digest.Write(lockBytes)

	npmrc, err := fsys.ReadFile(filepath.Join(dir, ".npmrc"))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		digest.Write([]byte("\nnpmrc absent\n"))
	case err != nil:
		return "", err
	default:
		digest.Write(fmt.Appendf(nil, "\nnpmrc %d\n", len(npmrc)))
		digest.Write(npmrc)
	}

	digest.Write(fmt.Appendf(nil, "\nenv %s %s\n", runtime.GOARCH, versions))
	return hex.EncodeToString(digest.Sum(nil)), nil
}

func npmCacheEntry(fsys fsx.FileSystem, dir string, lockedInstall bool) (string, string) {
	if !lockedInstall || !npmCacheActive() {
		return "", ""
	}
	homeDir, err := home.Dir()
	if err != nil || homeDir == "" {
		return "", ""
	}
	key, err := npmCacheKey(fsys, dir)
	if err != nil {
		return "", ""
	}
	cacheRoot := filepath.Join(homeDir, ".simple", "cache", "npm")
	return cacheRoot, filepath.Join(cacheRoot, key)
}

func lockNpmCacheKey(key string) func() {
	actual, _ := npmCacheLocks.LoadOrStore(key, &sync.Mutex{})
	mu := actual.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// evictNpmCacheEntry renames entryDir to a .tmp-* sibling before removing its
// files, so a live entry is always whole even if deletion is interrupted.
func evictNpmCacheEntry(cacheRoot, entryDir string) {
	tmpDir, err := os.MkdirTemp(cacheRoot, ".tmp-*")
	if err != nil {
		return
	}
	_ = os.Remove(tmpDir)
	if err := os.Rename(entryDir, tmpDir); err != nil {
		return
	}
	_ = os.RemoveAll(tmpDir)
}

func restoreFromNpmCache(ctx context.Context, fsys fsx.FileSystem, dir, cacheRoot, entryDir string) (bool, error) {
	cachedModules := filepath.Join(entryDir, "node_modules")
	info, err := os.Lstat(cachedModules)
	if err != nil || !info.IsDir() {
		return false, nil
	}

	targetModules := filepath.Join(dir, "node_modules")
	if err := os.RemoveAll(targetModules); err != nil {
		return false, nil
	}
	// Clone files via APFS copy-on-write (-c) while preserving symlinks and
	// executable modes (-a); never symlink or hardlink into the shared cache.
	if err := exec.CommandContext(ctx, "/bin/cp", "-ac", cachedModules, targetModules).Run(); err != nil {
		_ = os.RemoveAll(targetModules)
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return false, nil
	}
	if PackagesMissing(fsys, dir) {
		_ = os.RemoveAll(targetModules)
		evictNpmCacheEntry(cacheRoot, entryDir)
		return false, nil
	}
	if err := RecordInstall(fsys, dir); err != nil {
		_ = os.RemoveAll(targetModules)
		return false, nil
	}
	now := npmCacheNow()
	_ = os.Chtimes(entryDir, now, now)
	return true, nil
}

func saveToNpmCache(ctx context.Context, fsys fsx.FileSystem, dir, cacheRoot, entryDir string) {
	if PackagesMissing(fsys, dir) {
		return
	}
	srcModules := filepath.Join(dir, "node_modules")
	if _, err := os.Stat(filepath.Join(srcModules, ".package-lock.json")); err != nil {
		return
	}
	if err := os.MkdirAll(cacheRoot, fsx.DirPerm); err != nil {
		return
	}
	sweepNpmCache(cacheRoot, npmCacheNow())

	tmpDir, err := os.MkdirTemp(cacheRoot, ".tmp-*")
	if err != nil {
		return
	}
	tmpModules := filepath.Join(tmpDir, "node_modules")
	if err := exec.CommandContext(ctx, "/bin/cp", "-ac", srcModules, tmpModules).Run(); err != nil {
		_ = os.RemoveAll(tmpDir)
		return
	}
	// Never store .simple-install in the shared copy: a copy interrupted mid-way
	// must not carry a valid install note into the destination.
	_ = os.Remove(filepath.Join(tmpModules, installNote))
	if err := os.Rename(tmpDir, entryDir); err != nil {
		_ = os.RemoveAll(tmpDir)
	}
}

func sweepNpmCache(cacheRoot string, now time.Time) {
	entries, err := os.ReadDir(cacheRoot)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		entryPath := filepath.Join(cacheRoot, name)
		if strings.HasPrefix(name, ".tmp-") {
			if info, err := entry.Info(); err == nil && now.Sub(info.ModTime()) > time.Hour {
				_ = os.RemoveAll(entryPath)
			}
			continue
		}
		if info, err := entry.Info(); err == nil && now.Sub(info.ModTime()) > npmCacheMaxAge {
			evictNpmCacheEntry(cacheRoot, entryPath)
		}
	}
}
