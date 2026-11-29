package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"simple-cli/internal/fsx"
	"simple-cli/internal/scaffold"

	"github.com/spf13/cobra"
)

// shadcnVersion is pinned so a component command cannot silently change the
// files it generates when a registry publishes a new CLI release.
const shadcnVersion = "4.23.0"

const (
	componentCommandTimeout = 10 * time.Minute
	kitExportReadTimeout    = 30 * time.Second
)

var addComponentCmd = &cobra.Command{
	Use:   "component <app> <space> <name>...",
	Short: "Add shadcn components to a space",
	Long:  "Add shadcn components to a space while keeping its platform theme intact.",
	Args:  cobra.MinimumNArgs(3),
	RunE:  runAddComponent,
}

var addCmd = &cobra.Command{
	Use:   "add",
	Short: "Add a component to an existing space",
}

func init() {
	RootCmd.AddCommand(addCmd)
	addCmd.AddCommand(addComponentCmd)
}

type componentCommandRunner interface {
	Run(context.Context, string, []string, ...string) ([]byte, error)
}

type osComponentCommandRunner struct{}

func (osComponentCommandRunner) Run(ctx context.Context, dir string, env []string, args ...string) ([]byte, error) {
	if len(args) == 0 {
		return nil, fmt.Errorf("command is empty")
	}
	command := exec.CommandContext(ctx, args[0], args[1:]...)
	command.Dir = dir
	command.Env = append(os.Environ(), env...)
	output, err := command.CombinedOutput()
	if err != nil {
		return output, fmt.Errorf("%s failed: %w", strings.Join(args, " "), err)
	}
	return output, nil
}

type componentAddService struct {
	fsx           fsx.FileSystem
	runner        componentCommandRunner
	workspaceRoot string
	lintPrep      func(context.Context, string) error
}

type componentAddResult struct {
	Added   map[string][]string
	Skipped map[string]string
}

func runAddComponent(cmd *cobra.Command, args []string) error {
	root, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("failed to get current working directory: %w", err)
	}
	fsys := fsx.OSFileSystem{}
	appPath, err := scaffold.ExistingAppPath(fsys, root, args[0])
	if err != nil {
		return err
	}
	if err := validateActionName(args[1]); err != nil {
		return fmt.Errorf("invalid space name: %w", err)
	}
	spacePath := filepath.Join(appPath, "spaces", args[1])
	if !scaffold.PathExists(fsys, spacePath) {
		return fmt.Errorf("space %q does not exist in app %s", args[1], args[0])
	}
	if err := checkComponentPath(root, spacePath); err != nil {
		return err
	}

	ctx, cancel := signal.NotifyContext(cmd.Context(), os.Interrupt)
	defer cancel()
	result, err := (componentAddService{
		fsx:           fsys,
		runner:        osComponentCommandRunner{},
		workspaceRoot: root,
		lintPrep:      prepareLintESLintContext,
	}).Add(ctx, spacePath, args[2:])
	if err != nil {
		return err
	}
	for _, name := range args[2:] {
		if reason, ok := result.Skipped[name]; ok {
			fmt.Printf("Skipped %s: %s\n", name, reason)
			continue
		}
		fmt.Printf("Added %s: %s\n", name, strings.Join(result.Added[name], ", "))
	}
	return nil
}

// checkComponentPath rejects links in the selected path so a space name cannot
// redirect writes outside the workspace.
func checkComponentPath(root, space string) error {
	root, err := filepath.Abs(root)
	if err != nil {
		return fmt.Errorf("failed to resolve workspace root: %w", err)
	}
	space, err = filepath.Abs(space)
	if err != nil {
		return fmt.Errorf("failed to resolve space path: %w", err)
	}
	relative, err := filepath.Rel(root, space)
	if err != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(relative) {
		return fmt.Errorf("space path is outside the workspace")
	}
	if links, ok := any(fsx.OSFileSystem{}).(interface {
		Lstat(string) (fs.FileInfo, error)
	}); ok {
		current := root
		for _, part := range strings.Split(relative, string(filepath.Separator)) {
			current = filepath.Join(current, part)
			info, statErr := links.Lstat(current)
			if statErr != nil {
				return fmt.Errorf("failed to inspect space path %s: %w", current, statErr)
			}
			if info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("space path contains a symbolic link: %s", current)
			}
		}
	}
	return nil
}

