package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"

	"simple-cli/internal/agents"
	"simple-cli/internal/build"
	"simple-cli/internal/config"
	"simple-cli/internal/fsx"
)

func defaultLintSCLParser() (config.SCLParser, error) {
	parserPath, err := build.EnsureSCLParser(nil)
	if err != nil {
		return nil, err
	}
	return &config.DefaultSCLParser{ParserPath: parserPath}, nil
}

type parsedSCLFile struct {
	path   string
	blocks []config.SCLBlock
}

type lintSCLRecordCheckFS struct {
	fsx.FileSystem
	unreadable map[string]struct{}
}

func (f lintSCLRecordCheckFS) ReadFile(path string) ([]byte, error) {
	if _, ok := f.unreadable[filepath.Clean(path)]; ok {
		return []byte{}, nil
	}
	return f.FileSystem.ReadFile(path)
}

type sclBlockLocation struct {
	path string
	line int
}

// checkSCLWorkspace reads and parses each source file before applying record checks.
func checkSCLWorkspace(fsys fsx.FileSystem, root string, scanRoots, appDirs []string, parser config.SCLParser) ([]string, error) {
	if parser == nil {
		return nil, fmt.Errorf("SCL parser is required")
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve workspace root: %w", err)
	}
	files := make(map[string]struct{})
	for _, scanRoot := range scanRoots {
		if !filepath.IsAbs(scanRoot) {
			scanRoot = filepath.Join(root, scanRoot)
		}
		if filepath.Clean(scanRoot) == filepath.Clean(root) {
			if err := addSCLFileIfPresent(fsys, filepath.Join(root, "simple.scl"), files); err != nil {
				return nil, fmt.Errorf("failed to find SCL files under %s: %w", relativeLintPath(root, scanRoot), err)
			}
			for _, appDir := range appDirs {
				if err := collectAppSCLFiles(fsys, root, appDir, files); err != nil {
					return nil, fmt.Errorf("failed to find SCL files under %s: %w", relativeLintPath(root, appDir), err)
				}
			}
		} else if err := collectAppSCLFiles(fsys, root, scanRoot, files); err != nil {
			return nil, fmt.Errorf("failed to find SCL files under %s: %w", relativeLintPath(root, scanRoot), err)
		}
	}
	paths := make([]string, 0, len(files))
	for path := range files {
		paths = append(paths, path)
	}
	sort.Strings(paths)

	var findings []string
	unreadable := make(map[string]struct{})
	parsedFiles := make([]parsedSCLFile, 0, len(paths))
	for _, path := range paths {
		_, err := fsys.ReadFile(path)
		if err != nil {
			findings = append(findings, fmt.Sprintf("%s:0: failed to read SCL file: %v", relativeLintPath(root, path), err))
			unreadable[filepath.Clean(path)] = struct{}{}
			continue
		}
		blocks, err := parser.Parse(path)
		if err != nil {
			findings = append(findings, formatSCLParseFinding(root, path, err))
			continue
		}
		parsedFiles = append(parsedFiles, parsedSCLFile{path: path, blocks: blocks})
	}
	findings = append(findings, repeatedSCLBlockFindings(root, appDirs, parsedFiles)...)
	parsedOutputs := make(map[string][]byte, len(parsedFiles))
	for _, file := range parsedFiles {
		findings = append(findings, viewLintFindings(root, file)...)
		output, err := json.Marshal(file.blocks)
		if err != nil {
			findings = append(findings, fmt.Sprintf("%s:0: failed to encode parser output: %v", relativeLintPath(root, file.path), err))
			continue
		}
		parsedOutputs[filepath.Clean(file.path)] = output
	}
	recordCheckFS := lintSCLRecordCheckFS{FileSystem: fsys, unreadable: unreadable}

	for _, appDir := range appDirs {
		appID := appIDFromSCLAppDir(root, appDir)
		if appID == "" {
			return nil, fmt.Errorf("SCL record checks require an app directory under %s/apps: %s", root, appDir)
		}
		problems, err := agents.CheckWithParsed(recordCheckFS, root, appID, parsedOutputs)
		if err != nil {
			findings = append(findings, fmt.Sprintf("apps/%s/records:0: failed to run build record checks: %v", appID, err))
			continue
		}
		for _, problem := range problems {
			findings = append(findings, fmt.Sprintf("%s:%d: %s", filepath.ToSlash(problem.File), problem.Line, problem.Rule))
		}
	}
	sort.Strings(findings)
	return findings, nil
}

