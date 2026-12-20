package sourcedump

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Language is the language an action is written in.
type Language string

// The languages a dump can follow.
const (
	TypeScript Language = "typescript"
	Go         Language = "go"
	Rust       Language = "rust"
)

// Request names the action to dump.
type Request struct {
	AppDir    string
	ActionDir string
	Language  Language
	// RustDepInfo holds the dep-info files cargo wrote beside the action's
	// module, read right after each build: the sync and async builds write
	// the same file. Only Rust reads them.
	RustDepInfo [][]byte
}

// Build writes the dump of one action. The files are the ones the language's
// own build compiled into it: esbuild's list of inputs for TypeScript and
// JavaScript, `go list -deps` for Go, and cargo's dep-info for Rust. When that
// list cannot be had, the action folder's own files are carried instead and
// the entry is listed as unresolved, so a reader knows the dump may miss part
// of the program.
func Build(ctx context.Context, req Request) ([]byte, error) {
	entry, found, err := discover(ctx, req)
	if err != nil {
		found.files, _ = actionFiles(req.ActionDir, req.Language)
		found.files = append(found.files, filepath.Join(req.ActionDir, filepath.FromSlash(entry)))
	}
	d, cerr := Collect(req.AppDir, req.ActionDir, entry, found.files)
	if cerr != nil {
		return nil, cerr
	}
	for _, path := range found.unresolved {
		d.skip(path, ReasonUnresolved)
	}
	if err != nil {
		d.skip(entry, ReasonUnresolved)
	}
	d.sortIncomplete()
	return d.JSON()
}

// inputs is what a language's build reports: the files it compiled, and what
// it could not find, named as the source names it.
type inputs struct {
	files      []string
	unresolved []string
}

func discover(ctx context.Context, req Request) (string, inputs, error) {
	switch req.Language {
	case TypeScript:
		entry := "src/index.ts"
		if _, err := os.Stat(filepath.Join(req.ActionDir, "src", "index.ts")); err != nil {
			entry = "index.ts"
		}
		files, err := typeScriptInputs(ctx, req.AppDir, req.ActionDir, entry)
		return entry, inputs{files: files}, err
	case Go:
		found, err := goInputs(ctx, req.AppDir, req.ActionDir)
		return "main.go", found, err
	case Rust:
		files, err := rustInputs(req.ActionDir, req.RustDepInfo)
		return "src/main.rs", inputs{files: files}, err
	default:
		return "", inputs{}, fmt.Errorf("no source dump for language %q", req.Language)
	}
}

// sourceExtensions are the files each language's build compiles.
var sourceExtensions = map[Language][]string{
	TypeScript: {".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs"},
	Go:         {".go"},
	Rust:       {".rs"},
}

// actionFiles lists the language's source files in the action folder, leaving
// out the folders Collect would leave out anyway. Collect still filters and
// caps them. Other files, and files whose names start with a dot, are left
// out: a config.json, .dev.vars or kubeconfig there may hold keys no name
// rule can tell apart.
func actionFiles(actionDir string, lang Language) ([]string, error) {
	var files []string
	err := filepath.WalkDir(actionDir, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if e.IsDir() {
			// Dot-folders hold tool state and caches, such as .cargo or .idea.
			if path != actionDir && (strings.HasPrefix(e.Name(), ".") || skippedAnywhere[e.Name()] || (outputDirs[e.Name()] && filepath.Dir(path) == actionDir)) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(e.Name(), ".") || !slices.Contains(sourceExtensions[lang], filepath.Ext(e.Name())) {
			return nil
		}
		files = append(files, path)
		return nil
	})
	return files, err
}

// runEsbuild bundles the entry with the action's own esbuild, writing the
// metafile that lists every input it read.
var runEsbuild = func(ctx context.Context, actionDir, entry, metafile, outfile string) error {
	cmd := exec.CommandContext(ctx, "npx", append([]string{"--no", "--", "esbuild"}, esbuildArgs(entry, metafile, outfile)...)...)
	cmd.Dir = actionDir
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("esbuild: %s: %w", bytes.TrimSpace(out), err)
	}
	return nil
}

