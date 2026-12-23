// Package sourcedump writes the source of one action as a single JSON
// document: the action's own files and the local files they include, byte for
// byte, and a list of every file it chose not to carry and why.
//
// The document is deterministic: the same source gives the same bytes.
package sourcedump

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// Format is the version of the document's shape.
const Format = 1

// Limits on what one dump carries.
const (
	MaxFileBytes  = 512 * 1024
	MaxTotalBytes = 4 * 1024 * 1024
)

// Why a file is not carried.
const (
	ReasonTooLarge   = "too_large"
	ReasonNotText    = "not_text"
	ReasonExcluded   = "excluded"
	ReasonUnresolved = "unresolved"
	ReasonOutsideApp = "outside_app"
	ReasonSymlink    = "symlink"
)

// Dump is one action's source. Fields are in key order, so the encoded
// document has every key sorted.
//
// A file in the app is named by its path relative to the action folder, so a
// file beside the action folder is `../../shared/x.ts` for an action two
// folders deep. Such a path never climbs above the app folder. A file outside
// the app is never carried; it is listed as `.../` and its file name alone,
// so no folder outside the app is ever named.
type Dump struct {
	Action     string            `json:"action"`
	Entry      string            `json:"entry"`
	Files      map[string]string `json:"files"`
	Format     int               `json:"format"`
	Incomplete []Skipped         `json:"incomplete"`
}

// Skipped is a file the dump does not carry.
type Skipped struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// Files in dependency and output folders are left out without being listed:
// they are not the app's own source.
//
// skippedAnywhere are such folders wherever they sit: installed or vendored
// packages and git's own data.
var skippedAnywhere = map[string]bool{"node_modules": true, "vendor": true, ".git": true}

// outputDirs are such folders only directly under the app or the action
// folder, where tools write them. Deeper down, a folder of the same name is
// the app's own code, such as a Go package internal/build.
var outputDirs = map[string]bool{
	"target": true, "build": true, "dist": true,
	"out": true, "output": true, "coverage": true,
}

// testDirs hold tests, which are never carried.
var testDirs = map[string]bool{
	"__tests__": true, "tests": true, "test": true, "testdata": true,
	"__mocks__": true, "fixtures": true, "e2e": true,
}

var lockFiles = map[string]bool{
	"package-lock.json": true, "npm-shrinkwrap.json": true, "pnpm-lock.yaml": true,
	"yarn.lock": true, "bun.lockb": true, "bun.lock": true, "Cargo.lock": true,
	"go.sum": true, "go.work.sum": true,
}

var (
	testFile       = regexp.MustCompile(`(_test\.go|\.(test|spec)\.[^./]+)$`)
	credentialFile = regexp.MustCompile(`(?i)^(\.env.*|\.npmrc|\.netrc|\.pgpass|id_[a-z0-9]+|(secrets?|credentials?)(\..*)?|.*\.(pem|key|p12|pfx|crt|cer|jks|keystore))$`)
)

// Collect reads the candidate files of the action at actionDir, inside the app
// at appDir, into a dump. entry is the action's entry file, relative to
// actionDir. Candidates are absolute paths; their order does not matter, and
// the entry is always read first so the per-action cap never leaves it out.
func Collect(appDir, actionDir, entry string, candidates []string) (*Dump, error) {
	d := &Dump{
		Action:     filepath.Base(actionDir),
		Entry:      entry,
		Files:      map[string]string{},
		Format:     Format,
		Incomplete: []Skipped{},
	}

	r, err := newResolver(appDir, actionDir)
	if errors.Is(err, errActionOutsideApp) {
		// The action folder is a link to a folder outside the app. Its entry is
		// still the action's own; nothing else can be placed in the app.
		if text, reason := read(filepath.Join(actionDir, filepath.FromSlash(entry)), 0); reason == "" {
			d.Files[entry] = text
		}
		d.skip(entry, ReasonUnresolved)
		return d, nil
	}
	if err != nil {
		return nil, err
	}

	paths := map[string]string{} // key -> absolute path
	for _, c := range candidates {
		key, skip := r.place(c)
		switch skip {
		case "":
			paths[key] = c
		case skipSilently:
		default:
			d.skip(key, skip)
		}
	}

	ordered := make([]string, 0, len(paths))
	for key := range paths {
		if key != entry {
			ordered = append(ordered, key)
		}
	}
	slices.Sort(ordered)
	if _, ok := paths[entry]; ok {
		ordered = append([]string{entry}, ordered...)
	}

	total := 0
	for _, key := range ordered {
		text, reason := read(paths[key], total)
		if reason != "" {
			d.skip(key, reason)
			continue
		}
		d.Files[key] = text
		total += len(text)
	}

	d.sortIncomplete()
	return d, nil
}

func (d *Dump) skip(path, reason string) {
	d.Incomplete = append(d.Incomplete, Skipped{Path: path, Reason: reason})
}

// sortIncomplete puts the list in path order, once per path and reason.
func (d *Dump) sortIncomplete() {
	slices.SortFunc(d.Incomplete, func(a, b Skipped) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		return strings.Compare(a.Reason, b.Reason)
	})
	d.Incomplete = slices.Compact(d.Incomplete)
}