func (service componentAddService) Add(ctx context.Context, space string, names []string) (result componentAddResult, resultErr error) {
	if service.fsx == nil || service.runner == nil {
		return componentAddResult{}, fmt.Errorf("component command is missing a filesystem or command runner")
	}
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		if !componentNamePattern.MatchString(name) {
			return componentAddResult{}, fmt.Errorf("invalid component name %q; use lowercase letters, numbers, and hyphens", name)
		}
		if seen[name] {
			return componentAddResult{}, fmt.Errorf("component %q was listed more than once", name)
		}
		seen[name] = true
	}

	if _, err := componentStylesheets(service.fsx, space); err != nil {
		return componentAddResult{}, err
	}
	kitNames, err := service.uiKitExports(ctx, space)
	if err != nil {
		return componentAddResult{}, fmt.Errorf("failed to read @simpleplatform/ui-kit/react entry: %w", err)
	}
	selected := make([]string, 0, len(names))
	result = componentAddResult{Added: make(map[string][]string), Skipped: make(map[string]string)}
	for _, name := range names {
		if exported := componentExportName(name); kitNames[exported] {
			result.Skipped[name] = fmt.Sprintf("the UI kit exports %s; use `import { %s } from \"@simpleplatform/ui-kit/react\"`", exported, exported)
			continue
		}
		selected = append(selected, name)
	}
	if len(selected) == 0 {
		return result, nil
	}

	before, err := snapshotFiles(service.fsx, space)
	if err != nil {
		return componentAddResult{}, fmt.Errorf("failed to save the space before adding components: %w", err)
	}
	beforeDirectories, err := snapshotDirectories(service.fsx, space)
	if err != nil {
		return componentAddResult{}, fmt.Errorf("failed to save space directories before adding components: %w", err)
	}
	rollbackExpected := before
	rollback := func(cause error) (componentAddResult, error) {
		var cleanupErr error
		reviewPaths, restoreErr := restoreFilesPreservingEdits(service.fsx, space, before, beforeDirectories, rollbackExpected)
		if restoreErr != nil {
			cleanupErr = errors.Join(cleanupErr, fmt.Errorf("failed to restore the space: %w", restoreErr))
		}
		if noteErr := service.fsx.Remove(filepath.Join(space, "node_modules", ".simple-install")); noteErr != nil {
			cleanupErr = errors.Join(cleanupErr, fmt.Errorf("failed to remove the node_modules install note: %w", noteErr))
		}
		message := fmt.Errorf("%w; rollback removed the node_modules install note so the next simple build reinstalls exactly from the restored lock file", cause)
		if len(reviewPaths) > 0 {
			message = fmt.Errorf("%w; rollback left files edited during the run that need a look: %s", message, strings.Join(reviewPaths, ", "))
		}
		if cleanupErr != nil {
			return componentAddResult{}, fmt.Errorf("%w; rollback cleanup failed: %w", message, cleanupErr)
		}
		return componentAddResult{}, message
	}
	recordRollbackExpected := func() error {
		current, snapshotErr := snapshotFiles(service.fsx, space)
		if snapshotErr != nil {
			return fmt.Errorf("failed to record changed files after shadcn ran: %w", snapshotErr)
		}
		rollbackExpected = current
		return nil
	}
	prepareErr := prepareSpace(service.fsx, space)
	if recordErr := recordRollbackExpected(); recordErr != nil {
		return rollback(fmt.Errorf("failed to record prepared files: %w", recordErr))
	}
	if prepareErr != nil {
		return rollback(fmt.Errorf("failed to prepare the space for shadcn: %w", prepareErr))
	}
	protectedStylesheets, err := snapshotSpaceStylesheets(service.fsx, space)
	if err != nil {
		return rollback(fmt.Errorf("stylesheet check failed: could not save every stylesheet: %w", err))
	}

	npxArgs := []string{"npx", "--yes", "shadcn@" + shadcnVersion, "add"}
	npxArgs = append(npxArgs, selected...)
	npxArgs = append(npxArgs, "--yes")
	output, runErr := runComponentCommand(ctx, componentCommandTimeout, service.runner, space, []string{"npm_config_ignore_scripts=true"}, npxArgs...)
	if recordErr := recordRollbackExpected(); recordErr != nil {
		return rollback(fmt.Errorf("failed to record generated files: %w", recordErr))
	}
	if runErr != nil {
		return rollback(fmt.Errorf("shadcn failed: %w: %s", runErr, strings.TrimSpace(string(output))))
	}
	addedNames := make(map[string]bool, len(selected))
	for _, name := range selected {
		addedNames[name] = true
	}
	for {
		changed, changeErr := changedFiles(service.fsx, space, before)
		if changeErr != nil {
			return rollback(fmt.Errorf("failed to find generated component files: %w", changeErr))
		}
		missing, resolveErr := resolveMissingUIComponents(service.fsx, space, changed, kitNames)
		if resolveErr != nil {
			return rollback(fmt.Errorf("failed to resolve component imports: %w", resolveErr))
		}
		pending := make([]string, 0, len(missing))
		for _, name := range missing {
			if addedNames[name] {
				return rollback(fmt.Errorf("generated component still imports missing UI component %s", name))
			}
			addedNames[name] = true
			pending = append(pending, name)
		}
		if len(pending) == 0 {
			break
		}
		args := []string{"npx", "--yes", "shadcn@" + shadcnVersion, "add"}
		args = append(args, pending...)
		args = append(args, "--yes")
		output, runErr := runComponentCommand(ctx, componentCommandTimeout, service.runner, space, []string{"npm_config_ignore_scripts=true"}, args...)
		if recordErr := recordRollbackExpected(); recordErr != nil {
			return rollback(fmt.Errorf("failed to record supporting component files: %w", recordErr))
		}
		if runErr != nil {
			return rollback(fmt.Errorf("shadcn failed to add a supporting component: %w: %s", runErr, strings.TrimSpace(string(output))))
		}
	}
	if err := verifySpaceStylesheets(service.fsx, space, protectedStylesheets); err != nil {
		return rollback(err)
	}
	componentsPath := filepath.Join(space, "components.json")
	if original, existed := before[componentsPath]; existed {
		componentsAfter, readErr := service.fsx.ReadFile(componentsPath)
		if readErr != nil || !bytes.Equal(original, componentsAfter) {
			return rollback(fmt.Errorf("components.json check failed: the existing settings file was changed"))
		}
	}

	changed, err := changedFiles(service.fsx, space, before)
	if err != nil {
		return rollback(fmt.Errorf("failed to find changed component files: %w", err))
	}
	imports, err := importedPackages(service.fsx, space, changed)
	if err != nil {
		return rollback(fmt.Errorf("failed to check component imports: %w", err))
	}
	if len(imports) > 0 {
		if err := installSpaceDependencies(service.fsx, service.runner, ctx, space, imports); err != nil {
			return rollback(fmt.Errorf("package check failed: %w", err))
		}
		if err := recordExpectedPackageFiles(service.fsx, space, rollbackExpected); err != nil {
			return rollback(fmt.Errorf("failed to record installed package files: %w", err))
		}
	}
	if err := pinImportedPackages(service.fsx, service.runner, ctx, space, imports); err != nil {
		return rollback(fmt.Errorf("package check failed: %w", err))
	}
	if err := recordExpectedPackageFiles(service.fsx, space, rollbackExpected); err != nil {
		return rollback(fmt.Errorf("failed to record pinned package files: %w", err))
	}
	changed, err = changedFiles(service.fsx, space, before)
	if err != nil {
		return rollback(fmt.Errorf("failed to find changed component files after package updates: %w", err))
	}
	lintRoot := service.workspaceRoot
	if lintRoot == "" {
		lintRoot = space
	}
	lintPrep := service.lintPrep
	if lintPrep == nil {
		lintPrep = prepareLintESLintContext
	}
	recordLintFixes := func() error {
		for _, relative := range changed {
			path := filepath.Join(space, filepath.FromSlash(relative))
			contents, readErr := service.fsx.ReadFile(path)
			if os.IsNotExist(readErr) {
				delete(rollbackExpected, path)
				continue
			}
			if readErr != nil {
				return fmt.Errorf("failed to read %s: %w", relative, readErr)
			}
			rollbackExpected[path] = contents
		}
		return nil
	}
	if err := lintChangedFiles(service.fsx, service.runner, ctx, lintRoot, space, changed, lintPrep, recordLintFixes); err != nil {
		return rollback(fmt.Errorf("ESLint check failed: %w", err))
	}
	if err := verifySpaceStylesheets(service.fsx, space, protectedStylesheets); err != nil {
		return rollback(err)
	}
	changed, err = changedFiles(service.fsx, space, before)
	if err != nil {
		return rollback(fmt.Errorf("failed to list component files: %w", err))
	}
	for _, name := range selected {
		result.Added[name] = append([]string(nil), changed...)
	}
	return result, nil
}

