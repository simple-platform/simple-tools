package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"simple-cli/internal/agents"
	"simple-cli/internal/build"
	"simple-cli/internal/fsx"
	"simple-cli/internal/scaffold"
	"simple-cli/internal/ui"
	"slices"
	"strings"
	"sync"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"
)

var (
	buildAll                  bool
	concurrency               int
	checkBuildAgents          = agents.Check
	checkBuildAgentsAt        = agents.CheckAt
	hasBuildAgentDeclarations = agents.HasAgentDeclarations
	findBuildActions          = build.FindActions
	findBuildSpaces           = build.FindSpaces
	runAllBuildTargets        = runAllBuildTargetsWithJSONWriter
	ensureMetadataPackages    = build.EnsureMetadataPackages
	ensureMetadataPackagesFor = func(ctx context.Context) error {
		if ctx.Done() == nil {
			return ensureMetadataPackages()
		}
		return build.EnsureMetadataPackagesContext(ctx)
	}
	runBuildTTYProgress = runWithProgress
	ensureBuildTools    = func(manager *build.BuildManager, report build.ProgressReporter) error {
		return manager.EnsureTools(report)
	}
)

type buildAgentTarget struct {
	appID    string
	fsys     fsx.FileSystem
	checked  bool
	problems []agents.Problem
}

type appAgentProblems struct {
	appID    string
	problems []agents.Problem
}

type buildProgressSettingKey struct{}

// buildCmd represents the 'build' command.
// It compiles actions or applications logic (often using esbuild for JS/TS) into artifacts.
var buildCmd = &cobra.Command{
	Use:   "build [target]",
	Short: "Build an app or action",
	Long: `Build a specific app, an action within an app, or all apps.
Examples:
  simple build com.example.todo/add_item
  simple build com.example.todo
  simple build --all`,
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx, stop := notifyInterrupts(cmd.Context())
		defer stop()
		return runBuildWithOptions(ctx, fsx.OSFileSystem{}, args, nil, "auto")
	},
}

func init() {
	RootCmd.AddCommand(buildCmd)
	buildCmd.Flags().BoolVar(&buildAll, "all", false, "build all actions in all apps")
	buildCmd.Flags().IntVar(&concurrency, "concurrency", 0, "number of parallel builds (default: number of CPU cores)")
}

// runBuild executes the build process.
// It orchestrates tool setup, target resolution, and parallel build execution.
func runBuild(fsys fsx.FileSystem, args []string) error {
	return runBuildWithJSONWriter(context.Background(), fsys, args, nil)
}

func runBuildWithJSONWriter(ctx context.Context, fsys fsx.FileSystem, args []string, jsonWriter io.Writer) error {
	return runBuildWithOptions(ctx, fsys, args, jsonWriter, "auto")
}

func runBuildWithOptions(ctx context.Context, fsys fsx.FileSystem, args []string, jsonWriter io.Writer, progressSetting string) error {
	return runBuildWithOptionsMode(ctx, fsys, args, jsonWriter, progressSetting, false)
}

