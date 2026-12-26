package build

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A DOWNLOAD IS INSTALLED ONLY WHEN IT HAS THE SHA-256 RECORDED FOR IT, AND
// THESE TESTS HOLD THAT.

func sha256Of(body string) string {
	sum := sha256.Sum256([]byte(body))
	return hex.EncodeToString(sum[:])
}

// pinnedTool is a tool with one version and the digest its download must have.
func pinnedTool(url, name, version, digest string) ToolDef {
	return ToolDef{
		Name:           name,
		CheckVersionFn: func() (string, error) { return version, nil },
		DownloadURLFn:  func(string) string { return url },
		SHA256Fn:       func(string) (string, error) { return digest, nil },
	}
}

func TestEnsureTool_InstallsADownloadWithTheRecordedDigest(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	path, err := EnsureTool(pinnedTool(serving(t, []byte("version one")).URL, "test-tool", "1.0.0", sha256Of("version one")))
	if err != nil {
		t.Fatalf("EnsureTool() error = %v", err)
	}

	got, err := os.ReadFile(path)
	if err != nil || string(got) != "version one" {
		t.Fatalf("installed file = %q, %v; want %q", got, err, "version one")
	}
}

func TestEnsureTool_RefusesADownloadWithAnotherDigest(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)

	path, err := EnsureTool(pinnedTool(serving(t, []byte("version one")).URL, "test-tool", "1.0.0", sha256Of("version one")))
	if err != nil {
		t.Fatalf("EnsureTool() for the first version error = %v", err)
	}

	want := sha256Of("version two")
	_, err = EnsureTool(pinnedTool(serving(t, []byte("something else")).URL+"/tool.gz", "test-tool", "2.0.0", want))
	if err == nil {
		t.Fatal("EnsureTool() error = nil, want the download refused")
	}
	for _, part := range []string{"tool.gz", want, sha256Of("something else")} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error %q does not name %q", err, part)
		}
	}

	if got, _ := os.ReadFile(path); string(got) != "version one" {
		t.Errorf("installed tool = %q, want it untouched", got)
	}
	if names := namesIn(t, filepath.Dir(path)); len(names) != 1 {
		t.Errorf("bin directory holds %v, want only the tool", names)
	}
	if names := namesIn(t, tmp); len(names) != 0 {
		t.Errorf("temporary directory holds %v, want nothing", names)
	}
	if manifest, _ := LoadManifest(); manifest["test-tool"].Version != "1.0.0" {
		t.Errorf("manifest version = %s, want 1.0.0", manifest["test-tool"].Version)
	}
}

func TestEnsureTool_RefusesASystemWithNoRecordedDigest(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	def := pinnedTool(serving(t, []byte("version one")).URL, "test-tool", "1.0.0", "")
	def.SHA256Fn = func(string) (string, error) {
		return pinnedSHA256("test-tool", "1.0.0", map[string]string{}, "arm-plan9", "1.0.0")
	}

	_, err := EnsureTool(def)
	if err == nil || !strings.Contains(err.Error(), "no SHA-256 is recorded") {
		t.Fatalf("EnsureTool() error = %v, want one saying no SHA-256 is recorded", err)
	}

	binDir, err := GetToolsBinDir()
	if err != nil {
		t.Fatal(err)
	}
	if names := namesIn(t, binDir); len(names) != 0 {
		t.Errorf("bin directory holds %v, want nothing", names)
	}
}

func TestEnsureTool_ChecksAPinnedVersionAtOnce(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	if _, err := EnsureTool(pinnedTool(serving(t, []byte("version one")).URL, "test-tool", "1.0.0", sha256Of("version one"))); err != nil {
		t.Fatalf("EnsureTool() for the first version error = %v", err)
	}

	// The last look was moments ago, well inside UpdateCheckInterval.
	manifest, _ := LoadManifest()
	if time.Since(manifest["test-tool"].LastCheck) > time.Minute {
		t.Fatal("the last look is not recent")
	}

	path, err := EnsureTool(pinnedTool(serving(t, []byte("version two")).URL, "test-tool", "2.0.0", sha256Of("version two")))
	if err != nil {
		t.Fatalf("EnsureTool() for the second version error = %v", err)
	}
	if got, _ := os.ReadFile(path); string(got) != "version two" {
		t.Errorf("installed tool = %q, want version two", got)
	}
}

func TestPinnedToolsHaveADigestOnEverySystem(t *testing.T) {
	systems := []struct{ goos, goarch string }{
		{"darwin", "arm64"}, {"darwin", "amd64"},
		{"linux", "arm64"}, {"linux", "amd64"},
		{"windows", "arm64"}, {"windows", "amd64"},
	}

	for _, s := range systems {
		arch, platform := mapArch(s.goarch), mapPlatform(s.goos)

		javyKey := mapJavyArch(arch) + "-" + mapJavyOS(platform)
		if _, err := pinnedSHA256(JavyName, JavyVersion, javySHA256, javyKey, JavyVersion); err != nil {
			t.Errorf("javy on %s/%s: %v", s.goos, s.goarch, err)
		}

		archOS := mapWasmOptArchOS(arch, platform)
		if _, err := pinnedSHA256(WasmOptName, WasmOptVersion, wasmOptSHA256, archOS.Arch+"-"+archOS.OS, WasmOptVersion); err != nil {
			t.Errorf("wasm-opt on %s/%s: %v", s.goos, s.goarch, err)
		}
	}

	if len(javySHA256) != len(systems) || len(wasmOptSHA256) != len(systems) {
		t.Errorf("recorded %d javy and %d wasm-opt digests, want %d of each", len(javySHA256), len(wasmOptSHA256), len(systems))
	}
}
