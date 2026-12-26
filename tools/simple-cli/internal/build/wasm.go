package build

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"simple-cli/internal/fsx"
	"strings"
)

const (
	JavyName               = "javy"
	JavyVersion            = "9.1.0"
	JavyReleaseURLTemplate = "https://github.com/bytecodealliance/javy/releases/download/v%s/javy-%s-%s-v%s.gz"

	WasmOptName               = "wasm-opt"
	WasmOptVersion            = "134.a"
	WasmOptReleaseURLTemplate = "https://github.com/WebAssembly/binaryen/releases/download/version_%s/binaryen-version_%s-%s-%s.tar.gz"
)

// javySHA256 and wasmOptSHA256 are the SHA-256 of each release file of
// JavyVersion and WasmOptVersion, by the architecture and system in the file's
// name. They change together with the version.
var javySHA256 = map[string]string{
	"arm-linux":      "826962f0e82354cf97d6e928ea36777872bbae76c626e326948e0367c4b55cb5",
	"arm-macos":      "99e9ec6a8e8c98e119d137c08a921d2443d3b873c675a5571e1800f4451e6294",
	"arm-windows":    "9d6b9d5a17285e88a2b9aa7d91bee910d6da8e918f185b7fbd199933a07369d2",
	"x86_64-linux":   "a68b122d48eb3dfc1b801d4e14c39271fde3638243d3272d206e376ac9189e39",
	"x86_64-macos":   "6eed2927575dc2b3fb5a1563eee1ce0874e6da91c9cec39a728c9377a8cc7b5a",
	"x86_64-windows": "7148baab85d7426e8c18e2cc4deed4e9f03270cf3245dba5617a5be25a1de836",
}

var wasmOptSHA256 = map[string]string{
	"aarch64-linux":  "9dee1c7735f4aaff2a18bd62b6087147f49dff66e709de436ffa7560a208c4df",
	"arm64-macos":    "59b85a599916ea2956cf2cd83d7daf26911b3aa695c2102bb1daf39b818d732c",
	"arm64-windows":  "f623aa770cf721a94c1894ba1f856585551a3187425151ffbefd4faea9e0d5f1",
	"x86_64-linux":   "1d36402f83ccef82f7d53ed5cc4a1f55b73b4e9e141e469397cdcdc33d46f6dd",
	"x86_64-macos":   "d79456af91d338282f04bce729445c84da569442b91fb1f0eab2c94175ed99ac",
	"x86_64-windows": "ef0abc38c2ff255e767709ee8796597bfb728f3eb5715eed9041b6398ac7ed16",
}

// pinnedSHA256 looks up the recorded SHA-256 of a tool's release file for
// this system, and refuses a system or version with none.
func pinnedSHA256(name, pinnedVersion string, recorded map[string]string, key, version string) (string, error) {
	sum, ok := recorded[key]
	if version != pinnedVersion || !ok {
		return "", fmt.Errorf("no SHA-256 is recorded for %s %s on %s", name, version, key)
	}
	return sum, nil
}

func EnsureJavy(onStatus func(string)) (string, error) {
	def := ToolDef{
		Name: JavyName,
		CheckVersionFn: func() (string, error) {
			return JavyVersion, nil
		},
		DownloadURLFn:  buildJavyDownloadURL,
		PostDownloadFn: ExtractGzip,
		OnStatus:       onStatus,
		SHA256Fn: func(version string) (string, error) {
			key := mapJavyArch(GetArch()) + "-" + mapJavyOS(GetPlatform())
			return pinnedSHA256(JavyName, JavyVersion, javySHA256, key, version)
		},
	}
	return EnsureTool(def)
}

func buildJavyDownloadURL(version string) string {
	arch := mapJavyArch(GetArch())
	os := mapJavyOS(GetPlatform())
	return fmt.Sprintf(JavyReleaseURLTemplate, version, arch, os, version)
}

func mapJavyArch(arch string) string {
	switch arch {
	case "aarch64":
		return "arm"
	case "x86_64":
		return "x86_64"
	default:
		return arch
	}
}

func mapJavyOS(platform string) string {
	switch platform {
	case "macos":
		return "macos"
	case "linux":
		return "linux"
	case "windows":
		return "windows"
	default:
		return platform
	}
}