func runBuildWithOptionsMode(ctx context.Context, fsys fsx.FileSystem, args []string, jsonWriter io.Writer, progressSetting string, allowEmptyApp bool) error {
	// Validate arguments first
	if buildAll {
		if len(args) > 0 {
			return fmt.Errorf("cannot use --all with a target argument")
		}
	} else {
		if len(args) == 0 {
			return fmt.Errorf("requires a target argument or --all flag")
		}
	}
	ctx = context.WithValue(ctx, buildProgressSettingKey{}, progressSetting)

	opts := build.BuildOptions{
		Concurrency: concurrency,
		Verbose:     !jsonOutput,
		JSONOutput:  jsonOutput,
	}
	manager := build.NewBuildManager(opts)
	if err := ensureBuildMetadataPackages(ctx, fsys, args); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("build interrupted: %w", ctx.Err())
		}
		return fmt.Errorf("failed to install required npm packages: %w", err)
	}

	// Phase 1: Ensure Tools
	// We need specific binaries (scl-parser, javy, wasm-opt, esbuild) to be present.
	// This step downloads them if missing.
	toolKeys := []string{"scl-parser", "javy", "wasm-opt"}
	if !jsonOutput {
		if err := runBuildProgress(ctx, progressSetting, toolKeys, func(_ context.Context, report build.ProgressReporter) {
			_ = ensureBuildTools(manager, report)
		}); err != nil {
			if ctx.Err() != nil {
				return fmt.Errorf("build interrupted: %w", ctx.Err())
			}
			return fmt.Errorf("failed to ensure tools: %w", err)
		}
	} else {
		if err := ensureBuildTools(manager, nil); err != nil {
			return fmt.Errorf("failed to ensure tools: %w", err)
		}
	}

	// Phase 2: Build Actions and Spaces in parallel
	// Validate authored view configuration before producing build artifacts.
	if root, err := build.FindWorkspaceRoot(); err == nil {
		var dirs []string
		if buildAll {
			dirs, err = viewAppDirs(fsys, root, nil)
		} else if target, resolveErr := resolveBuildTarget(fsys, args[0]); resolveErr == nil && !target.action && !target.space && target.appID != "" {
			dirs, err = viewAppDirs(fsys, root, []string{target.appID})
		}
		if err != nil {
			return err
		}
		if len(dirs) > 0 {
			findings, checkErr := validateWorkspaceViews(fsys, root, dirs)
			if checkErr != nil {
				return fmt.Errorf("failed to validate views: %w", checkErr)
			}
			if len(findings) > 0 {
				var messages []string
				for _, finding := range findings {
					messages = append(messages, fmt.Sprintf("%s:%d: %s", finding.File, finding.Line, finding.Rule))
				}
				return fmt.Errorf("view validation failed:\n%s", strings.Join(messages, "\n"))
			}
		}
	}
	if buildAll {
		return buildAllAppsWithJSONWriter(ctx, manager, fsys, jsonWriter)
	}

	target := args[0]
	if allowEmptyApp {
		return buildTargetWithJSONWriterMode(ctx, manager, fsys, target, jsonWriter, true)
	}
	return buildTargetWithJSONWriter(ctx, manager, fsys, target, jsonWriter)
}

func ensureBuildMetadataPackages(ctx context.Context, fsys fsx.FileSystem, args []string) error {
	var actionDirs []string
	if buildAll {
		apps, err := fsys.ReadDir("apps")
		if err != nil {
			return nil
		}
		for _, app := range apps {
			if !app.IsDir() {
				continue
			}
			actions, err := findBuildActions(filepath.Join("apps", app.Name()))
			if err == nil {
				actionDirs = append(actionDirs, actions...)
			}
		}
	} else {
		resolved, err := resolveBuildTarget(fsys, args[0])
		if err != nil {
			return nil
		}
		if resolved.action {
			actionDirs = []string{resolved.path}
		} else {
			actionDirs = resolved.actions
		}
	}
	for _, dir := range actionDirs {
		language, err := build.DetectActionLanguage(dir)
		if err == nil && language == build.LanguageTypeScript {
			return ensureMetadataPackagesFor(ctx)
		}
	}
	return nil
}

// runWithProgress runs a function while displaying a progress UI (Bubble Tea).
func runWithProgress(parent context.Context, keys []string, runFn func(context.Context, build.ProgressReporter)) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	model := cancelBuildOnKeyModel{Model: ui.NewModel(keys), cancel: cancel}
	programOptions := make([]tea.ProgramOption, 0, 1)
	if !progressInputIsTerminal(os.Stdin) {
		programOptions = append(programOptions, tea.WithInput(nil))
	}
	programOptions = append(programOptions, tea.WithoutSignalHandler())
	p := tea.NewProgram(model, programOptions...)

	stopParent := context.AfterFunc(parent, func() {
		cancel()
		p.Send(tea.Quit())
	})
	defer stopParent()
	done := make(chan struct{})
	go func() {
		defer close(done)
		reporter := func(item, status string, done bool, err error) {
			p.Send(ui.ProgressMsg{
				ID:      item,
				Message: status,
				Done:    done,
				Error:   err,
			})
		}
		runFn(ctx, reporter)
		p.Send(tea.Quit())
	}()

	_, err := p.Run()
	if err != nil {
		cancel()
	}
	<-done
	if err == nil {
		err = ctx.Err()
	}
	return err
}

