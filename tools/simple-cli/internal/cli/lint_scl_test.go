package cli

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"simple-cli/internal/config"
	"simple-cli/internal/fsx"
)

type lintSCLParserMock struct {
	blocks []config.SCLBlock
	err    error
	parse  func(string) ([]config.SCLBlock, error)
}

func (m lintSCLParserMock) Parse(path string) ([]config.SCLBlock, error) {
	if m.parse != nil {
		return m.parse(path)
	}
	return m.blocks, m.err
}

type lintSCLReadErrorFS struct {
	fsx.FileSystem
	path string
}

func (f lintSCLReadErrorFS) ReadFile(path string) ([]byte, error) {
	if filepath.Clean(path) == filepath.Clean(f.path) {
		return nil, errors.New("permission denied")
	}
	return f.FileSystem.ReadFile(path)
}

func lintTestAgentBlock() config.SCLBlock {
	return config.SCLBlock{Type: "block", Key: "set", Name: []any{"agent", "helper"}, Children: []config.SCLBlock{{Type: "kv", Key: "display_name", Value: "Helper"}}}
}

func runSCLLintTest(t *testing.T, source string, parser config.SCLParser) []string {
	t.Helper()
	root := t.TempDir()
	appDir := filepath.Join(root, "apps", "com.acme.demo")
	writeLintFile(t, root, "apps/com.acme.demo/tables.scl", source)
	findings, err := checkSCLWorkspace(fsx.OSFileSystem{}, root, []string{appDir}, []string{appDir}, parser)
	if err != nil {
		t.Fatalf("checkSCLWorkspace() error = %v", err)
	}
	return findings
}

func TestLintSCLReportsParserErrors(t *testing.T) {
	tests := []struct {
		name     string
		source   string
		parseErr error
		want     string
	}{
		{
			name:   "clean file parses",
			source: "table {}\n",
		},
		{
			name:     "unclosed block reports parser line and message",
			source:   "table {\n",
			parseErr: errors.New(`scl-parser failed: {"error":"unexpected end of input","line":2,"column":1}`),
			want:     "apps/com.acme.demo/tables.scl:2: unexpected end of input",
		},
		{
			name:     "parser error without a line says line is unavailable",
			source:   "table {\n",
			parseErr: errors.New("scl-parser execution failed"),
			want:     "apps/com.acme.demo/tables.scl:0: parser did not report a line: scl-parser execution failed",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			findings := runSCLLintTest(t, tt.source, lintSCLParserMock{err: tt.parseErr})
			got := strings.Join(findings, "\n")
			if tt.want == "" && got != "" {
				t.Fatalf("findings = %q, want none", got)
			}
			if tt.want != "" && !strings.Contains(got, tt.want) {
				t.Fatalf("findings = %q, want it to contain %q", got, tt.want)
			}
		})
	}
}

func TestLintSCLRunsBuildRecordChecks(t *testing.T) {
	tests := []struct {
		name   string
		record string
		want   string
	}{
		{
			name:   "clean records pass",
			record: "set agent, helper {\n  status: enabled\n}\n",
		},
		{
			name:   "unfinished record marker is reported",
			record: "set agent, helper {\n  description: TODO(simple): finish this\n}\n",
			want:   "apps/com.acme.demo/records/10_agents.scl:2:",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			appDir := filepath.Join(root, "apps", "com.acme.demo")
			writeLintFile(t, root, "apps/com.acme.demo/records/10_agents.scl", tt.record)
			findings, err := checkSCLWorkspace(fsx.OSFileSystem{}, root, []string{appDir}, []string{appDir}, lintSCLParserMock{})
			if err != nil {
				t.Fatalf("checkSCLWorkspace() error = %v", err)
			}
			got := strings.Join(findings, "\n")
			if tt.want == "" && got != "" {
				t.Fatalf("findings = %q, want none", got)
			}
			if tt.want != "" && !strings.Contains(got, tt.want) {
				t.Fatalf("findings = %q, want it to contain %q", got, tt.want)
			}
		})
	}
}