var componentNamePattern = regexp.MustCompile(`^[a-z][a-z0-9]*(?:-[a-z0-9]+)*$`)

type componentSettings struct {
	Tailwind struct {
		CSS    string `json:"css"`
		Config string `json:"config"`
	} `json:"tailwind"`
	Aliases map[string]string `json:"aliases"`
}

func componentStylesheets(fsys fsx.FileSystem, space string) ([]string, error) {
	paths := []string{filepath.Join(space, "src", "styles", "theme.css")}
	componentsPath := filepath.Join(space, "components.json")
	contents, err := fsys.ReadFile(componentsPath)
	if os.IsNotExist(err) {
		return paths, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read components.json: %w", err)
	}
	var settings componentSettings
	if err := json.Unmarshal(contents, &settings); err != nil {
		return nil, fmt.Errorf("components.json is invalid: %w", err)
	}
	if settings.Tailwind.CSS != "" {
		path, err := resolveComponentsPath(fsys, space, settings.Tailwind.CSS)
		if err != nil {
			return nil, fmt.Errorf("components.json stylesheet path %q: %w", settings.Tailwind.CSS, err)
		}
		paths = append(paths, path)
	}
	if settings.Tailwind.Config != "" {
		if _, err := resolveComponentsPath(fsys, space, settings.Tailwind.Config); err != nil {
			return nil, fmt.Errorf("components.json Tailwind config path %q: %w", settings.Tailwind.Config, err)
		}
	}
	for alias, value := range settings.Aliases {
		if value == "" {
			continue
		}
		if _, err := resolveComponentsPath(fsys, space, value); err != nil {
			return nil, fmt.Errorf("components.json alias %q path %q: %w", alias, value, err)
		}
	}
	return uniquePaths(paths), nil
}

func resolveComponentsPath(fsys fsx.FileSystem, space, value string) (string, error) {
	value = strings.TrimPrefix(value, "@/")
	if filepath.IsAbs(value) || filepath.VolumeName(value) != "" {
		return "", fmt.Errorf("resolves outside the space folder")
	}
	base, err := filepath.Abs(space)
	if err != nil {
		return "", fmt.Errorf("failed to resolve space folder: %w", err)
	}
	path, err := filepath.Abs(filepath.Join(base, filepath.FromSlash(value)))
	if err != nil {
		return "", fmt.Errorf("failed to resolve path: %w", err)
	}
	relative, err := filepath.Rel(base, path)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(relative) {
		return "", fmt.Errorf("resolves outside the space folder")
	}
	if links, ok := any(fsys).(interface {
		Lstat(string) (fs.FileInfo, error)
	}); ok {
		current := base
		for _, part := range strings.Split(relative, string(filepath.Separator)) {
			current = filepath.Join(current, part)
			info, statErr := links.Lstat(current)
			if os.IsNotExist(statErr) {
				break
			}
			if statErr != nil {
				return "", fmt.Errorf("failed to inspect path %s: %w", current, statErr)
			}
			if info.Mode()&os.ModeSymlink != 0 {
				return "", fmt.Errorf("resolves through a symbolic link outside the space folder")
			}
		}
	}
	return path, nil
}

func uniquePaths(paths []string) []string {
	seen := make(map[string]bool, len(paths))
	unique := make([]string, 0, len(paths))
	for _, path := range paths {
		if seen[path] {
			continue
		}
		seen[path] = true
		unique = append(unique, path)
	}
	return unique
}

func snapshotSpaceStylesheets(fsys fsx.FileSystem, space string) (fileSnapshot, error) {
	files, err := snapshotFiles(fsys, space)
	if err != nil {
		return nil, err
	}
	stylesheets := make(fileSnapshot)
	for path, contents := range files {
		if strings.EqualFold(filepath.Ext(path), ".css") {
			stylesheets[path] = contents
		}
	}
	return stylesheets, nil
}

func verifySpaceStylesheets(fsys fsx.FileSystem, space string, protected fileSnapshot) error {
	after, err := snapshotSpaceStylesheets(fsys, space)
	if err != nil {
		return fmt.Errorf("stylesheet check failed: could not read every stylesheet after shadcn ran: %w", err)
	}
	for path, contents := range after {
		original, existed := protected[path]
		if !existed || !bytes.Equal(original, contents) {
			return fmt.Errorf("stylesheet check failed: %s changed or was created while adding components; every .css file in the space must stay byte for byte unchanged", path)
		}
	}
	for path := range protected {
		if _, exists := after[path]; !exists {
			return fmt.Errorf("stylesheet check failed: %s was removed while adding components; every .css file in the space must stay byte for byte unchanged", path)
		}
	}
	return nil
}

func componentExportName(name string) string {
	parts := strings.Split(name, "-")
	for index, part := range parts {
		if len(part) == 0 {
			continue
		}
		parts[index] = strings.ToUpper(part[:1]) + part[1:]
	}
	return strings.Join(parts, "")
}

var uiComponentImportPattern = regexp.MustCompile(`(?s)import\s*\{([^}]+)\}\s*from\s*['"]@/components/ui/([^'"]+)['"]`)

