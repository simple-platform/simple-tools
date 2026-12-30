package cli

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"simple-cli/internal/agents"
	"simple-cli/internal/build"
	"simple-cli/internal/config"
	"simple-cli/internal/fsx"

	"github.com/spf13/cobra"
)

var viewRecordPattern = regexp.MustCompile(`\bset\s+["']?(?:dev_simple_system\.)?(?:space|custom_view)["']?\s*,`)
var viewVarPattern = regexp.MustCompile(`^\s*\$var\(\s*["']([^"']+)["']\s*\)\s*\|>\s*\$json\(\s*\)\s*$`)

type viewFinding struct {
	File string `json:"file"`
	Line int    `json:"line"`
	Rule string `json:"rule"`
}

func viewLintFindings(root string, file parsedSCLFile) []string {
	var result []string
	for _, finding := range validateViewBlocks(relativeLintPath(root, file.path), file.blocks) {
		result = append(result, fmt.Sprintf("%s:%d: %s", finding.File, finding.Line, finding.Rule))
	}
	return result
}

func validateViewBlocks(file string, blocks []config.SCLBlock) []viewFinding {
	var findings []viewFinding
	vars := map[string]any{}
	for _, block := range blocks {
		if block.Key == "var" {
			if name, ok := block.Name.(string); ok {
				for _, child := range block.Children {
					if child.Key == "value" {
						vars[name] = child.Value
					}
				}
			}
		}
	}
	for _, block := range blocks {
		if block.Key != "set" {
			continue
		}
		names, ok := block.Name.([]any)
		if !ok || len(names) < 2 {
			continue
		}
		table, _ := names[0].(string)
		table = strings.TrimPrefix(table, "dev_simple_system.")
		if table != "space" && table != "custom_view" {
			continue
		}
		fields := map[string]any{}
		for _, child := range block.Children {
			fields[child.Key] = child.Value
		}
		add := func(rule string) { findings = append(findings, viewFinding{file, block.KeyLoc.Line, rule}) }
		if table == "space" {
			if kind, exists := fields["kind"]; exists && kind != "app" && kind != "record" && kind != "embedded" {
				add("space kind must be app, record, or embedded")
			}
			continue
		}
		kind, _ := fields["type"].(string)
		if kind != "app" && kind != "dashboard" && kind != "record" && kind != "list" {
			add("custom_view type must be app, dashboard, record, or list")
			continue
		}
		raw, exists := fields["customization"]
		if !exists {
			continue
		}
		if expression, ok := raw.(string); ok {
			if match := viewVarPattern.FindStringSubmatch(expression); len(match) == 2 {
				resolved, found := vars[match[1]]
				if !found {
					// Variables may be declared in another file and are validated on deployment.
					continue
				}
				raw = resolved
			} else if strings.HasPrefix(strings.TrimSpace(expression), "$") {
				continue // Dynamic values are checked by Record Behavior at deployment.
			}
		}
		var object map[string]any
		switch value := raw.(type) {
		case string:
			if err := json.Unmarshal([]byte(value), &object); err != nil {
				add("custom_view customization must contain a JSON object")
				continue
			}
		case map[string]any:
			object = value
		default:
			add("custom_view customization must be a JSON object")
			continue
		}
		if object == nil {
			add("custom_view customization must be a JSON object")
			continue
		}
		if kind == "dashboard" {
			continue // Legacy dashboard customization predates this contract.
		}
		for _, key := range []string{"view", "views", "actions", "createDialog"} {
			if _, exists := object[key]; !exists {
				continue
			}
			if kind == "app" || (kind == "record" && key == "views") || (kind == "list" && (key == "view" || key == "createDialog")) {
				add(fmt.Sprintf("custom_view %s does not support customization.%s", kind, key))
			}
		}
		if actions, exists := object["actions"]; exists {
			items, ok := actions.([]any)
			if !ok {
				add("custom_view actions must be an array")
				continue
			}
			seen := map[string]bool{}
			for _, item := range items {
				action, ok := item.(map[string]any)
				if !ok {
					add("custom_view action must be an object")
					continue
				}
				name, _ := action["name"].(string)
				if name == "" || seen[name] {
					add("custom_view action names must be nonempty and unique")
				}
				seen[name] = true
				if _, exists := action["is_active"]; exists {
					add("custom_view actions do not support is_active")
				}
				if _, exists := action["when"]; exists {
					add("custom_view actions do not support when")
				}
				switch kind {
				case "record":
					if _, exists := action["selection"]; exists {
						add("record actions cannot specify selection")
					}
				case "list":
					selection, _ := action["selection"].(string)
					if selection != "none" && selection != "single" && selection != "one_or_many" && selection != "multiple" {
						add("list actions require a valid selection")
					}
				}
			}
		}
	}
	return findings
}

func checkViewFiles(fsys fsx.FileSystem, root, appDir string, parser config.SCLParser) ([]viewFinding, error) {
	files, err := agents.SCLFiles(fsys, filepath.Join(appDir, "records"))
	if err != nil {
		return nil, err
	}
	var findings []viewFinding
	for _, file := range files {
		data, err := fsys.ReadFile(file)
		if err != nil {
			return nil, err
		}
		if !viewRecordPattern.Match(data) {
			continue
		}
		blocks, err := parser.Parse(file)
		if err != nil {
			return nil, err
		}
		findings = append(findings, validateViewBlocks(relativeLintPath(root, file), blocks)...)
	}
	return findings, nil
}

func validateWorkspaceViews(fsys fsx.FileSystem, root string, dirs []string) ([]viewFinding, error) {
	parser, err := defaultLintSCLParser()
	if err != nil {
		return nil, err
	}
	var findings []viewFinding
	for _, dir := range dirs {
		result, err := checkViewFiles(fsys, root, dir, parser)
		if err != nil {
			return nil, err
		}
		findings = append(findings, result...)
	}
	sort.Slice(findings, func(i, j int) bool { return findings[i].File < findings[j].File })
	return findings, nil
}

var validateCmd = &cobra.Command{
	Use:   "validate [app]",
	Short: "Validate Space and Custom View configuration",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		root, err := build.FindWorkspaceRoot()
		if err != nil {
			return err
		}
		fsys := fsx.OSFileSystem{}
		dirs, err := viewAppDirs(fsys, root, args)
		if err != nil {
			return err
		}
		findings, err := validateWorkspaceViews(fsys, root, dirs)
		if err != nil {
			return err
		}
		if jsonOutput {
			if err := printJSON(map[string]any{"findings": findings}); err != nil {
				return err
			}
		} else {
			for _, finding := range findings {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s:%d: %s\n", finding.File, finding.Line, finding.Rule)
			}
		}
		if len(findings) > 0 {
			return fmt.Errorf("%d view configuration findings", len(findings))
		}
		return nil
	},
}

func init() { RootCmd.AddCommand(validateCmd) }

func viewAppDirs(fsys fsx.FileSystem, root string, args []string) ([]string, error) {
	if len(args) == 1 {
		dir := filepath.Join(root, "apps", filepath.FromSlash(args[0]))
		if info, err := fsys.Stat(dir); err != nil || !info.IsDir() {
			return nil, fmt.Errorf("app %q not found", args[0])
		}
		return []string{dir}, nil
	}
	entries, err := fsys.ReadDir(filepath.Join(root, "apps"))
	if err != nil {
		return nil, err
	}
	var dirs []string
	for _, entry := range entries {
		if entry.IsDir() {
			dirs = append(dirs, filepath.Join(root, "apps", entry.Name()))
		}
	}
	return dirs, nil
}