type cancelBuildOnKeyModel struct {
	tea.Model
	cancel context.CancelFunc
}

func (m cancelBuildOnKeyModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if key, ok := msg.(tea.KeyMsg); ok && key.Type == tea.KeyCtrlC {
		m.cancel()
	}
	model, cmd := m.Model.Update(msg)
	m.Model = model
	return m, cmd
}

func runBuildProgress(ctx context.Context, setting string, keys []string, runFn func(context.Context, build.ProgressReporter)) error {
	mode, err := progressModeFor(os.Stderr, jsonOutput, setting)
	if err != nil {
		return err
	}
	switch mode {
	case progressNone:
		runFn(ctx, nil)
		return ctx.Err()
	case progressPlain:
		runFn(ctx, func(item, status string, done bool, err error) {
			if err != nil {
				fmt.Fprintf(os.Stderr, "%s: %s: %v\n", item, status, err)
				return
			}
			fmt.Fprintf(os.Stderr, "%s: %s\n", item, status)
		})
		return ctx.Err()
	default:
		return runBuildTTYProgress(ctx, keys, runFn)
	}
}

func progressInputIsTerminal(input *os.File) bool {
	if input == nil {
		return false
	}
	fd := input.Fd()
	return isatty.IsTerminal(fd) || isatty.IsCygwinTerminal(fd)
}

// buildAllApps traverses the 'apps' directory to find and build all actions and spaces in parallel.
func buildAllApps(manager *build.BuildManager, fsys fsx.FileSystem) error {
	return buildAllAppsWithJSONWriter(context.Background(), manager, fsys, nil)
}

func buildAllAppsWithJSONWriter(ctx context.Context, manager *build.BuildManager, fsys fsx.FileSystem, jsonWriter io.Writer) error {
	appsDir := "apps"
	if !scaffold.PathExists(fsys, appsDir) {
		return fmt.Errorf("apps directory not found")
	}

	entries, err := fsys.ReadDir(appsDir)
	if err != nil {
		return fmt.Errorf("failed to read apps directory: %w", err)
	}

	var allActionDirs []string
	var allSpaceDirs []string
	for _, entry := range entries {
		if entry.IsDir() {
			appDir := filepath.Join(appsDir, entry.Name())
			actionDirs, err := findBuildActions(appDir)
			if err == nil {
				for _, actionDir := range actionDirs {
					absDir, err := filepath.Abs(actionDir)
					if err == nil {
						allActionDirs = append(allActionDirs, absDir)
					}
				}
			}
			// Find spaces
			spaceDirs, err := findBuildSpaces(appDir)
			if err == nil {
				for _, spaceDir := range spaceDirs {
					absDir, err := filepath.Abs(spaceDir)
					if err == nil {
						allSpaceDirs = append(allSpaceDirs, absDir)
					}
				}
			}
		}
	}
	targets := make([]buildAgentTarget, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			targets = append(targets, buildAgentTarget{appID: entry.Name(), fsys: fsys})
		}
	}

	if len(allActionDirs) == 0 && len(allSpaceDirs) == 0 {
		findings, err := collectAgentProblems(fsys, targets)
		if err != nil {
			return err
		}
		hasAgents := false
		for _, target := range targets {
			declared, err := appHasAgentDeclarations(fsys, target.appID)
			if err != nil {
				return err
			}
			hasAgents = hasAgents || declared
		}
		for i := range targets {
			targets[i].checked = true
			targets[i].problems = findings[i].problems
		}
		if len(agentProblems(findings)) > 0 || hasAgents {
			return runAllBuildTargets(ctx, manager, nil, nil, jsonWriter, targets...)
		}
		if jsonOutput {
			return printBuildJSON(jsonWriter, map[string]interface{}{"status": "success", "actions": []string{}, "spaces": []string{}, "agent_problems": []agentProblemJSON{}})
		}
		fmt.Println("No actions or spaces found to build.")
		return nil
	}

	return runAllBuildTargets(ctx, manager, allActionDirs, allSpaceDirs, jsonWriter, targets...)
}