// esbuildArgs are the arguments the dump hands esbuild.
func esbuildArgs(entry, metafile, outfile string) []string {
	return []string{entry, "--bundle", "--metafile=" + metafile, "--outfile=" + outfile, "--log-level=error",
		// The real build aliases the SDK to the action's own copy, and shared
		// code may reach it only that way.
		"--alias:" + sdkPackage + "=" + sdkPackage}
}

// sdkPackage is the platform's SDK, as the real build names it.
const sdkPackage = "@simpleplatform/sdk"

// typeScriptInputs asks esbuild which files the entry pulls in: relative
// imports and tsconfig paths, as the build resolves them.
func typeScriptInputs(ctx context.Context, appDir, actionDir, entry string) ([]string, error) {
	if _, err := os.Stat(filepath.Join(actionDir, "node_modules", "esbuild")); err != nil {
		return nil, errors.New("esbuild is not installed for this action")
	}
	tmp, err := os.MkdirTemp("", "sourcedump-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	metafile := filepath.Join(tmp, "meta.json")
	if err := runEsbuild(ctx, actionDir, entry, metafile, filepath.Join(tmp, "out.js")); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(metafile)
	if err != nil {
		return nil, err
	}
	var meta struct {
		Inputs map[string]json.RawMessage `json:"inputs"`
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		return nil, err
	}

	// esbuild names inputs relative to its working directory, which it reads
	// with every link resolved.
	base, err := filepath.EvalSymlinks(actionDir)
	if err != nil {
		return nil, err
	}
	var files []string
	for in := range meta.Inputs {
		// Virtual modules carry a namespace, such as `<define:...>`.
		if strings.HasPrefix(in, "<") || (strings.Contains(in, ":") && !filepath.IsAbs(in)) {
			continue
		}
		path := filepath.FromSlash(in)
		if !filepath.IsAbs(path) {
			path = filepath.Join(base, path)
		}
		files = append(files, path)
	}
	return withTypeImports(appDir, files), nil
}

// relativeImport matches the local module an import or export names after
// `from`, such as `import type { Input } from './types'`.
var relativeImport = regexp.MustCompile(`\bfrom\s*["'](\.\.?/[^"']+)["']`)

// withTypeImports adds the app's own files that TypeScript files import only
// for their types. esbuild drops such an import before it reads the file, so
// its list leaves them out, yet they describe the inputs and outputs of the
// action. Files they import in turn are followed too.
func withTypeImports(appDir string, files []string) []string {
	appReal, err := filepath.EvalSymlinks(appDir)
	if err != nil {
		return files
	}
	seen := map[string]bool{}
	for _, f := range files {
		seen[f] = true
	}
	queue := slices.Clone(files)
	for len(queue) > 0 {
		file := queue[0]
		queue = queue[1:]
		if !isTypeScript(file) || isDependencyPath(file) {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		for _, m := range relativeImport.FindAllSubmatch(data, -1) {
			target := resolveTypeScript(filepath.Join(filepath.Dir(file), filepath.FromSlash(string(m[1]))))
			if target == "" || seen[target] {
				continue
			}
			real, err := filepath.EvalSymlinks(target)
			if err != nil {
				continue
			}
			if _, inside := within(appReal, real); !inside {
				continue
			}
			seen[target] = true
			files = append(files, target)
			queue = append(queue, target)
		}
	}
	return files
}

func isTypeScript(path string) bool {
	switch filepath.Ext(path) {
	case ".ts", ".tsx", ".mts", ".cts":
		return true
	}
	return false
}

// resolveTypeScript finds the file a relative import names, the way
// TypeScript does: with a TypeScript extension added or put in place of a
// JavaScript one, as a folder's index, or as written. The path as written
// comes last: `./types.js` names types.ts even when a compiled types.js sits
// beside it.
func resolveTypeScript(base string) string {
	stem := base
	for _, js := range []string{".js", ".jsx", ".mjs", ".cjs"} {
		if strings.HasSuffix(base, js) {
			stem = strings.TrimSuffix(base, js)
			break
		}
	}
	var candidates []string
	for _, ext := range []string{".ts", ".tsx", ".d.ts", ".mts", ".cts"} {
		candidates = append(candidates, stem+ext)
	}
	for _, index := range []string{"index.ts", "index.tsx", "index.d.ts"} {
		candidates = append(candidates, filepath.Join(base, index))
	}
	candidates = append(candidates, base)
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && info.Mode().IsRegular() {
			return c
		}
	}
	return ""
}

// goPackage is the part of `go list -json` this reads.
type goPackage struct {
	ImportPath string
	Dir        string
	GoFiles    []string
	CgoFiles   []string
	EmbedFiles []string
	Standard   bool
	Module     *struct {
		Main    bool
		Replace *struct{ Path, Dir string }
	}
	Error *struct{ Err string }
}

// goModFile is the part of `go mod edit -json` and `go work edit -json` this
// reads.
type goModFile struct {
	Module  struct{ Path string }
	Replace []struct{ Old, New struct{ Path string } }
}

// goCommand runs the go command in the action folder the same way on every
// machine. Listing never downloads: what is not on this machine is not the
// app's. Settings saved with `go env -w` are ignored; an empty GOFLAGS alone
// would not override them. It lists for the platform's target, so files kept
// to that target by build tags are in. work is the workspace file to follow,
// or "off". The environment names the action folder as the current folder:
// one inherited from this process would name another, and the go command
// would then match the workspace's folders against the folder's real path.
func goCommand(ctx context.Context, actionDir, work string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = actionDir
	cmd.Env = append(cmd.Environ(), "GOENV=off", "GOPROXY=off", "GOWORK="+work, "GOFLAGS=",
		"GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go %s: %s: %w", args[0], bytes.TrimSpace(stderr.Bytes()), err)
	}
	return out, nil
}