func resolveMissingUIComponents(fsys fsx.FileSystem, root string, changed []string, kitExports map[string]bool) ([]string, error) {
	missing := make(map[string]bool)
	for _, relative := range changed {
		if !strings.HasPrefix(filepath.ToSlash(relative), "src/") {
			continue
		}
		extension := filepath.Ext(relative)
		if extension != ".ts" && extension != ".tsx" && extension != ".js" && extension != ".jsx" {
			continue
		}
		path := filepath.Join(root, filepath.FromSlash(relative))
		contents, err := fsys.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("failed to read %s: %w", relative, err)
		}
		text := string(contents)
		rewrites := make(map[string]bool)
		for _, match := range uiComponentImportPattern.FindAllStringSubmatch(text, -1) {
			modulePath := match[2]
			name := pathBaseWithoutExtension(modulePath)
			if uiComponentExists(fsys, root, modulePath) {
				continue
			}
			if kitExports[componentExportName(name)] && uiImportUsesKitExports(match[1], kitExports) {
				rewrites[modulePath] = true
				continue
			}
			missing[name] = true
		}
		for modulePath := range rewrites {
			text = strings.ReplaceAll(text, "@/components/ui/"+modulePath, "@simpleplatform/ui-kit/react")
		}
		if text != string(contents) {
			if err := fsys.WriteFile(path, []byte(text), fsx.FilePerm); err != nil {
				return nil, fmt.Errorf("failed to use UI kit imports in %s: %w", relative, err)
			}
		}
	}
	names := make([]string, 0, len(missing))
	for name := range missing {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

func pathBaseWithoutExtension(path string) string {
	return strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
}

func uiComponentExists(fsys fsx.FileSystem, root, modulePath string) bool {
	for _, extension := range []string{".tsx", ".ts", ".jsx", ".js"} {
		if _, err := fsys.Stat(filepath.Join(root, "src", "components", "ui", filepath.FromSlash(modulePath)+extension)); err == nil {
			return true
		}
	}
	return false
}

func uiImportUsesKitExports(clause string, kitExports map[string]bool) bool {
	exported := false
	for _, member := range strings.Split(clause, ",") {
		fields := strings.Fields(strings.TrimSpace(member))
		if len(fields) == 0 {
			continue
		}
		name := fields[0]
		if name == "type" && len(fields) > 1 {
			name = fields[1]
		}
		name = strings.TrimSuffix(name, ",")
		if !kitExports[name] {
			return false
		}
		exported = true
	}
	return exported
}

func (service componentAddService) uiKitExports(ctx context.Context, space string) (map[string]bool, error) {
	// Import the package through its public subpath. This follows the installed
	// package export map and sees newly shipped exports without a local list.
	script := `import * as kit from "@simpleplatform/ui-kit/react"; process.stdout.write(JSON.stringify(Object.keys(kit)))`
	output, err := runComponentCommand(ctx, kitExportReadTimeout, service.runner, space, nil, "node", "--input-type=module", "-e", script)
	if err != nil {
		return nil, fmt.Errorf("node could not load @simpleplatform/ui-kit/react: %w: %s", err, strings.TrimSpace(string(output)))
	}
	var names []string
	if err := json.Unmarshal(bytes.TrimSpace(output), &names); err != nil {
		return nil, fmt.Errorf("node returned an invalid export list: %w", err)
	}
	exports := make(map[string]bool, len(names))
	for _, name := range names {
		exports[name] = true
	}
	return exports, nil
}

func runComponentCommand(ctx context.Context, timeout time.Duration, runner componentCommandRunner, directory string, env []string, args ...string) ([]byte, error) {
	commandCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	output, err := runner.Run(commandCtx, directory, env, args...)
	if err == nil {
		return output, nil
	}
	if commandCtx.Err() == context.DeadlineExceeded {
		return output, fmt.Errorf("command timed out after %s: %w", timeout, commandCtx.Err())
	}
	if commandCtx.Err() == context.Canceled {
		return output, fmt.Errorf("command was cancelled by Ctrl-C: %w", commandCtx.Err())
	}
	return output, err
}

func prepareSpace(fsys fsx.FileSystem, space string) error {
	if err := ensureViteAlias(fsys, filepath.Join(space, "vite.config.ts")); err != nil {
		return fmt.Errorf("vite alias: %w", err)
	}
	if err := ensureVitestAlias(fsys, filepath.Join(space, "vitest.config.ts")); err != nil {
		return fmt.Errorf("vitest alias: %w", err)
	}
	if err := ensureTypeScriptAlias(fsys, filepath.Join(space, "tsconfig.json")); err != nil {
		return fmt.Errorf("TypeScript alias: %w", err)
	}
	if err := createIfMissing(fsys, filepath.Join(space, "components.json"), []byte(shadcnConfig)); err != nil {
		return fmt.Errorf("components.json: %w", err)
	}
	if err := createIfMissing(fsys, filepath.Join(space, "src", "lib", "utils.ts"), []byte(shadcnUtils)); err != nil {
		return fmt.Errorf("src/lib/utils.ts: %w", err)
	}
	return nil
}

const shadcnConfig = `{
  "$schema": "https://ui.shadcn.com/schema.json",
  "style": "new-york",
  "rsc": false,
  "tsx": true,
  "tailwind": {
    "config": "",
    "css": "src/styles/theme.css",
    "baseColor": "neutral",
    "cssVariables": true,
    "prefix": ""
  },
  "aliases": {
    "components": "@/components",
    "utils": "@/lib/utils",
    "ui": "@/components/ui",
    "lib": "@/lib",
    "hooks": "@/hooks"
  }
}
`

const shadcnUtils = `import { clsx } from 'clsx'
import { twMerge } from 'tailwind-merge'

export function cn(...inputs: Parameters<typeof clsx>) {
  return twMerge(clsx(inputs))
}
`

func createIfMissing(fsys fsx.FileSystem, path string, contents []byte) error {
	if _, err := fsys.Stat(path); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("failed to inspect existing file: %w", err)
	}
	if err := fsys.MkdirAll(filepath.Dir(path), fsx.DirPerm); err != nil {
		return fmt.Errorf("failed to create parent directory: %w", err)
	}
	if err := fsys.WriteFile(path, contents, fsx.FilePerm); err != nil {
		return fmt.Errorf("failed to write file: %w", err)
	}
	return nil
}

func ensureTypeScriptAlias(fsys fsx.FileSystem, path string) error {
	contents, err := fsys.ReadFile(path)
	if err != nil {
		return fmt.Errorf("failed to read %s: %w", path, err)
	}
	text := string(contents)
	if regexp.MustCompile(`"@/\*"\s*:`).MatchString(text) {
		return nil
	}
	pathsPattern := regexp.MustCompile(`"paths"\s*:\s*\{`)
	var insertErr error
	if match := pathsPattern.FindStringIndex(text); match != nil {
		pathsOpen := strings.LastIndex(text[:match[1]], "{")
		pathsClose, rangeErr := matchingBrace(text, pathsOpen)
		if rangeErr != nil {
			return fmt.Errorf("cannot safely update compilerOptions.paths: %w", rangeErr)
		}
		updated, insertErr := insertSortedObjectEntry(text, pathsOpen, pathsClose, `"@/*"`, `"@/*": ["./src/*"]`)
		if insertErr != nil {
			return fmt.Errorf("cannot safely update compilerOptions.paths: %w", insertErr)
		}
		text = updated
	} else if regexp.MustCompile(`"moduleResolution"\s*:`).MatchString(text) {
		text, insertErr = insertJSONPropertyAfter(text, "moduleResolution", `"paths": { "@/*": ["./src/*"] }`)
		if insertErr != nil {
			return fmt.Errorf("cannot safely add compilerOptions.paths: %w", insertErr)
		}
	} else {
		_, open, close, rangeErr := jsonObjectRange(text, `"compilerOptions"\s*:`)
		if rangeErr != nil {
			return fmt.Errorf("cannot safely add compilerOptions.paths: %w", rangeErr)
		}
		text, insertErr = appendJSONObjectEntry(text, open, close, `"paths": { "@/*": ["./src/*"] }`)
		if insertErr != nil {
			return fmt.Errorf("cannot safely add compilerOptions.paths: %w", insertErr)
		}
	}
	return fsys.WriteFile(path, []byte(text), fsx.FilePerm)
}