func buildTargetWithJSONWriter(ctx context.Context, manager *build.BuildManager, fsys fsx.FileSystem, target string, jsonWriter io.Writer) error {
	return buildTargetWithJSONWriterMode(ctx, manager, fsys, target, jsonWriter, false)
}

func buildTargetWithJSONWriterMode(ctx context.Context, manager *build.BuildManager, fsys fsx.FileSystem, target string, jsonWriter io.Writer, allowEmptyApp bool) error {
	resolved, err := resolveBuildTarget(fsys, target)
	if err != nil {
		return err
	}
	if resolved.action {
		return runAllBuildTargetsWithJSONWriter(ctx, manager, []string{resolved.path}, nil, jsonWriter)
	}
	if resolved.space {
		return runAllBuildTargetsWithJSONWriter(ctx, manager, nil, []string{resolved.path}, jsonWriter)
	}
	if len(resolved.actions) == 0 && len(resolved.spaces) == 0 {
		if resolved.appID != "" {
			return buildEmptyAppTargetWithJSONWriterMode(ctx, manager, fsys, target, resolved.appID, jsonWriter, allowEmptyApp)
		}
		return fmt.Errorf("no actions or spaces found in %s", target)
	}
	if resolved.appID != "" {
		return runAllBuildTargetsWithJSONWriter(ctx, manager, resolved.actions, resolved.spaces, jsonWriter, buildAgentTarget{appID: resolved.appID, fsys: fsys})
	}
	return runAllBuildTargetsWithJSONWriter(ctx, manager, resolved.actions, resolved.spaces, jsonWriter)
}

type resolvedBuildTarget struct {
	path    string
	actions []string
	spaces  []string
	appID   string
	action  bool
	space   bool
}

// resolveBuildTarget is shared by build and deps update so both accept the
// same app, action, space, path, and app/action shorthand forms.
func resolveBuildTarget(fsys fsx.FileSystem, target string) (resolvedBuildTarget, error) {
	targetPath := target
	if !scaffold.PathExists(fsys, targetPath) {
		// Try resolving as app/action
		// This assumes running from root
		// If target is like "com.example.todo", check apps/com.example.todo
		targetPath = filepath.Join("apps", target)
	}

	if !scaffold.PathExists(fsys, targetPath) {
		// Try handling "app/action" shorthand by checking "apps/app/actions/action"
		parts := strings.Split(target, "/")
		if len(parts) == 2 {
			implicitPath := filepath.Join("apps", parts[0], "actions", parts[1])
			if scaffold.PathExists(fsys, implicitPath) {
				targetPath = implicitPath
			}
		}
	}

	if !scaffold.PathExists(fsys, targetPath) {
		return resolvedBuildTarget{}, fmt.Errorf("build target '%s' not found", target)
	}

	// Convert to absolute path to ensure tools (like esbuild) have correct working directory context
	absPath, err := filepath.Abs(targetPath)
	if err != nil {
		return resolvedBuildTarget{}, fmt.Errorf("failed to get absolute path for %s: %w", targetPath, err)
	}
	targetPath = absPath

	if build.IsActionDir(targetPath) {
		return resolvedBuildTarget{path: targetPath, action: true}, nil
	}
	if build.IsSpaceDir(targetPath) {
		return resolvedBuildTarget{path: targetPath, space: true}, nil
	}

	actionDirs, err := findBuildActions(targetPath)
	if err != nil {
		return resolvedBuildTarget{}, fmt.Errorf("failed to find actions in %s: %w", targetPath, err)
	}
	spaceDirs, err := findBuildSpaces(targetPath)
	if err != nil {
		return resolvedBuildTarget{}, fmt.Errorf("failed to find spaces in %s: %w", targetPath, err)
	}
	appID, _ := appIDForPath(targetPath)
	return resolvedBuildTarget{path: targetPath, actions: actionDirs, spaces: spaceDirs, appID: appID}, nil
}