func TestLintSCLReusesParsedRecordBlocks(t *testing.T) {
	tests := []struct {
		name           string
		record         string
		blocks         []config.SCLBlock
		wantRecordRule string
	}{
		{
			name:           "agent check consumes the first parse result",
			record:         "set agent, helper {\n}\n",
			blocks:         []config.SCLBlock{lintTestAgentBlock()},
			wantRecordRule: "unreadable persona reference",
		},
		{
			name:   "ordinary record is parsed once",
			record: "table {}\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			appDir := filepath.Join(root, "apps", "com.acme.demo")
			recordPath := filepath.Join(appDir, "records", "10_agents.scl")
			writeLintFile(t, root, "apps/com.acme.demo/records/10_agents.scl", tt.record)
			calls := make(map[string]int)
			parser := lintSCLParserMock{parse: func(path string) ([]config.SCLBlock, error) {
				calls[filepath.Clean(path)]++
				if filepath.Clean(path) == filepath.Clean(recordPath) {
					return tt.blocks, nil
				}
				return nil, nil
			}}
			findings, err := checkSCLWorkspace(fsx.OSFileSystem{}, root, []string{appDir}, []string{appDir}, parser)
			if err != nil {
				t.Fatalf("checkSCLWorkspace() error = %v", err)
			}
			if calls[filepath.Clean(recordPath)] != 1 {
				t.Errorf("record parser calls = %d, want one", calls[filepath.Clean(recordPath)])
			}
			if tt.wantRecordRule != "" && !strings.Contains(strings.Join(findings, "\n"), tt.wantRecordRule) {
				t.Errorf("findings = %v, want record rule %q", findings, tt.wantRecordRule)
			}
		})
	}
}

func TestLintSCLRunsForRecordsOnlyAppTargets(t *testing.T) {
	tests := []struct {
		name          string
		target        string
		recordsOnly   bool
		wantErr       string
		wantParserRun bool
	}{
		{
			name:          "records-only app still runs SCL check",
			target:        "com.acme.demo",
			recordsOnly:   true,
			wantParserRun: true,
		},
		{
			name:    "non-app folder without lint targets still errors",
			target:  "apps/com.acme.demo/actions",
			wantErr: "no actions or spaces found in apps/com.acme.demo/actions",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := makeLintWorkspace(t)
			if tt.recordsOnly {
				if err := os.RemoveAll(filepath.Join(root, "apps/com.acme.demo/actions")); err != nil {
					t.Fatal(err)
				}
				if err := os.RemoveAll(filepath.Join(root, "apps/com.acme.demo/spaces")); err != nil {
					t.Fatal(err)
				}
				writeLintFile(t, root, "apps/com.acme.demo/records/10_agent.scl", "set agent, helper {}\n")
			}
			t.Chdir(root)
			parserCalls := 0
			oldParser := lintSCLParserFunc
			lintSCLParserFunc = func() (config.SCLParser, error) {
				return lintSCLParserMock{parse: func(string) ([]config.SCLBlock, error) {
					parserCalls++
					return nil, nil
				}}, nil
			}
			t.Cleanup(func() { lintSCLParserFunc = oldParser })
			installLintCommandMock(t, func(string, []string) (string, int) { return "", 0 })
			_, _, err := invokeLintCmd(t, tt.target)
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("simple lint error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("simple lint error = %v", err)
			}
			if tt.wantParserRun && parserCalls == 0 {
				t.Error("SCL parser did not run for the records-only app")
			}
		})
	}
}

type lintSCLDirEntry struct {
	name string
	dir  bool
}

func (e lintSCLDirEntry) Name() string { return e.name }
func (e lintSCLDirEntry) IsDir() bool  { return e.dir }
func (e lintSCLDirEntry) Type() os.FileMode {
	if e.dir {
		return os.ModeDir
	}
	return 0
}
func (e lintSCLDirEntry) Info() (os.FileInfo, error) { return nil, fs.ErrNotExist }

type lintSCLTreeFS struct {
	*fsx.MockFileSystem
	dirs map[string][]os.DirEntry
}

func (f lintSCLTreeFS) ReadDir(path string) ([]os.DirEntry, error) {
	entries, ok := f.dirs[filepath.Clean(path)]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return entries, nil
}

