package home

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDirUsesSimpleCLIHome(t *testing.T) {
	t.Setenv("SIMPLE_CLI_HOME", "/workspace/simple-devstudio/acme")
	dir, err := Dir()
	if err != nil {
		t.Fatalf("Dir() error = %v", err)
	}
	if dir != "/workspace/simple-devstudio/acme" {
		t.Fatalf("Dir() = %q", dir)
	}
}

func TestToolEnvAndCommand(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("SIMPLE_CLI_HOME", tmpDir)

	env := ToolEnv()
	var hasXDG, hasTMPDIR bool
	expectedXDG := "XDG_DATA_HOME=" + tmpDir + "/.simple/data"
	expectedTMPDIR := "TMPDIR=" + tmpDir + "/.simple/tmp"

	for _, item := range env {
		if item == expectedXDG {
			hasXDG = true
		}
		if item == expectedTMPDIR {
			hasTMPDIR = true
		}
	}

	if !hasXDG {
		t.Errorf("ToolEnv() missing expected %q", expectedXDG)
	}
	if !hasTMPDIR {
		t.Errorf("ToolEnv() missing expected %q", expectedTMPDIR)
	}

	cmd := ToolCommand("echo", "test")
	if cmd == nil {
		t.Fatal("ToolCommand returned nil")
	}
	if len(cmd.Env) == 0 {
		t.Errorf("ToolCommand cmd.Env is empty")
	}
}

func TestToolCommandHomeFollowsSimpleCLIHome(t *testing.T) {
	realHome := t.TempDir()
	tests := []struct {
		name     string
		cliHome  string
		wantHome func(cliHome string) string
	}{
		// DevStudio's sandbox lets a tool write only under SIMPLE_CLI_HOME.
		{"set", t.TempDir(), func(cliHome string) string { return filepath.Join(cliHome, ".simple", "home") }},
		{"unset", "", func(string) string { return realHome }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("HOME", realHome)
			t.Setenv("SIMPLE_CLI_HOME", test.cliHome)
			want := test.wantHome(test.cliHome)

			var homes []string
			for _, item := range ToolCommand("scl-parser", "simple.scl").Env {
				if strings.HasPrefix(item, "HOME=") {
					homes = append(homes, strings.TrimPrefix(item, "HOME="))
				}
			}
			if len(homes) != 1 || homes[0] != want {
				t.Fatalf("tool HOME = %v, want exactly %q", homes, want)
			}
			if info, err := os.Stat(want); err != nil || !info.IsDir() {
				t.Fatalf("tool HOME %q is not a folder: %v", want, err)
			}
			if got := os.Getenv("HOME"); got != realHome {
				t.Fatalf("the CLI's own HOME = %q, want it left as %q", got, realHome)
			}
		})
	}
}

// A tool started from a shell without a UTF-8 language setting still runs
// with one. Run, not only read off cmd.Env: the tool must see the setting.
func TestToolCommandSetsUTF8Language(t *testing.T) {
	t.Setenv("SIMPLE_CLI_HOME", t.TempDir())
	t.Setenv("LANG", "C")
	t.Setenv("LC_ALL", "C")

	output, err := ToolCommand("/bin/sh", "-c", "echo $LC_ALL").Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(output)); !strings.HasSuffix(got, ".UTF-8") {
		t.Errorf("tool ran with LC_ALL=%q, want a UTF-8 setting", got)
	}
}

// A person's own UTF-8 setting is left as it is, since the one added here may
// not exist on their system. The first setting that is not empty decides.
func TestWithUTF8Language(t *testing.T) {
	for _, tc := range []struct {
		name  string
		env   []string
		goos  string
		added string
	}{
		{"none set", nil, "linux", "LC_ALL=C.UTF-8"},
		{"none set on a Mac", nil, "darwin", "LC_ALL=en_US.UTF-8"},
		{"own setting", []string{"LANG=de_DE.UTF-8"}, "linux", ""},
		{"own setting, spelled the other way", []string{"LANG=en_US.utf8"}, "linux", ""},
		{"overruled by a plain one", []string{"LANG=en_US.UTF-8", "LC_ALL=C"}, "linux", "LC_ALL=C.UTF-8"},
		{"empty one does not overrule", []string{"LC_ALL=", "LANG=en_US.UTF-8"}, "linux", ""},
		{"overrules a plain one", []string{"LC_ALL=en_US.UTF-8", "LANG=C"}, "linux", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := withUTF8Language(slices.Clone(tc.env), tc.goos)
			want := slices.Clone(tc.env)
			if tc.added != "" {
				want = append(want, tc.added)
			}
			if !slices.Equal(got, want) {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
}