func insertJSONPropertyAfter(text, property, entry string) (string, error) {
	linePattern := regexp.MustCompile(`(?m)^([ \t]*)"` + regexp.QuoteMeta(property) + `"\s*:[^\r\n]*$`)
	match := linePattern.FindStringSubmatchIndex(text)
	if match == nil {
		return "", fmt.Errorf("property %s was not found on its own line", property)
	}
	lineEnd := strings.IndexByte(text[match[0]:], '\n')
	if lineEnd < 0 {
		return "", fmt.Errorf("property %s has no following line", property)
	}
	lineEnd += match[0]
	indent := text[match[2]:match[3]]
	propertyLine := strings.TrimSpace(text[match[0]:lineEnd])
	if !strings.HasSuffix(propertyLine, ",") {
		text = text[:lineEnd] + "," + text[lineEnd:]
	}
	following := strings.TrimSpace(text[lineEnd+1:])
	if following != "" && !strings.HasPrefix(following, "}") {
		entry += ","
	}
	return text[:lineEnd+1] + indent + entry + "\n" + text[lineEnd+1:], nil
}

func insertSortedObjectEntry(text string, open, close int, key, entry string) (string, error) {
	body := text[open+1 : close]
	keyPattern := regexp.MustCompile(`(?m)^([ \t]*)("[^"\r\n]+")\s*:`)
	for _, match := range keyPattern.FindAllStringSubmatchIndex(body, -1) {
		existingKey := body[match[4]:match[5]]
		if existingKey <= key {
			continue
		}
		lineStart := strings.LastIndex(body[:match[0]], "\n") + 1
		indent := body[lineStart:match[2]]
		return text[:open+1+lineStart] + indent + entry + ",\n" + text[open+1+lineStart:], nil
	}
	return appendJSONObjectEntry(text, open, close, entry)
}

func ensureViteAlias(fsys fsx.FileSystem, path string) error {
	contents, err := fsys.ReadFile(path)
	if err != nil {
		return fmt.Errorf("failed to read %s: %w", path, err)
	}
	text := string(contents)
	if regexp.MustCompile(`alias\s*:\s*\{[^}]*['"]@['"]\s*:`).MatchString(text) {
		return nil
	}
	if !strings.Contains(text, "fileURLToPath") {
		text = "import { fileURLToPath } from 'node:url'\n" + text
	}
	resolvePattern := regexp.MustCompile(`resolve\s*:\s*\{`)
	if match := resolvePattern.FindStringIndex(text); match != nil {
		open := strings.LastIndex(text[:match[1]], "{")
		close, rangeErr := matchingBrace(text, open)
		if rangeErr != nil {
			return fmt.Errorf("cannot safely update resolve: %w", rangeErr)
		}
		resolveBody := text[open+1 : close]
		if regexp.MustCompile(`alias\s*:`).MatchString(resolveBody) {
			return fmt.Errorf("resolve.alias exists without the @ alias; leaving the edited Vite configuration unchanged")
		}
		updated, insertErr := appendJSONObjectEntry(text, open, close, `alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) }`)
		if insertErr != nil {
			return fmt.Errorf("cannot safely add resolve.alias: %w", insertErr)
		}
		text = updated
	} else {
		_, open, close, rangeErr := jsonObjectRange(text, `defineConfig\s*\(\s*\{`)
		if rangeErr != nil {
			return fmt.Errorf("cannot safely add the Vite resolve alias")
		}
		updated, insertErr := appendJSONObjectEntry(text, open, close, `resolve: { alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) } }`)
		if insertErr != nil {
			return fmt.Errorf("cannot safely add resolve.alias: %w", insertErr)
		}
		text = updated
	}
	return fsys.WriteFile(path, []byte(text), fsx.FilePerm)
}

func ensureVitestAlias(fsys fsx.FileSystem, path string) error {
	contents, err := fsys.ReadFile(path)
	if err != nil {
		return fmt.Errorf("failed to read %s: %w", path, err)
	}
	text := string(contents)
	if regexp.MustCompile(`alias\s*:\s*\{[^}]*['"]@['"]\s*:`).MatchString(text) {
		return nil
	}
	if !strings.Contains(text, "fileURLToPath") {
		text = "import { fileURLToPath } from 'node:url'\n" + text
	}
	resolvePattern := regexp.MustCompile(`resolve\s*:\s*\{`)
	if match := resolvePattern.FindStringIndex(text); match != nil {
		open := strings.LastIndex(text[:match[1]], "{")
		close, rangeErr := matchingBrace(text, open)
		if rangeErr != nil {
			return fmt.Errorf("cannot safely update resolve: %w", rangeErr)
		}
		body := text[open+1 : close]
		if regexp.MustCompile(`alias\s*:`).MatchString(body) {
			return fmt.Errorf("resolve.alias exists without the @ alias; leaving the edited Vitest configuration unchanged")
		}
		updated, insertErr := appendJSONObjectEntry(text, open, close, `alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) }`)
		if insertErr != nil {
			return fmt.Errorf("cannot safely add resolve.alias: %w", insertErr)
		}
		text = updated
	} else {
		anchor := "export default defineConfig({"
		start := strings.Index(text, anchor)
		if start < 0 {
			return fmt.Errorf("cannot safely add the Vitest resolve alias")
		}
		lineEnd := strings.IndexByte(text[start:], '\n')
		if lineEnd < 0 {
			return fmt.Errorf("cannot safely add the Vitest resolve alias")
		}
		lineEnd += start
		text = text[:lineEnd+1] + "  resolve: { alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) } },\n" + text[lineEnd+1:]
	}
	return fsys.WriteFile(path, []byte(text), fsx.FilePerm)
}