func TestLintSCLCollectionMatchesBuildExtensionAndSymlinkRules(t *testing.T) {
	tests := []struct {
		name         string
		entries      []os.DirEntry
		want         []string
		buildRecords bool
	}{
		{
			name: "case-insensitive extension and links are collected as files",
			entries: []os.DirEntry{
				lintSCLDirEntry{name: "lower.scl"},
				lintSCLDirEntry{name: "upper.SCL"},
				lintSCLDirEntry{name: "not-scl.txt"},
				lintSCLDirEntry{name: "directory-link"},
				lintSCLDirEntry{name: "scl-file-link.sCl"},
				lintSCLDirEntry{name: "scl-directory-link.scl"},
			},
			want: []string{"lower.scl", "scl-directory-link.scl", "scl-file-link.sCl", "upper.SCL"},
		},
		{
			name:         "records nested under node_modules follow the build collector",
			buildRecords: true,
			want:         []string{"hidden.SCL"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := filepath.Join(string(filepath.Separator), "workspace")
			if tt.buildRecords {
				appDir := filepath.Join(root, "apps", "com.acme.demo")
				recordsDir := filepath.Join(appDir, "records")
				nestedDir := filepath.Join(recordsDir, "node_modules")
				filePath := filepath.Join(nestedDir, "hidden.SCL")
				fsys := lintSCLTreeFS{
					MockFileSystem: &fsx.MockFileSystem{Files: map[string][]byte{filePath: []byte("table {}\n")}},
					dirs: map[string][]os.DirEntry{
						filepath.Join(root, "apps"): {lintSCLDirEntry{name: "com.acme.demo", dir: true}},
						appDir:                      {lintSCLDirEntry{name: "records", dir: true}},
						recordsDir:                  {lintSCLDirEntry{name: "node_modules", dir: true}},
						nestedDir:                   {lintSCLDirEntry{name: "hidden.SCL"}},
					},
				}
				var parsed []string
				parser := lintSCLParserMock{parse: func(path string) ([]config.SCLBlock, error) {
					parsed = append(parsed, filepath.Base(path))
					return nil, nil
				}}
				if _, err := checkSCLWorkspace(fsys, root, []string{appDir}, []string{appDir}, parser); err != nil {
					t.Fatalf("checkSCLWorkspace() error = %v", err)
				}
				if strings.Join(parsed, ",") != strings.Join(tt.want, ",") {
					t.Errorf("parsed files = %v, want %v", parsed, tt.want)
				}
				return
			}
			fsys := lintSCLTreeFS{
				MockFileSystem: &fsx.MockFileSystem{Files: map[string][]byte{}},
				dirs:           map[string][]os.DirEntry{filepath.Clean(root): tt.entries},
			}
			files := make(map[string]struct{})
			if err := collectSCLFiles(fsys, root, files); err != nil {
				t.Fatalf("collectSCLFiles() error = %v", err)
			}
			got := make([]string, 0, len(files))
			for path := range files {
				got = append(got, filepath.Base(path))
			}
			sort.Strings(got)
			if strings.Join(got, ",") != strings.Join(tt.want, ",") {
				t.Errorf("collected files = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestLintSCLContinuesAfterRecordParseAndReadErrors(t *testing.T) {
	tests := []struct {
		name         string
		badFile      string
		readError    bool
		wantFindings []string
	}{
		{
			name:         "unparseable record does not stop checks on parsed records",
			badFile:      "records/broken.scl",
			wantFindings: []string{"apps/com.acme.demo/records/broken.scl:4: broken record", "apps/com.acme.demo/records/good.scl:1: agent \"Helper\" has an unreadable persona reference", "apps/com.acme.demo/records/good.scl:2:"},
		},
		{
			name:         "unreadable file adds a finding after earlier findings",
			badFile:      "records/z-unreadable.scl",
			readError:    true,
			wantFindings: []string{"apps/com.acme.demo/records/a-broken.scl:4: broken record", "apps/com.acme.demo/records/b-good.scl:1: agent \"Helper\" has an unreadable persona reference", "apps/com.acme.demo/records/z-unreadable.scl:0:"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			appDir := filepath.Join(root, "apps", "com.acme.demo")
			badRelative := tt.badFile
			if tt.readError {
				badRelative = "records/a-broken.scl"
			}
			writeLintFile(t, root, filepath.Join("apps/com.acme.demo", badRelative), "invalid {\n")
			goodRelative := "records/good.scl"
			if tt.readError {
				goodRelative = "records/b-good.scl"
			}
			writeLintFile(t, root, filepath.Join("apps/com.acme.demo", goodRelative), "set agent, helper {\n  description: TODO(simple): keep checking\n}\n")
			if tt.readError {
				writeLintFile(t, root, filepath.Join("apps/com.acme.demo", tt.badFile), "unreadable\n")
			}
			badPath := filepath.Join(root, "apps/com.acme.demo", badRelative)
			parser := lintSCLParserMock{parse: func(path string) ([]config.SCLBlock, error) {
				if filepath.Clean(path) == filepath.Clean(badPath) {
					return nil, errors.New(`scl-parser failed: {"error":"broken record","line":4}`)
				}
				if strings.HasPrefix(filepath.Base(path), "good") || strings.HasPrefix(filepath.Base(path), "b-good") {
					return []config.SCLBlock{lintTestAgentBlock()}, nil
				}
				return nil, nil
			}}
			var fsys fsx.FileSystem = fsx.OSFileSystem{}
			if tt.readError {
				fsys = lintSCLReadErrorFS{FileSystem: fsys, path: filepath.Join(root, "apps/com.acme.demo", tt.badFile)}
			}
			findings, err := checkSCLWorkspace(fsys, root, []string{appDir}, []string{appDir}, parser)
			if err != nil {
				t.Fatalf("checkSCLWorkspace() error = %v", err)
			}
			got := strings.Join(findings, "\n")
			for _, want := range tt.wantFindings {
				if !strings.Contains(got, want) {
					t.Errorf("findings = %q, want it to contain %q", got, want)
				}
			}
		})
	}
}

func TestLintSCLReportsRepeatedNamedBlocks(t *testing.T) {
	tests := []struct {
		name       string
		source     string
		blocks     []config.SCLBlock
		want       string
		wantSecond string
	}{
		{
			name:   "one named block passes",
			source: "var greeting {\n  query: {}\n}\n",
			blocks: []config.SCLBlock{{Type: "block", Key: "var", Name: "greeting"}},
		},
		{
			name:   "same kind and name reports both lines",
			source: "var greeting {\n}\nvar greeting {\n}\n",
			blocks: []config.SCLBlock{
				{Type: "block", Key: "var", Name: "greeting", NameLoc: config.SCLLocation{Line: 1}},
				{Type: "block", Key: "var", Name: "greeting", NameLoc: config.SCLLocation{Line: 3}},
			},
			want:       "apps/com.acme.demo/tables.scl:1:",
			wantSecond: "apps/com.acme.demo/tables.scl:3:",
		},
		{
			name: "nested same name does not shift top-level locations",
			source: "logic parent {\n  var greeting {\n  }\n}\n" +
				"var greeting {\n}\nvar greeting {\n}\n",
			blocks: []config.SCLBlock{
				{Type: "block", Key: "logic", Name: "parent", Children: []config.SCLBlock{{Type: "block", Key: "var", Name: "greeting"}}},
				{Type: "block", Key: "var", Name: "greeting", NameLoc: config.SCLLocation{Line: 5}},
				{Type: "block", Key: "var", Name: "greeting", NameLoc: config.SCLLocation{Line: 7}},
			},
			want:       "apps/com.acme.demo/tables.scl:5:",
			wantSecond: "apps/com.acme.demo/tables.scl:7:",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			findings := runSCLLintTest(t, tt.source, lintSCLParserMock{blocks: tt.blocks})
			got := strings.Join(findings, "\n")
			if tt.want == "" && got != "" {
				t.Fatalf("findings = %q, want none", got)
			}
			if tt.want != "" {
				if strings.Count(got, "apps/com.acme.demo/tables.scl:") != 2 {
					t.Fatalf("findings = %q, want both duplicate locations", got)
				}
				if !strings.Contains(got, tt.want) || !strings.Contains(got, tt.wantSecond) {
					t.Fatalf("findings = %q, want parser locations %s and %s", got, tt.want, tt.wantSecond)
				}
			}
		})
	}
}