func EnsureWasmOpt(onStatus func(string)) (string, error) {
	def := ToolDef{
		Name: WasmOptName,
		CheckVersionFn: func() (string, error) {
			return WasmOptVersion, nil
		},
		DownloadURLFn:  buildWasmOptDownloadURL,
		PostDownloadFn: extractWasmOpt,
		OnStatus:       onStatus,
		SHA256Fn: func(version string) (string, error) {
			archOS := mapWasmOptArchOS(GetArch(), GetPlatform())
			return pinnedSHA256(WasmOptName, WasmOptVersion, wasmOptSHA256, archOS.Arch+"-"+archOS.OS, version)
		},
	}
	return EnsureTool(def)
}

func buildWasmOptDownloadURL(version string) string {
	platform := GetPlatform()
	archStr := GetArch()
	archOS := mapWasmOptArchOS(archStr, platform)
	return fmt.Sprintf(WasmOptReleaseURLTemplate, version, version, archOS.Arch, archOS.OS)
}

type archOSPair struct {
	Arch string
	OS   string
}

func mapWasmOptArchOS(arch, platform string) archOSPair {
	var result archOSPair

	switch platform {
	case "macos":
		result.OS = "macos"
	case "linux":
		result.OS = "linux"
	case "windows":
		result.OS = "windows"
	default:
		result.OS = platform
	}

	switch {
	case arch == "aarch64" && platform == "linux":
		result.Arch = "aarch64"
	case arch == "aarch64":
		result.Arch = "arm64"
	case arch == "x86_64":
		result.Arch = "x86_64"
	default:
		result.Arch = arch
	}

	return result
}

// extractWasmOpt unpacks the archive wasm-opt is released in, and leaves the
// tool at destPath.
//
// The archive is a tree: the tool, the other programs released with it, and
// under lib/ what the tool loads when it starts. It belongs under the tools
// directory, two levels above the tool, so that bin/ and lib/ sit where the
// tool looks for them: for a destPath in ~/.simple/bin that is ~/.simple.
//
// NOTHING UNDER THE TOOLS DIRECTORY IS WRITTEN INTO. The tree is unpacked into
// a directory of its own and each file is renamed into place, for the reason
// downloadTool gives: a file another process is running, or has loaded, has to
// stay whole.
//
// The tool itself is renamed to destPath and nowhere else. downloadTool asked
// for it there and gives it its name afterwards, so the tool appears only once
// everything it loads is in place.
func extractWasmOpt(srcPath, destPath string) error {
	binDir := filepath.Dir(destPath)
	rootDir := filepath.Dir(binDir)

	unpacked, err := os.MkdirTemp(rootDir, ".unpack-*")
	if err != nil {
		return fmt.Errorf("failed to create a directory to unpack into: %w", err)
	}
	defer func() { _ = os.RemoveAll(unpacked) }()

	if err := ExtractTarGz(srcPath, unpacked, 1); err != nil {
		return err
	}

	tool := filepath.Join(unpacked, filepath.Base(binDir), WasmOptName)
	found := false

	err = filepath.WalkDir(unpacked, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}

		target := destPath
		if path == tool {
			found = true
		} else {
			rel, err := filepath.Rel(unpacked, path)
			if err != nil {
				return err
			}
			target = filepath.Join(rootDir, rel)
			if err := os.MkdirAll(filepath.Dir(target), fsx.DirPerm); err != nil {
				return fmt.Errorf("failed to create the directory for %s: %w", target, err)
			}
		}

		if err := os.Rename(path, target); err != nil {
			return fmt.Errorf("failed to install %s: %w", target, err)
		}

		return nil
	})
	if err != nil {
		return err
	}

	// An archive without the tool would otherwise install the empty file
	// downloadTool staged for it, and report success.
	if !found {
		return fmt.Errorf("the archive carries no %s", filepath.Join(filepath.Base(binDir), WasmOptName))
	}

	return nil
}

// InstallRustURL is where a developer with no Rust toolchain is sent. It is
// named once so that every refusal below points at the same place.
const InstallRustURL = "https://rustup.rs"

