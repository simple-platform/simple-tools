package agents

import (
	"errors"
	"strings"
	"testing"
)

func TestRecordNameLoads(t *testing.T) {
	tests := []struct {
		key  string
		want bool
	}{
		{"10_actions", true},
		{"24.1_knowledge", true},
		{"100_metadata", true},
		{"10_", true},
		{"+5_a", true},
		{"+0_a", true},
		{"-0_a", true},
		{"+-5_a", false},
		{"-+5_a", false},
		{"--5_a", false},
		{"++5_a", false},
		{"-5_a", true},
		{"1.2.3_a", true},
		{"1_000_a", true},
		{"010_a", true},
		{"10_a.scl", true},
		{"1.-2_a", true},
		{"r20_triggers", false},
		{"noscore", false},
		{"_x", false},
		{"10._a", false},
		{".5_a", false},
		{"", false},
		{"1e3_a", false},
		{"0x1_a", false},
		{"1 _a", false},
		{"١٢_a", false},
		{"+_a", false},
	}
	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			if got := recordNameLoads(tt.key); got != tt.want {
				t.Errorf("recordNameLoads(%q) = %v, want %v", tt.key, got, tt.want)
			}
		})
	}
}

func TestCheckRecordNames(t *testing.T) {
	const records = "apps/com.acme.shop/records/"
	const badRule = "cannot read one here"
	tests := []struct {
		name  string
		files []string
		want  []Problem
	}{
		{name: "no records folder"},
		{name: "good names pass", files: []string{"records/10_actions.scl", "records/sub/24.1_knowledge.scl"}},
		{name: "bad name in the root", files: []string{"records/r20_triggers.scl"}, want: []Problem{{File: records + "r20_triggers.scl", Rule: badRule}}},
		{name: "bad name in a subfolder", files: []string{"records/sales/noscore.scl"}, want: []Problem{{File: records + "sales/noscore.scl", Rule: badRule}}},
		{name: "empty name", files: []string{"records/.scl"}, want: []Problem{{File: records + ".scl", Rule: badRule}}},
		{name: "upper case ending is ignored", files: []string{"records/x.SCL"}},
		{name: "non scl files are ignored", files: []string{"records/notes.md", "records/data.json"}},
		{name: "coverage folder is ignored", files: []string{"records/coverage/bad.scl", "records/a/coverage/bad.scl"}},
		{name: "folder name does not count as a file", files: []string{"records/x.scl/10_a.scl"}},
		{name: "shared name names the first file", files: []string{"records/b/10_setup.scl", "records/a/10_setup.scl", "records/c/10_setup.scl"}, want: []Problem{
			{File: records + "b/10_setup.scl", Rule: "has the same name as " + records + "a/10_setup.scl"},
			{File: records + "c/10_setup.scl", Rule: "has the same name as " + records + "a/10_setup.scl"},
		}},
		{name: "same name in the coverage folder is not shared", files: []string{"records/10_setup.scl", "records/coverage/10_setup.scl"}},
		{name: "doubled ending is read as the name before the last ending", files: []string{"records/10_a.scl.scl"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newMemoryFS()
			for _, file := range tt.files {
				f.put(file, []byte("not parsed\n"))
			}
			problems, err := Check(f, fixtureRepoRoot, fixtureAppID)
			if err != nil {
				t.Fatalf("Check() error = %v", err)
			}
			if len(problems) != len(tt.want) {
				t.Fatalf("Check() problems = %#v, want %d", problems, len(tt.want))
			}
			for i, want := range tt.want {
				got := problems[i]
				if got.File != want.File || got.Line != 0 || !strings.Contains(got.Rule, want.Rule) {
					t.Errorf("problem %d = %#v, want file %q containing %q", i, got, want.File, want.Rule)
				}
			}
		})
	}
}

func TestCheckRecordNamesStillRunsForAgentApps(t *testing.T) {
	f := newMemoryFS()
	f.put("records/r20_all.scl", fixtureSource(t))
	problems, err := CheckWithParser(f, fixtureRepoRoot, fixtureAppID, func(string) ([]byte, error) { return parserFixture(t), nil })
	if err != nil {
		t.Fatal(err)
	}
	if !problemAt(problems, "apps/com.acme.shop/records/r20_all.scl", 0, "cannot read one here") {
		t.Fatalf("problems = %#v, want the record name problem", problems)
	}
}

func TestCheckRecordNamesReportsListingFailure(t *testing.T) {
	f := newMemoryFS()
	dir := fixtureRepoRoot + "/apps/" + fixtureAppID
	f.readDirErr[f.path(dir+"/records")] = errors.New("listing denied")
	a := &App{RepoRoot: fixtureRepoRoot, Dir: dir}
	err := a.checkRecordNames(f, func(string, int, string) {})
	if err == nil || !strings.Contains(err.Error(), "failed to list apps/com.acme.shop/records") {
		t.Fatalf("checkRecordNames() error = %v, want a listing failure naming the records folder", err)
	}
}