func buildSingleActionTarget(manager *build.BuildManager, actionDir string) error {
	return runBuildAll(manager, []string{actionDir}, nil)
}

func buildEmptyAppTarget(manager *build.BuildManager, fsys fsx.FileSystem, target, appID string) error {
	return buildEmptyAppTargetWithJSONWriter(context.Background(), manager, fsys, target, appID, nil)
}

func buildEmptyAppTargetWithJSONWriter(ctx context.Context, manager *build.BuildManager, fsys fsx.FileSystem, target, appID string, jsonWriter io.Writer) error {
	return buildEmptyAppTargetWithJSONWriterMode(ctx, manager, fsys, target, appID, jsonWriter, false)
}

func buildEmptyAppTargetWithJSONWriterMode(ctx context.Context, manager *build.BuildManager, fsys fsx.FileSystem, target, appID string, jsonWriter io.Writer, allowEmptyApp bool) error {
	targetInfo := buildAgentTarget{appID: appID, fsys: fsys}
	findings, err := collectAgentProblems(fsys, []buildAgentTarget{targetInfo})
	if err != nil {
		return err
	}
	declared, err := appHasAgentDeclarations(fsys, appID)
	if err != nil {
		return err
	}
	targetInfo.checked = true
	targetInfo.problems = findings[0].problems
	if declared || len(targetInfo.problems) > 0 {
		return runAllBuildTargetsWithJSONWriter(ctx, manager, nil, nil, jsonWriter, targetInfo)
	}
	if allowEmptyApp {
		return nil
	}
	return fmt.Errorf("no actions or spaces found in %s", target)
}

