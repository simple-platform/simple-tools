package build

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"simple-cli/internal/fsx"

	"contextualizer/sourcedump"
)

// SourceDumpFile is the name of the file, beside an action's modules in
// build/, that holds the action's source.
const SourceDumpFile = "source.json"

// sourceDumpLanguages maps the build's languages to the contextualizer's.
var sourceDumpLanguages = map[ActionLanguage]sourcedump.Language{
	LanguageTypeScript: sourcedump.TypeScript,
	LanguageGo:         sourcedump.Go,
	LanguageRust:       sourcedump.Rust,
}

// writeSourceDump writes the action's source into build/source.json, which
// travels in the app bundle beside the action's modules.
//
// The contextualizer chooses the files: the action's own source and the local
// files it includes, as the language's own build resolved them, and never a
// dependency, an output, a test or anything that looks like a credential.
// rustDepInfo holds the dep-info files cargo wrote for a Rust action.
func writeSourceDump(ctx context.Context, lang ActionLanguage, actionDir string, rustDepInfo [][]byte) error {
	language, ok := sourceDumpLanguages[lang]
	if !ok {
		return fmt.Errorf("source dump: no path for %s", lang)
	}

	data, err := sourcedump.Build(ctx, sourcedump.Request{
		AppDir:      appDirOf(actionDir),
		ActionDir:   actionDir,
		Language:    language,
		RustDepInfo: rustDepInfo,
	})
	if err != nil {
		return fmt.Errorf("source dump: %w", err)
	}

	buildDir := filepath.Join(actionDir, "build")
	if err := os.MkdirAll(buildDir, fsx.DirPerm); err != nil {
		return fmt.Errorf("source dump: %w", err)
	}
	if err := os.WriteFile(filepath.Join(buildDir, SourceDumpFile), data, fsx.FilePerm); err != nil {
		return fmt.Errorf("source dump: %w", err)
	}
	return nil
}

// appDirOf is the app an action belongs to: the folder holding its actions/
// folder. An action standing on its own is its own app.
func appDirOf(actionDir string) string {
	parent := filepath.Dir(actionDir)
	if filepath.Base(parent) == "actions" {
		return filepath.Dir(parent)
	}
	return actionDir
}