// JSON encodes the dump. Text is written as it is, with no HTML escaping, and
// every key is sorted.
func (d *Dump) JSON() ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(d); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// read loads one file if it is small enough, fits in what is left of the
// per-action cap, and is UTF-8 text.
func read(path string, total int) (string, string) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", ReasonUnresolved
	}
	if !info.Mode().IsRegular() {
		return "", ReasonExcluded
	}
	if info.Size() > MaxFileBytes || total+int(info.Size()) > MaxTotalBytes {
		return "", ReasonTooLarge
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", ReasonUnresolved
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return "", ReasonNotText
	}
	return string(data), ""
}

// skipSilently marks a file in a dependency or output folder.
const skipSilently = "-"

// resolver places a candidate path relative to the action folder and decides
// whether it may be read.
type resolver struct {
	app, action         string // as given, made absolute
	appReal, actionReal string // with every symbolic link resolved
	actionInApp         string // the action folder inside the app, with slashes
}

var errActionOutsideApp = errors.New("the action folder is not inside the app folder")

func newResolver(appDir, actionDir string) (*resolver, error) {
	r := &resolver{}
	var err error
	if r.app, err = filepath.Abs(appDir); err != nil {
		return nil, err
	}
	if r.action, err = filepath.Abs(actionDir); err != nil {
		return nil, err
	}
	if r.appReal, err = filepath.EvalSymlinks(r.app); err != nil {
		return nil, err
	}
	if r.actionReal, err = filepath.EvalSymlinks(r.action); err != nil {
		return nil, err
	}
	rel, inside := within(r.appReal, r.actionReal)
	if !inside {
		return nil, errActionOutsideApp
	}
	r.actionInApp = filepath.ToSlash(rel)
	return r, nil
}

// place returns the candidate's key and, when it is not to be read, why.
func (r *resolver) place(candidate string) (string, string) {
	path := filepath.Clean(candidate)

	// The app may be reached through its path as given or its real path; a
	// tool that resolved links on its own reports the second.
	app, action := r.app, r.action
	rel, inside := within(app, path)
	if !inside {
		app, action = r.appReal, r.actionReal
		rel, inside = within(app, path)
	}
	key := keyFor(app, action, path)

	if !inside {
		if isDependencyPath(path) {
			return key, skipSilently
		}
		if real, err := filepath.EvalSymlinks(path); err == nil {
			return keyFor(r.appReal, r.actionReal, real), ReasonOutsideApp
		}
		return key, ReasonOutsideApp
	}

	parts := strings.Split(filepath.ToSlash(rel), "/")
	// Folder rules apply below the action folder: its own name, or a parent's,
	// such as vendor or test, is the app's choice.
	below := 0
	if strings.HasPrefix(filepath.ToSlash(rel)+"/", r.actionInApp+"/") {
		below = strings.Count(r.actionInApp, "/") + 1
	}
	for i := below; i < len(parts)-1; i++ {
		part := parts[i]
		if skippedAnywhere[part] {
			return key, skipSilently
		}
		if outputDirs[part] && (i == 0 || strings.Join(parts[:i], "/") == r.actionInApp) {
			return key, skipSilently
		}
	}
	// A package manager's store kept inside the app, such as a cargo home in
	// .cargo or a cargo vendor folder, holds dependencies too. Only the part
	// below the app is looked at: the app may itself sit under such a name.
	if inDependencyStore("/" + strings.Join(parts[below:], "/")) {
		return key, skipSilently
	}

	// No folder between the app and the file, nor the file, is a link: a link
	// inside the app can point out of it.
	at := app
	for _, part := range parts {
		at = filepath.Join(at, part)
		info, err := os.Lstat(at)
		if err != nil {
			return key, ReasonUnresolved
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return key, ReasonSymlink
		}
	}
	if real, err := filepath.EvalSymlinks(path); err != nil {
		return key, ReasonUnresolved
	} else if _, ok := within(r.appReal, real); !ok {
		return key, ReasonOutsideApp
	}

	name := parts[len(parts)-1]
	for _, part := range parts[below : len(parts)-1] {
		if testDirs[part] {
			return key, ReasonExcluded
		}
	}
	if lockFiles[name] || testFile.MatchString(name) || credentialFile.MatchString(name) {
		return key, ReasonExcluded
	}
	return key, ""
}

// within reports path relative to base, and whether it is inside base.
func within(base, path string) (string, bool) {
	rel, err := filepath.Rel(base, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", false
	}
	return rel, true
}

// keyFor names a file the way the Dump says: relative to the action folder
// when inside the app, `.../name` when outside it.
func keyFor(app, action, path string) string {
	if _, inside := within(app, path); inside {
		if rel, err := filepath.Rel(action, path); err == nil {
			return filepath.ToSlash(rel)
		}
	}
	return ".../" + filepath.Base(path)
}

// isDependencyPath reports whether a path outside the app belongs to a
// package manager's store or a toolchain: those are dependencies, not source
// left behind.
func isDependencyPath(path string) bool {
	if inDependencyStore(filepath.ToSlash(path)) {
		return true
	}
	for _, env := range []string{"CARGO_HOME", "GOMODCACHE", "GOROOT", "RUSTUP_HOME"} {
		if dir := os.Getenv(env); dir != "" {
			if _, inside := within(dir, path); inside {
				return true
			}
		}
	}
	return false
}

// inDependencyStore reports whether a slash-separated path runs through a
// package manager's or toolchain's store.
func inDependencyStore(path string) bool {
	for _, marker := range []string{"/node_modules/", "/.cargo/registry/", "/.cargo/git/", "/.rustup/", "/pkg/mod/", "/vendor/"} {
		if strings.Contains(path, marker) {
			return true
		}
	}
	return false
}