// goInputs asks the go command for the files of every package the action
// builds from the app's own code: its main module, and modules replaced by a
// local folder. The standard library, the module cache and vendored modules
// are dependencies. A package of the app's own code the go command could not
// load is listed as unresolved by its import path, and so is one of a local
// module Go read from the vendor folder instead of its own. A third-party
// package that is missing is not listed: whether it is missing depends on the
// machine's module cache, and the dump must not.
//
// A workspace file in the app, between the action folder and the app folder,
// is followed as the go command would: its modules are the app's own code too.
// One above the app folder is not the app's, and is never read.
func goInputs(ctx context.Context, appDir, actionDir string) (inputs, error) {
	work := goWorkFile(appDir, actionDir)
	out, err := goCommand(ctx, actionDir, work, "mod", "edit", "-json")
	if err != nil {
		return inputs{}, err
	}
	var mod goModFile
	if err := json.Unmarshal(out, &mod); err != nil {
		return inputs{}, err
	}
	own := []string{mod.Module.Path}
	if work != "off" {
		modules, err := goWorkspaceModules(ctx, actionDir, work)
		if err != nil {
			return inputs{}, err
		}
		own = append(own, modules...)
		out, err := goCommand(ctx, actionDir, work, "work", "edit", "-json")
		if err != nil {
			return inputs{}, err
		}
		var ws goModFile
		if err := json.Unmarshal(out, &ws); err != nil {
			return inputs{}, err
		}
		mod.Replace = append(mod.Replace, ws.Replace...)
	}
	for _, r := range mod.Replace {
		if isLocalModulePath(r.New.Path) {
			own = append(own, r.Old.Path)
		}
	}
	isOwn := func(importPath string) bool {
		return slices.ContainsFunc(own, func(root string) bool {
			return importPath == root || strings.HasPrefix(importPath, root+"/")
		})
	}

	out, err = goCommand(ctx, actionDir, work, "list", "-e", "-deps",
		"-json=ImportPath,Dir,GoFiles,CgoFiles,EmbedFiles,Standard,Module,Error", ".")
	if err != nil {
		return inputs{}, err
	}
	var found inputs
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p goPackage
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return inputs{}, err
		}
		// With -deps, a package that could not be loaded is listed on its own,
		// with its error and no folder. The packages importing it carry the
		// same error among their DepsErrors, but they were found.
		if p.Error != nil && p.Dir == "" {
			if isOwn(p.ImportPath) {
				found.unresolved = append(found.unresolved, p.ImportPath)
			}
			continue
		}
		if p.Standard || p.Dir == "" || p.Module == nil {
			continue
		}
		replace := p.Module.Replace
		if !p.Module.Main && (replace == nil || !isLocalModulePath(replace.Path)) {
			continue
		}
		if replace != nil && replace.Dir != "" {
			if _, inside := within(replace.Dir, p.Dir); !inside {
				found.unresolved = append(found.unresolved, p.ImportPath)
				continue
			}
		}
		for _, name := range slices.Concat(p.GoFiles, p.CgoFiles, p.EmbedFiles) {
			found.files = append(found.files, filepath.Join(p.Dir, filepath.FromSlash(name)))
		}
	}
	if len(found.files) == 0 {
		return inputs{}, errors.New("go list found no source for this action")
	}
	return found, nil
}