func appIDForPath(path string) (string, bool) {
	appsRoot, err := filepath.Abs("apps")
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(appsRoot, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || strings.Contains(rel, string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

func appHasAgentDeclarations(fsys fsx.FileSystem, appID string) (bool, error) {
	if _, err := fsys.Stat(filepath.Join("apps", filepath.FromSlash(appID), "records")); errors.Is(err, fs.ErrNotExist) || errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, fmt.Errorf("failed to find records for app %q: %w", appID, err)
	}
	declared, err := hasBuildAgentDeclarations(fsys, ".", appID)
	if err != nil {
		return false, fmt.Errorf("failed to read agent declarations for app %q: %w", appID, err)
	}
	return declared, nil
}

func checkAppAgents(fsys fsx.FileSystem, appID string) ([]agents.Problem, error) {
	return checkBuildAgents(fsys, ".", appID)
}

func checkAppAgentsAt(fsys fsx.FileSystem, appID, appDir string) ([]agents.Problem, error) {
	canonicalDir := filepath.Clean(filepath.Join("apps", filepath.FromSlash(appID)))
	if filepath.Clean(appDir) == canonicalDir {
		return checkAppAgents(fsys, appID)
	}
	return checkBuildAgentsAt(fsys, ".", appID, appDir)
}

func collectAgentProblems(fsys fsx.FileSystem, targets []buildAgentTarget) ([]appAgentProblems, error) {
	findings := make([]appAgentProblems, 0, len(targets))
	for _, target := range targets {
		if target.checked {
			findings = append(findings, appAgentProblems{appID: target.appID, problems: target.problems})
			continue
		}
		if target.fsys != nil {
			fsys = target.fsys
		}
		problems, err := checkAppAgents(fsys, target.appID)
		if err != nil {
			return nil, fmt.Errorf("failed to check agents for app %q: %w", target.appID, err)
		}
		findings = append(findings, appAgentProblems{appID: target.appID, problems: problems})
	}
	return findings, nil
}

func agentProblems(findings []appAgentProblems) []agents.Problem {
	var problems []agents.Problem
	for _, finding := range findings {
		problems = append(problems, finding.problems...)
	}
	return problems
}

type agentProblemJSON struct {
	File string `json:"file"`
	Line int    `json:"line"`
	Rule string `json:"rule"`
}

func agentProblemsJSON(problems []agents.Problem) []agentProblemJSON {
	result := make([]agentProblemJSON, 0, len(problems))
	for _, problem := range problems {
		result = append(result, agentProblemJSON{File: problem.File, Line: problem.Line, Rule: problem.Rule})
	}
	return result
}

func writeAgentProblems(w io.Writer, appID string, problems []agents.Problem) {
	count := len(problems)
	thing := "things"
	if count == 1 {
		thing = "thing"
	}
	_, _ = fmt.Fprintf(w, "%s: %d %s left:\n", appID, count, thing)
	for _, problem := range problems {
		if problem.Line == 0 {
			_, _ = fmt.Fprintf(w, "%s: %s\n", problem.File, problem.Rule)
		} else {
			_, _ = fmt.Fprintf(w, "%s:%d: %s\n", problem.File, problem.Line, problem.Rule)
		}
	}
}

// appProblemCount says "app" because the count covers every app-level check
// (unfinished markers, record file names, agent links), not only agents.
func appProblemCount(count int) string {
	noun := "problems"
	if count == 1 {
		noun = "problem"
	}
	return fmt.Sprintf("%d app %s", count, noun)
}

// buildResult is the outcome of building one action or space.
type buildResult struct {
	name    string
	isSpace bool
	err     error
	// notes is what the action's metadata step wrote to its error stream, such
	// as a limit its description leaves out. Shown to the author, and never a
	// reason for the build to fail.
	notes string
}

// printBuildNotes writes each action's notes to w, one action after another in
// the order the actions were given, so notes from actions built in parallel
// never mix. It writes nothing when no action has notes.
func printBuildNotes(w io.Writer, results []buildResult) {
	for _, r := range results {
		if r.notes == "" {
			continue
		}

		_, _ = fmt.Fprintf(w, "\n⚠️  [Action] %s:\n", r.name)
		for _, line := range strings.Split(r.notes, "\n") {
			_, _ = fmt.Fprintf(w, "   %s\n", line)
		}
	}
}

// runBuildAll builds actions and spaces together in a single parallel pool.
// This ensures maximum utilization of CPU cores by not waiting for all actions
// to finish before starting space builds.
func runBuildAll(manager *build.BuildManager, actionDirs, spaceDirs []string, agentTargets ...buildAgentTarget) error {
	return runAllBuildTargetsWithJSONWriter(context.Background(), manager, actionDirs, spaceDirs, nil, agentTargets...)
}

func runAllBuildTargetsWithJSONWriter(ctx context.Context, manager *build.BuildManager, actionDirs, spaceDirs []string, jsonWriter io.Writer, agentTargets ...buildAgentTarget) error {
	totalCount := len(actionDirs) + len(spaceDirs)
	results := make([]buildResult, totalCount)
	var progressErr error

	// Collect all names for the progress UI
	var allNames []string
	for _, dir := range actionDirs {
		allNames = append(allNames, "[Action] "+filepath.Base(dir))
	}
	for _, dir := range spaceDirs {
		allNames = append(allNames, " [Space] "+filepath.Base(dir))
	}

	buildFn := func(runCtx context.Context, report build.ProgressReporter) {
		workers := make([]buildWorker, totalCount)
		for i, dir := range actionDirs {
			workers[i] = buildWorker{name: filepath.Base(dir), run: func(workerCtx context.Context) buildResult {
				var reporter build.ProgressReporter
				if report != nil {
					reporter = func(item, status string, done bool, err error) {
						report("[Action] "+item, status, done, err)
					}
				}
				res := manager.BuildAction(workerCtx, dir, reporter)
				return buildResult{name: res.ActionName, isSpace: false, err: res.Error, notes: res.Notes}
			}}
		}
		for i, dir := range spaceDirs {
			workers[len(actionDirs)+i] = buildWorker{name: filepath.Base(dir), isSpace: true, run: func(workerCtx context.Context) buildResult {
				var reporter build.ProgressReporter
				if report != nil {
					reporter = func(item, status string, done bool, err error) {
						report(" [Space] "+item, status, done, err)
					}
				}
				res := manager.BuildSpace(workerCtx, dir, reporter)
				return buildResult{name: res.SpaceName, isSpace: true, err: res.Error}
			}}
		}
		results = runBuildWorkers(runCtx, manager.BuildConcurrency(), workers)
	}

	if !jsonOutput && totalCount > 0 {
		progressErr = runBuildProgress(ctx, buildProgressSetting(ctx), allNames, buildFn)
	} else {
		buildFn(ctx, nil)
		progressErr = ctx.Err()
	}

	// Summarize results
	var actionSuccesses, actionFailures, spaceSuccesses, spaceFailures int
	var failedActions, failedSpaces []string
	errors := make(map[string]string)
	warnings := make(map[string]string)

	for _, r := range results {
		if r.notes != "" {
			warnings[r.name] = r.notes
		}
		if r.isSpace {
			if r.err != nil {
				spaceFailures++
				failedSpaces = append(failedSpaces, r.name)
				errors[r.name] = r.err.Error()
			} else {
				spaceSuccesses++
			}
		} else {
			if r.err != nil {
				actionFailures++
				failedActions = append(failedActions, r.name)
				errors[r.name] = r.err.Error()
			} else {
				actionSuccesses++
			}
		}
	}

	totalFailures := actionFailures + spaceFailures
	var agentFindings []appAgentProblems
	if len(agentTargets) > 0 {
		var err error
		agentFindings, err = collectAgentProblems(agentTargets[0].fsys, agentTargets)
		if err != nil {
			return err
		}
	}
	agentProblemList := agentProblems(agentFindings)

	// Printed after the progress view has closed, for the reason given for
	// failures below, and only in plain mode: under --json they are the
	// "warnings" member, so the normal output stays one JSON document.
	if !jsonOutput {
		printBuildNotes(os.Stderr, results)
	}
	printBuildLockNotice(actionDirs, spaceDirs, os.Stderr)

	if jsonOutput {
		status := "complete"
		if totalFailures > 0 || len(agentProblemList) > 0 {
			status = "failed"
		}
		document := map[string]interface{}{
			"status":        status,
			"total":         totalCount,
			"success":       actionSuccesses + spaceSuccesses,
			"failed":        totalFailures,
			"failedActions": failedActions,
			"failedSpaces":  failedSpaces,
			"errors":        errors,
			"warnings":      warnings,
		}
		if len(agentTargets) > 0 {
			document["agent_problems"] = agentProblemsJSON(agentProblemList)
		}
		if err := printBuildJSON(jsonWriter, document); err != nil {
			return err
		}
		// Fall through to the failure below rather than returning here. The
		// summary is written to stdout either way, but a build that produced no
		// artifact has to say so in the only channel a pipeline reads without
		// parsing anything: the exit status. Returning nil here made every
		// '--json build' succeed, however many actions failed.
	} else if totalFailures > 0 {
		// WHY A FAILURE IS PRINTED HERE AND NOT REPORTED AS PROGRESS.
		//
		// The progress view is an in-place repaint: a row is overwritten by the
		// next status the same target reports, and the whole frame is cleared
		// when the program quits. Anything written into it is gone before it can
		// be read, so a build's failures were counted here and their text thrown
		// away — the run said how many targets failed and never once said why.
		//
		// So the reasons are written after the view has torn down, where they
		// stay on screen. Ordered by results rather than by a map, so a run
		// prints the same list in the same order twice.
		fmt.Fprintln(os.Stderr)
		for _, r := range results {
			if r.err == nil {
				continue
			}

			kind := "Action"
			if r.isSpace {
				kind = "Space"
			}

			fmt.Fprintf(os.Stderr, "❌ [%s] %s: %v\n", kind, r.name, r.err)
		}
		fmt.Fprintln(os.Stderr)
	}
	if !jsonOutput {
		for _, finding := range agentFindings {
			if len(finding.problems) > 0 {
				writeAgentProblems(os.Stderr, finding.appID, finding.problems)
			}
		}
		if len(agentProblemList) > 0 {
			fmt.Fprintf(os.Stderr, "Build failed because of %s.\n", appProblemCount(len(agentProblemList)))
		}
	}

	// THE OUTCOME IS THE SAME IN BOTH OUTPUT MODES.
	//
	// A failed build reported as JSON used to exit zero: the summary was printed
	// and returned as success, so the machine-readable mode — the one a pipeline
	// uses — was the one that could not fail. A gate that only closes when a
	// human is watching is not a gate.
	if progressErr != nil {
		return fmt.Errorf("build interrupted: %w", progressErr)
	}
	if totalFailures > 0 {
		var parts []string
		if actionFailures > 0 {
			parts = append(parts, fmt.Sprintf("%d action(s)", actionFailures))
		}
		if spaceFailures > 0 {
			parts = append(parts, fmt.Sprintf("%d space(s)", spaceFailures))
		}

		if len(agentProblemList) > 0 {
			return fmt.Errorf("%s failed to build; build failed because of %s", strings.Join(parts, " and "), appProblemCount(len(agentProblemList)))
		}
		return fmt.Errorf("%s failed to build", strings.Join(parts, " and "))
	}
	if len(agentProblemList) > 0 {
		return fmt.Errorf("build failed because of %s", appProblemCount(len(agentProblemList)))
	}
	return nil
}

func buildProgressSetting(ctx context.Context) string {
	setting, ok := ctx.Value(buildProgressSettingKey{}).(string)
	if !ok || setting == "" {
		return "auto"
	}
	return setting
}

func printBuildJSON(out io.Writer, document interface{}) error {
	if out != nil {
		return printJSONTo(out, document)
	}
	return printJSON(document)
}

type buildWorker struct {
	name    string
	isSpace bool
	run     func(context.Context) buildResult
}

func runBuildWorkers(ctx context.Context, concurrency int, workers []buildWorker) []buildResult {
	results := make([]buildResult, len(workers))
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	for i, worker := range workers {
		wg.Add(1)
		go func(index int, worker buildWorker) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				results[index] = buildResult{name: worker.name, isSpace: worker.isSpace, err: ctx.Err()}
				return
			}
			defer func() { <-sem }()
			if err := ctx.Err(); err != nil {
				results[index] = buildResult{name: worker.name, isSpace: worker.isSpace, err: err}
				return
			}
			results[index] = worker.run(ctx)
			if ctx.Err() != nil && results[index].err == nil {
				results[index].err = ctx.Err()
			}
		}(i, worker)
	}
	wg.Wait()
	return results
}

func printBuildLockNotice(actionDirs, spaceDirs []string, out io.Writer) {
	folders, err := npmFolders(fsx.OSFileSystem{}, actionDirs, spaceDirs)
	if err != nil {
		return
	}
	var paths []string
	for _, dir := range folders {
		check, err := checkDependencyLock(dir)
		if err != nil || (check.state != dependencyLockUntracked && check.state != dependencyLockUncommitted) {
			continue
		}
		root := check.root
		if resolvedRoot, err := filepath.EvalSymlinks(root); err == nil {
			root = resolvedRoot
		}
		lockPath := filepath.Join(dir, "package-lock.json")
		if absLock, err := filepath.Abs(lockPath); err == nil {
			lockPath = absLock
		}
		if resolvedLock, err := filepath.EvalSymlinks(lockPath); err == nil {
			lockPath = resolvedLock
		}
		rel, err := filepath.Rel(root, lockPath)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		paths = append(paths, filepath.ToSlash(rel))
	}
	if len(paths) > 0 {
		slices.Sort(paths)
		_, _ = fmt.Fprintf(out, "Dependency lock files not committed (commit before deploy): %s\n", strings.Join(paths, ", "))
	}
}