// EnsureCargo locates the cargo that compiles a Rust action.
//
// javy and wasm-opt are fetched into ~/.simple because they are build tooling
// nobody installs on purpose. A Rust toolchain is the opposite: it is the
// developer's own installation, pinned to a channel they chose, and it is what
// `simple test` already runs their tests with. Downloading a second one beside
// it would compile the shipped artifact with a compiler they never tested
// against, so this only looks — and when there is nothing to find it says so in
// the one sentence that ends with the fix.
func EnsureCargo() (string, error) {
	path, err := exec.LookPath("cargo")
	if err != nil {
		return "", fmt.Errorf("cargo was not found on PATH, and this action is written in Rust. Install a Rust toolchain (%s), then build again", InstallRustURL)
	}
	return path, nil
}

// EnsureRustWasmTarget checks that the standard library for RustWasmTarget is
// installed, which is a separate thing from having a Rust toolchain at all.
//
// Without it cargo fails deep in the build with "can't find crate for `std`"
// repeated once per dependency, which reads like a broken action rather than a
// missing component. Refusing here turns that into the one command that fixes
// it.
func EnsureRustWasmTarget() error {
	return EnsureRustWasmTargetContext(context.Background())
}

// EnsureRustWasmTargetContext checks the Rust target with the build context.
func EnsureRustWasmTargetContext(ctx context.Context) error {
	rustc, err := exec.LookPath("rustc")
	if err != nil {
		return fmt.Errorf("rustc was not found on PATH, and this action is written in Rust. Install a Rust toolchain (%s), then build again", InstallRustURL)
	}

	// rustc prints where the target's library directory *would* be whether or
	// not anyone has installed it, so the exit status and the directory answer
	// two different questions: a non-zero exit means this rustc has never heard
	// of the target, and a path that does not exist means it knows the target
	// but the component was never added.
	out, err := exec.CommandContext(ctx, rustc, "--print", "target-libdir", "--target", RustWasmTarget).Output()
	if err != nil {
		return fmt.Errorf("this rustc does not know the %s target. Install a current Rust toolchain (%s), then build again", RustWasmTarget, InstallRustURL)
	}

	libDir := strings.TrimSpace(string(out))
	if libDir == "" || !dirExists(libDir) {
		return fmt.Errorf("the %s target is not installed. Add it with 'rustup target add %s', then build again", RustWasmTarget, RustWasmTarget)
	}
	return nil
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func CompileToWasm(javyPath, jsPath, pluginPath, outputPath string) error {
	return compileToWasm(exec.Command, javyPath, jsPath, pluginPath, outputPath)
}

// CompileToWasmContext runs javy with the build's cancellation context.
func CompileToWasmContext(ctx context.Context, javyPath, jsPath, pluginPath, outputPath string) error {
	return compileToWasm(func(name string, args ...string) *exec.Cmd { return exec.CommandContext(ctx, name, args...) }, javyPath, jsPath, pluginPath, outputPath)
}

func compileToWasm(command func(string, ...string) *exec.Cmd, javyPath, jsPath, pluginPath, outputPath string) error {
	args := []string{
		"build",
		jsPath,
		"-o", outputPath,
	}
	if pluginPath != "" {
		args = append(args, "-C", fmt.Sprintf("plugin=%s", pluginPath))
	}

	cmd := command(javyPath, args...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("javy build failed: %s: %w", string(output), err)
	}
	return nil
}

func OptimizeWasm(wasmOptPath, inputPath, outputPath string, flags []string) error {
	return optimizeWasm(exec.Command, wasmOptPath, inputPath, outputPath, flags)
}

// OptimizeWasmContext runs wasm-opt with the build's cancellation context.
func OptimizeWasmContext(ctx context.Context, wasmOptPath, inputPath, outputPath string, flags []string) error {
	return optimizeWasm(func(name string, args ...string) *exec.Cmd { return exec.CommandContext(ctx, name, args...) }, wasmOptPath, inputPath, outputPath, flags)
}

func optimizeWasm(command func(string, ...string) *exec.Cmd, wasmOptPath, inputPath, outputPath string, flags []string) error {
	args := append([]string{}, flags...)
	args = append(args, inputPath, "-o", outputPath)

	cmd := command(wasmOptPath, args...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("wasm-opt failed: %s: %w", string(output), err)
	}
	return nil
}