func jsonObjectRange(text, propertyPattern string) (int, int, int, error) {
	match := regexp.MustCompile(propertyPattern).FindStringIndex(text)
	if match == nil {
		return 0, 0, 0, fmt.Errorf("property is missing")
	}
	open := strings.Index(text[match[0]:match[1]], "{") + match[0]
	close, err := matchingBrace(text, open)
	return match[0], open, close, err
}

func matchingBrace(text string, open int) (int, error) {
	if open < 0 || open >= len(text) || text[open] != '{' {
		return 0, fmt.Errorf("object start was not found")
	}
	depth := 0
	var quote byte
	escaped := false
	for index := open; index < len(text); index++ {
		char := text[index]
		if quote != 0 {
			if escaped {
				escaped = false
			} else if char == '\\' {
				escaped = true
			} else if char == quote {
				quote = 0
			}
			continue
		}
		if char == '"' || char == '\'' || char == '`' {
			quote = char
			continue
		}
		switch char {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return index, nil
			}
		}
	}
	return 0, fmt.Errorf("object end was not found")
}

func appendJSONObjectEntry(text string, open, close int, entry string) (string, error) {
	body := text[open+1 : close]
	entryIndent := objectEntryIndent(text, open, close)
	parentIndent := objectParentIndent(text, open)
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return text[:open+1] + "\n" + entryIndent + entry + "\n" + parentIndent + text[close:], nil
	}
	last := close - 1
	for last > open && (text[last] == ' ' || text[last] == '\n' || text[last] == '\t' || text[last] == '\r') {
		last--
	}
	separator := ","
	if text[last] == ',' {
		separator = ""
	}
	trailing := text[last+1 : close]
	if strings.ContainsAny(trailing, "\r\n") {
		return text[:last+1] + separator + "\n" + entryIndent + entry + trailing + text[close:], nil
	}
	return text[:last+1] + separator + "\n" + entryIndent + entry + "\n" + parentIndent + text[close:], nil
}