// goWorkFile finds the workspace file the go command would follow from the
// action folder, looking no higher than the app folder. It returns "off" when
// there is none.
func goWorkFile(appDir, actionDir string) string {
	for dir := filepath.Clean(actionDir); ; dir = filepath.Dir(dir) {
		if _, inside := within(appDir, dir); !inside {
			return "off"
		}
		path := filepath.Join(dir, "go.work")
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path
		}
		if filepath.Dir(dir) == dir {
			return "off"
		}
	}
}

// goWorkspaceModules lists the module paths of a workspace's modules.
func goWorkspaceModules(ctx context.Context, actionDir, work string) ([]string, error) {
	out, err := goCommand(ctx, actionDir, work, "list", "-m", "-json")
	if err != nil {
		return nil, err
	}
	var paths []string
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var m struct{ Path string }
		if err := dec.Decode(&m); errors.Is(err, io.EOF) {
			return paths, nil
		} else if err != nil {
			return nil, err
		}
		paths = append(paths, m.Path)
	}
}

func isLocalModulePath(path string) bool {
	return strings.HasPrefix(path, "./") || strings.HasPrefix(path, "../") || filepath.IsAbs(path)
}

// rustInputs reads cargo's dep-info files: every source file rustc compiled
// into the action's module, the crate's own modules and its path dependencies.
func rustInputs(actionDir string, depInfo [][]byte) ([]string, error) {
	var files []string
	for _, data := range depInfo {
		for _, dep := range parseDepInfo(data) {
			if !filepath.IsAbs(dep) {
				dep = filepath.Join(actionDir, dep)
			}
			files = append(files, dep)
		}
	}
	if len(files) == 0 {
		return nil, errors.New("no dep-info from cargo for this action")
	}
	return files, nil
}

// parseDepInfo reads the prerequisites of every rule in a Makefile-style
// dep-info file. A space inside a path is escaped by a backslash, and a
// backslash at the end of a line continues it.
func parseDepInfo(data []byte) []string {
	text := strings.ReplaceAll(string(data), "\\\n", " ")
	var deps []string
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for sc.Scan() {
		words := splitEscaped(sc.Text())
		for i, w := range words {
			if strings.HasSuffix(w, ":") {
				deps = append(deps, words[i+1:]...)
				break
			}
		}
	}
	return deps
}

// splitEscaped splits a line on spaces that are not escaped by a backslash.
func splitEscaped(line string) []string {
	var words []string
	var cur strings.Builder
	for i := 0; i < len(line); i++ {
		switch c := line[i]; {
		case c == '\\' && i+1 < len(line) && line[i+1] == ' ':
			cur.WriteByte(' ')
			i++
		case c == ' ' || c == '\t':
			if cur.Len() > 0 {
				words = append(words, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteByte(c)
		}
	}
	if cur.Len() > 0 {
		words = append(words, cur.String())
	}
	return words
}