func collectAppSCLFiles(fsys fsx.FileSystem, workspaceRoot, appDir string, files map[string]struct{}) error {
	if !filepath.IsAbs(appDir) {
		appDir = filepath.Join(workspaceRoot, appDir)
	}
	appDir = filepath.Clean(appDir)
	for _, name := range []string{"app.scl", "tables.scl"} {
		if err := addSCLFileIfPresent(fsys, filepath.Join(appDir, name), files); err != nil {
			return err
		}
	}
	for _, name := range []string{"security", "scripts", "records", "assets", "knowledge"} {
		dir := filepath.Join(appDir, name)
		if err := collectSCLFiles(fsys, dir, files); err != nil {
			return err
		}
	}
	// simple deploy reads only built space distributions, so source files beside
	// dist must not enter the parser check.
	spacesDir := filepath.Join(appDir, "spaces")
	spaceEntries, err := fsys.ReadDir(spacesDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, entry := range spaceEntries {
		if !entry.IsDir() {
			continue
		}
		if err := collectSCLFiles(fsys, filepath.Join(spacesDir, entry.Name(), "dist"), files); err != nil {
			return err
		}
	}
	// simple build uses the same record collector for agent checks; include any
	// records it finds even when the deployable subtree walk differs.
	recordFiles, err := agents.SCLFiles(fsys, filepath.Join(appDir, "records"))
	if err != nil {
		return err
	}
	for _, path := range recordFiles {
		files[filepath.Clean(path)] = struct{}{}
	}
	return nil
}

func addSCLFileIfPresent(fsys fsx.FileSystem, path string, files map[string]struct{}) error {
	if _, err := fsys.Stat(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	files[filepath.Clean(path)] = struct{}{}
	return nil
}

func collectSCLFiles(fsys fsx.FileSystem, root string, files map[string]struct{}) error {
	if isSCLDirectorySymlink(fsys, root) {
		return nil
	}
	entries, err := fsys.ReadDir(root)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		path := filepath.Join(root, entry.Name())
		if entry.IsDir() {
			if entry.Name() == "coverage" {
				continue
			}
			if err := collectSCLFiles(fsys, path, files); err != nil {
				return err
			}
			continue
		}
		if strings.EqualFold(filepath.Ext(entry.Name()), ".scl") {
			files[path] = struct{}{}
		}
	}
	return nil
}

func isSCLDirectorySymlink(fsys fsx.FileSystem, path string) bool {
	lstatFS, ok := fsys.(interface {
		Lstat(string) (fs.FileInfo, error)
	})
	if !ok {
		return false
	}
	info, err := lstatFS.Lstat(path)
	return err == nil && info.Mode()&fs.ModeSymlink != 0
}

func formatSCLParseFinding(root, path string, err error) string {
	line, message := sclParserError(err)
	if line == 0 {
		return fmt.Sprintf("%s:0: parser did not report a line: %s", relativeLintPath(root, path), message)
	}
	return fmt.Sprintf("%s:%d: %s", relativeLintPath(root, path), line, message)
}

func sclParserError(err error) (int, string) {
	message := strings.TrimSpace(err.Error())
	const prefix = "scl-parser failed:"
	if strings.HasPrefix(message, prefix) {
		output := strings.TrimSpace(strings.TrimPrefix(message, prefix))
		var detail struct {
			Error string `json:"error"`
			Line  int    `json:"line"`
		}
		if json.Unmarshal([]byte(output), &detail) == nil && detail.Error != "" {
			return detail.Line, detail.Error
		}
		return 0, output
	}
	return 0, message
}

func repeatedSCLBlockFindings(root string, appDirs []string, files []parsedSCLFile) []string {
	byDefinition := make(map[string][]sclBlockLocation)
	definitionNames := make(map[string]string)
	for _, file := range files {
		appDir := containingSCLApp(root, appDirs, file.path)
		if appDir == "" {
			continue
		}
		occurrences := make(map[string]int)
		for _, block := range file.blocks {
			if block.Type != "block" || !hasSCLBlockName(block.Name) {
				continue
			}
			encodedName, err := json.Marshal(block.Name)
			if err != nil {
				continue
			}
			definition := appDir + "\x00" + block.Key + "\x00" + string(encodedName)
			occurrence := occurrences[definition]
			occurrences[definition] = occurrence + 1
			byDefinition[definition] = append(byDefinition[definition], sclBlockLocation{
				path: relativeLintPath(root, file.path), line: block.NameLoc.Line,
			})
			definitionNames[definition] = fmt.Sprint(block.Name)
		}
	}

	var findings []string
	for definition, locations := range byDefinition {
		if len(locations) < 2 {
			continue
		}
		parts := strings.Split(definition, "\x00")
		kind := parts[1]
		for _, location := range locations {
			findings = append(findings, fmt.Sprintf("%s:%d: duplicate block name: kind %q name %q is defined more than once", location.path, location.line, kind, definitionNames[definition]))
		}
	}
	return findings
}

func hasSCLBlockName(name any) bool {
	switch value := name.(type) {
	case nil:
		return false
	case string:
		return strings.TrimSpace(value) != ""
	case []any:
		return len(value) > 0
	default:
		return true
	}
}

func containingSCLApp(root string, appDirs []string, path string) string {
	for _, appDir := range appDirs {
		if !filepath.IsAbs(appDir) {
			appDir = filepath.Join(root, appDir)
		}
		appDir = filepath.Clean(appDir)
		rel, err := filepath.Rel(appDir, path)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return appDir
		}
	}
	return ""
}

func appIDFromSCLAppDir(root, appDir string) string {
	if !filepath.IsAbs(appDir) {
		appDir = filepath.Join(root, appDir)
	}
	appsRoot := filepath.Join(root, "apps")
	rel, err := filepath.Rel(appsRoot, filepath.Clean(appDir))
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || strings.Contains(rel, string(filepath.Separator)) {
		return ""
	}
	return filepath.ToSlash(rel)
}

func relativeLintPath(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(rel)
}