func objectEntryIndent(text string, open, close int) string {
	for _, line := range strings.Split(text[open+1:close], "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "/*") || strings.HasPrefix(trimmed, "*") {
			continue
		}
		return line[:len(line)-len(strings.TrimLeft(line, " \t"))]
	}
	return objectParentIndent(text, open) + "  "
}

func objectParentIndent(text string, open int) string {
	lineStart := strings.LastIndex(text[:open], "\n") + 1
	line := text[lineStart:open]
	return line[:len(line)-len(strings.TrimLeft(line, " \t"))]
}

type fileSnapshot map[string][]byte
type directorySnapshot map[string]bool

func snapshotDirectories(fsys fsx.FileSystem, root string) (directorySnapshot, error) {
	directories := make(directorySnapshot)
	var walk func(string) error
	walk = func(directory string) error {
		entries, err := fsys.ReadDir(directory)
		if err != nil {
			return fmt.Errorf("failed to read directory %s: %w", directory, err)
		}
		for _, entry := range entries {
			if entry.Name() == "node_modules" || entry.Name() == ".git" || !entry.IsDir() {
				continue
			}
			path := filepath.Join(directory, entry.Name())
			directories[path] = true
			if err := walk(path); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(root); err != nil {
		return nil, err
	}
	return directories, nil
}

func snapshotFiles(fsys fsx.FileSystem, root string) (fileSnapshot, error) {
	files := make(fileSnapshot)
	var walk func(string) error
	walk = func(directory string) error {
		entries, err := fsys.ReadDir(directory)
		if err != nil {
			return fmt.Errorf("failed to read directory %s: %w", directory, err)
		}
		for _, entry := range entries {
			if entry.Name() == "node_modules" || entry.Name() == ".git" {
				continue
			}
			path := filepath.Join(directory, entry.Name())
			if entry.IsDir() {
				if err := walk(path); err != nil {
					return err
				}
				continue
			}
			if entry.Type()&os.ModeSymlink != 0 {
				return fmt.Errorf("space contains a symbolic link: %s", path)
			}
			contents, err := fsys.ReadFile(path)
			if err != nil {
				return fmt.Errorf("failed to read %s: %w", path, err)
			}
			files[path] = contents
		}
		return nil
	}
	if err := walk(root); err != nil {
		return nil, err
	}
	return files, nil
}

func restoreFilesPreservingEdits(fsys fsx.FileSystem, root string, before fileSnapshot, beforeDirectories directorySnapshot, expected fileSnapshot) ([]string, error) {
	after, err := snapshotFiles(fsys, root)
	if err != nil {
		return nil, err
	}
	changedBySomeone := make(map[string]bool)
	for path, contents := range after {
		recorded, existed := expected[path]
		if !existed || !bytes.Equal(recorded, contents) {
			changedBySomeone[path] = true
		}
	}
	for path := range expected {
		if _, exists := after[path]; !exists {
			changedBySomeone[path] = true
		}
	}
	reviewPaths := make([]string, 0, len(changedBySomeone))
	preservedDirectories := make(map[string]bool)
	for path := range changedBySomeone {
		relative, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return nil, fmt.Errorf("failed to resolve edited file %s: %w", path, relErr)
		}
		reviewPaths = append(reviewPaths, filepath.ToSlash(relative))
		for directory := filepath.Dir(path); directory != root && directory != "."; directory = filepath.Dir(directory) {
			preservedDirectories[directory] = true
		}
	}
	sort.Strings(reviewPaths)
	for path := range after {
		if _, existed := before[path]; !existed {
			if changedBySomeone[path] {
				continue
			}
			if err := fsys.Remove(path); err != nil {
				return reviewPaths, fmt.Errorf("failed to remove %s: %w", path, err)
			}
		}
	}
	paths := make([]string, 0, len(before))
	for path := range before {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		if changedBySomeone[path] {
			continue
		}
		old, existed := after[path]
		if existed && bytes.Equal(old, before[path]) {
			continue
		}
		if err := fsys.WriteFile(path, before[path], fsx.FilePerm); err != nil {
			return reviewPaths, fmt.Errorf("failed to restore %s: %w", path, err)
		}
	}
	afterDirectories, err := snapshotDirectories(fsys, root)
	if err != nil {
		return reviewPaths, err
	}
	newDirectories := make([]string, 0)
	for path := range afterDirectories {
		if !beforeDirectories[path] {
			newDirectories = append(newDirectories, path)
		}
	}
	sort.Slice(newDirectories, func(i, j int) bool {
		return len(newDirectories[i]) > len(newDirectories[j])
	})
	for _, path := range newDirectories {
		if preservedDirectories[path] {
			continue
		}
		if err := fsys.Remove(path); err != nil {
			return reviewPaths, fmt.Errorf("failed to remove created directory %s: %w", path, err)
		}
	}
	return reviewPaths, nil
}

func recordExpectedPackageFiles(fsys fsx.FileSystem, root string, expected fileSnapshot) error {
	for _, name := range []string{"package.json", "package-lock.json"} {
		path := filepath.Join(root, name)
		contents, err := fsys.ReadFile(path)
		if os.IsNotExist(err) {
			delete(expected, path)
			continue
		}
		if err != nil {
			return fmt.Errorf("failed to read %s: %w", name, err)
		}
		expected[path] = contents
	}
	return nil
}

func changedFiles(fsys fsx.FileSystem, root string, before fileSnapshot) ([]string, error) {
	after, err := snapshotFiles(fsys, root)
	if err != nil {
		return nil, err
	}
	changed := make([]string, 0)
	for path, content := range after {
		if old, exists := before[path]; !exists || !bytes.Equal(old, content) {
			relative, err := filepath.Rel(root, path)
			if err != nil {
				return nil, fmt.Errorf("failed to resolve changed file %s: %w", path, err)
			}
			changed = append(changed, filepath.ToSlash(relative))
		}
	}
	sort.Strings(changed)
	return changed, nil
}

var packageImportPatterns = []*regexp.Regexp{
	regexp.MustCompile(`\bimport\s+[\s\S]*?\sfrom\s*['"]([^'"]+)['"]`),
	regexp.MustCompile(`\bimport\s*['"]([^'"]+)['"]`),
	regexp.MustCompile(`\bimport\s*\(\s*['"]([^'"]+)['"]\s*\)`),
	regexp.MustCompile(`\brequire\s*\(\s*['"]([^'"]+)['"]\s*\)`),
}

func importedPackages(fsys fsx.FileSystem, root string, changed []string) ([]string, error) {
	packages := make(map[string]bool)
	for _, relative := range changed {
		if !strings.HasPrefix(filepath.ToSlash(relative), "src/") {
			continue
		}
		if filepath.Ext(relative) != ".ts" && filepath.Ext(relative) != ".tsx" && filepath.Ext(relative) != ".js" && filepath.Ext(relative) != ".jsx" {
			continue
		}
		contents, err := fsys.ReadFile(filepath.Join(root, filepath.FromSlash(relative)))
		if err != nil {
			return nil, fmt.Errorf("failed to read %s: %w", relative, err)
		}
		for _, pattern := range packageImportPatterns {
			for _, match := range pattern.FindAllStringSubmatch(string(contents), -1) {
				name := match[1]
				if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "@/") || strings.HasPrefix(name, "/") || strings.HasPrefix(name, "node:") {
					continue
				}
				parts := strings.Split(name, "/")
				if strings.HasPrefix(name, "@") {
					if len(parts) < 2 {
						continue
					}
					name = strings.Join(parts[:2], "/")
				} else {
					name = parts[0]
				}
				packages[name] = true
			}
		}
	}
	names := make([]string, 0, len(packages))
	for name := range packages {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

type npmManifest struct {
	Dependencies    map[string]string `json:"dependencies"`
	DevDependencies map[string]string `json:"devDependencies"`
}

func pinImportedPackages(fsys fsx.FileSystem, runner componentCommandRunner, ctx context.Context, root string, imports []string) error {
	manifestPath := filepath.Join(root, "package.json")
	manifestBytes, err := fsys.ReadFile(manifestPath)
	if err != nil {
		return fmt.Errorf("failed to read package.json: %w", err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(manifestBytes, &raw); err != nil {
		return fmt.Errorf("package.json is invalid: %w", err)
	}
	var manifest npmManifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return fmt.Errorf("package.json dependencies are invalid: %w", err)
	}
	if manifest.Dependencies == nil {
		manifest.Dependencies = make(map[string]string)
	}
	changed := false
	for _, name := range imports {
		version, err := installedPackageVersion(fsys, root, name)
		if err != nil {
			return fmt.Errorf("cannot pin imported package %s: %w", name, err)
		}
		if manifest.Dependencies[name] != version {
			manifest.Dependencies[name] = version
			changed = true
		}
		if manifest.DevDependencies != nil {
			if _, exists := manifest.DevDependencies[name]; exists {
				delete(manifest.DevDependencies, name)
				changed = true
			}
		}
	}
	if changed {
		var dependencyMap map[string]string
		if encoded, exists := raw["dependencies"]; exists {
			if err := json.Unmarshal(encoded, &dependencyMap); err != nil {
				return fmt.Errorf("package.json dependencies are invalid: %w", err)
			}
		} else {
			dependencyMap = make(map[string]string)
		}
		for _, name := range imports {
			dependencyMap[name] = manifest.Dependencies[name]
			if manifest.DevDependencies != nil {
				delete(manifest.DevDependencies, name)
			}
		}
		encodedDeps, err := json.MarshalIndent(dependencyMap, "  ", "  ")
		if err != nil {
			return fmt.Errorf("failed to encode package dependencies: %w", err)
		}
		raw["dependencies"] = encodedDeps
		if manifest.DevDependencies != nil {
			encodedDev, err := json.MarshalIndent(manifest.DevDependencies, "  ", "  ")
			if err != nil {
				return fmt.Errorf("failed to encode development dependencies: %w", err)
			}
			raw["devDependencies"] = encodedDev
		}
		updated, err := json.MarshalIndent(raw, "", "  ")
		if err != nil {
			return fmt.Errorf("failed to encode package.json: %w", err)
		}
		updated = append(updated, '\n')
		if err := fsys.WriteFile(manifestPath, updated, fsx.FilePerm); err != nil {
			return fmt.Errorf("failed to write exact package versions: %w", err)
		}
	}
	if output, runErr := runComponentCommand(ctx, componentCommandTimeout, runner, root, []string{"npm_config_ignore_scripts=true"}, "npm", "install", "--package-lock-only", "--ignore-scripts", "--no-audit", "--no-fund"); runErr != nil {
		return fmt.Errorf("could not update package-lock.json: %w: %s", runErr, strings.TrimSpace(string(output)))
	}
	return verifyPackagePins(fsys, root, imports)
}

func installedPackageVersion(fsys fsx.FileSystem, root, name string) (string, error) {
	for directory := root; ; directory = filepath.Dir(directory) {
		path := filepath.Join(directory, "node_modules", filepath.FromSlash(name), "package.json")
		contents, err := fsys.ReadFile(path)
		if err == nil {
			var data struct {
				Version string `json:"version"`
			}
			if err := json.Unmarshal(contents, &data); err != nil {
				return "", fmt.Errorf("invalid package manifest at %s: %w", path, err)
			}
			if exactVersionPattern.MatchString(data.Version) {
				return data.Version, nil
			}
			return "", fmt.Errorf("package at %s has no exact stable version", path)
		}
		if !os.IsNotExist(err) {
			return "", fmt.Errorf("failed to read installed package %s: %w", name, err)
		}
		parent := filepath.Dir(directory)
		if parent == directory {
			break
		}
	}
	return "", fmt.Errorf("package is not installed in this space or a parent workspace")
}

var exactVersionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

func installSpaceDependencies(fsys fsx.FileSystem, runner componentCommandRunner, ctx context.Context, root string, imports []string) error {
	if output, err := runComponentCommand(ctx, componentCommandTimeout, runner, root, []string{"npm_config_ignore_scripts=true"}, "npm", "install", "--ignore-scripts", "--no-audit", "--no-fund"); err != nil {
		return fmt.Errorf("could not install component dependencies with scripts disabled: %w: %s", err, strings.TrimSpace(string(output)))
	}
	contents, err := fsys.ReadFile(filepath.Join(root, "package.json"))
	if err != nil {
		return fmt.Errorf("failed to read package.json before installing missing imports: %w", err)
	}
	var manifest npmManifest
	if err := json.Unmarshal(contents, &manifest); err != nil {
		return fmt.Errorf("package.json dependencies are invalid: %w", err)
	}
	missing := make([]string, 0)
	for _, name := range imports {
		if _, exists := manifest.Dependencies[name]; exists {
			continue
		}
		if _, exists := manifest.DevDependencies[name]; exists {
			continue
		}
		missing = append(missing, name)
	}
	if len(missing) > 0 {
		args := []string{"install", "--save-exact", "--ignore-scripts", "--no-audit", "--no-fund", "--"}
		args = append(args, missing...)
		if output, err := runComponentCommand(ctx, componentCommandTimeout, runner, root, []string{"npm_config_ignore_scripts=true"}, append([]string{"npm"}, args...)...); err != nil {
			return fmt.Errorf("could not add unlisted component imports with scripts disabled: %w: %s", err, strings.TrimSpace(string(output)))
		}
	}
	return nil
}

func verifyPackagePins(fsys fsx.FileSystem, root string, imports []string) error {
	contents, err := fsys.ReadFile(filepath.Join(root, "package.json"))
	if err != nil {
		return fmt.Errorf("failed to re-read package.json: %w", err)
	}
	var manifest npmManifest
	if err := json.Unmarshal(contents, &manifest); err != nil {
		return fmt.Errorf("package.json is invalid after update: %w", err)
	}
	for _, name := range imports {
		version := manifest.Dependencies[name]
		if !exactVersionPattern.MatchString(version) {
			return fmt.Errorf("package.json must list %s at an exact version, found %q", name, version)
		}
	}
	lockContents, err := fsys.ReadFile(filepath.Join(root, "package-lock.json"))
	if err != nil {
		return fmt.Errorf("package-lock.json was not written: %w", err)
	}
	var lock struct {
		Packages map[string]struct {
			Version string `json:"version"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(lockContents, &lock); err != nil {
		return fmt.Errorf("package-lock.json is invalid: %w", err)
	}
	for _, name := range imports {
		manifestVersion := manifest.Dependencies[name]
		lockVersion := lock.Packages["node_modules/"+name].Version
		if lockVersion != manifestVersion {
			return fmt.Errorf("package-lock.json lists %s at %q, package.json lists %q", name, lockVersion, manifestVersion)
		}
	}
	return nil
}

// afterFix runs right after ESLint's fix pass, whatever that pass returns:
// the pass may already have rewritten files, and rollback has to know those
// bytes are the command's own and not a person's edit.
func lintChangedFiles(_ fsx.FileSystem, runner componentCommandRunner, ctx context.Context, workspaceRoot, space string, changed []string, prepare func(context.Context, string) error, afterFix func() error) error {
	if len(changed) == 0 {
		return nil
	}
	prepareCtx, cancelPrepare := context.WithTimeout(ctx, componentCommandTimeout)
	prepareErr := prepare(prepareCtx, workspaceRoot)
	if prepareErr != nil {
		if errors.Is(prepareCtx.Err(), context.DeadlineExceeded) {
			cancelPrepare()
			return fmt.Errorf("workspace ESLint preparation timed out after %s: %w", componentCommandTimeout, prepareErr)
		}
		if errors.Is(prepareCtx.Err(), context.Canceled) {
			cancelPrepare()
			return fmt.Errorf("workspace ESLint preparation was cancelled by Ctrl-C: %w", prepareErr)
		}
		cancelPrepare()
		return fmt.Errorf("failed to prepare workspace ESLint: %w", prepareErr)
	}
	cancelPrepare()
	targets := make([]string, 0, len(changed))
	for _, relative := range changed {
		absolute := filepath.Join(space, filepath.FromSlash(relative))
		target, err := filepath.Rel(workspaceRoot, absolute)
		if err != nil || target == ".." || strings.HasPrefix(target, ".."+string(filepath.Separator)) || filepath.IsAbs(target) {
			return fmt.Errorf("changed file %s is outside the workspace root", relative)
		}
		targets = append(targets, filepath.ToSlash(target))
	}
	fixArgs := lintESLintArgs(targets, true)
	output, runErr := runComponentCommand(ctx, componentCommandTimeout, runner, workspaceRoot, nil, fixArgs...)
	if afterFix != nil {
		if err := afterFix(); err != nil {
			return fmt.Errorf("failed to record files ESLint fixed: %w", err)
		}
	}
	if runErr != nil {
		return fmt.Errorf("workspace ESLint reported a problem: %w: %s", runErr, strings.TrimSpace(string(output)))
	}
	checkArgs := lintESLintArgs(targets, false)
	if output, runErr := runComponentCommand(ctx, componentCommandTimeout, runner, workspaceRoot, nil, checkArgs...); runErr != nil {
		return fmt.Errorf("workspace ESLint reported a problem after fixes: %w: %s", runErr, strings.TrimSpace(string(output)))
	}
	return nil
}
