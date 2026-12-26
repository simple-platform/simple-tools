package build

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"simple-cli/internal/fsx"
)

// BrowserFileName is the file a TypeScript action marked for the browser
// runs from in a page. It sits beside release.wasm and release.async.wasm.
const BrowserFileName = "release.browser.wasm"

// browserFileSkipped says why an action gets no browser file, or is "" when it
// gets one. The browser file relies on how the SDK makes platform calls from
// version 2.0 on, so an action on an earlier SDK gets only the other files.
// That is not a failure: the action still builds and runs.
func browserFileSkipped(actionDir string) string {
	manifest, found := fsx.ResolveUpward(fsx.OSFileSystem{}, actionDir, "node_modules", filepath.FromSlash(sdkPackage), "package.json")
	if !found {
		return fmt.Sprintf("No %s: %s is not installed for this action, and that file needs version 2.0 or later.", BrowserFileName, sdkPackage)
	}
	version := installedVersion(manifest)
	major, err := strconv.Atoi(strings.SplitN(version, ".", 2)[0])
	if err != nil || major < 2 {
		return fmt.Sprintf("No %s: this action uses %s %s, and that file needs version 2.0 or later.", BrowserFileName, sdkPackage, version)
	}
	return ""
}

// installedVersion is the version a package.json names, or "of an unknown
// version" when it cannot be read.
func installedVersion(manifest string) string {
	data, err := os.ReadFile(manifest)
	if err == nil {
		var pkg struct {
			Version string `json:"version"`
		}
		if json.Unmarshal(data, &pkg) == nil && pkg.Version != "" {
			return pkg.Version
		}
	}
	return "of an unknown version"
}

// buildBrowserFile writes build/release.browser.wasm: the server's bundle
// compiled on the browser engine. It is optimised as the server's file is,
// without asyncify: this engine never pauses inside a call, it returns to the
// page instead.
func (m *BuildManager) buildBrowserFile(ctx context.Context, buildDir, syncBundle string, report func(string)) error {
	report("Compiling (Browser)...")
	original := filepath.Join(buildDir, "release.ori.browser.wasm")
	if err := CompileToWasmContextFunc(ctx, m.tools.Javy, syncBundle, m.tools.RuntimePluginBrowser, original); err != nil {
		return err
	}
	report("Optimizing (Browser)...")
	return OptimizeWasmContextFunc(ctx, m.tools.WasmOpt, original, filepath.Join(buildDir, BrowserFileName),
		[]string{"-Oz", "--disable-gc"})
}
