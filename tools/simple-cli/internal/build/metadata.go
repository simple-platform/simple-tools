package build

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"simple-cli/internal/fsx"
)

// ExtractMetadata generates action.json from an action's own source.
//
// FAILING IS FATAL TO THE BUILD: what comes out of here is the action's
// description, its input schema, and its statement about whether an agent may
// call it, so a build that could not produce them has verified nothing about any
// of the three — and the build carries on to package artifacts that the file
// beside them no longer describes.
//
// ONE GENERATOR DESCRIBES AN ACTION, AND THIS TOOL RUNS IT RATHER THAN ITS OWN
// READING OF THE SAME CONTRACT. A Go action used to be described by seven
// hundred lines of Go living in this package, parsing the same doc comments and
// the same struct tags as the generator the platform runs. Two implementations
// of one contract is two contracts: they had already drifted — one joined a
// description's lines with spaces where the other kept the newlines, and one
// read a payload field's annotations where the other did not — and an author
// building through this tool got a different file from the same source.
//
// Nothing here could reach that code either: at the time, extraction ran only
// for an action with `src/index.ts` beside it, so what those seven hundred lines
// produced was a second contract that could never be exercised or contradicted.
//
// The language is still detected, because THAT question this tool must answer:
// an action with both sources or neither has a problem the generator would
// describe as a missing root type, and an empty action.json is worse than a
// refusal.
//
// IT IS DETECTED BY THE ONE DETECTOR THE BUILD USES. There were two, and they
// did not know the same languages: this path recognised TypeScript and Go, and
// the compiler's path recognised Rust as well. So a Rust action was compiled by
// a tool that knew what it was and described by one that did not — the module
// was built, and the file beside it saying what the action is and whether an
// agent may call it was never written, from a build that reported success with
// a warning. Two answers to "what language is this" is two answers, and the
// build has to act on both of them.
//
// When the failure is a refusal — the source says something the exposure
// vocabulary does not admit — the action.json already on disk is discarded
// with it. That file was generated from an earlier source; leaving it is how a
// rejected edit still ships, because every later reader sees a well-formed file
// and nothing that says which source it came from.
func ExtractMetadata(fs fsx.FileSystem, actionDir string) error {
	_, err := ExtractMetadataWithNotes(fs, actionDir)
	return err
}

// ExtractMetadataWithNotes is ExtractMetadata, and also returns the notes the
// generator wrote while describing the action: things the description leaves
// out, such as a limit it has no way to state. The build shows them to the
// author. They are empty when the generator had nothing to say, and they never
// make a build fail.
func ExtractMetadataWithNotes(fs fsx.FileSystem, actionDir string) (string, error) {
	return ExtractMetadataWithNotesContext(context.Background(), fs, actionDir)
}

// ExtractMetadataWithNotesContext runs the generator with the build context.
func ExtractMetadataWithNotesContext(ctx context.Context, fs fsx.FileSystem, actionDir string) (string, error) {
	lang, err := detectActionLanguage(fs, actionDir)
	if err != nil {
		return "", fmt.Errorf("failed to detect action language: %w", err)
	}

	notes, err := describeActionFromSourceContext(ctx, fs, actionDir, lang)
	if err != nil {
		return "", discardStaleActionJSON(fs, actionDir, err)
	}

	return notes, nil
}

// discardStaleActionJSON removes a generated action.json that the source it was
// generated from has since made untrue, and hands back the refusal that made it
// so.
//
// Only a refusal discards. A generator that could not run leaves the file
// alone: it may still be a faithful description, and deleting every action's
// metadata because `node` is missing would turn one environment problem into a
// working tree nobody can build from.
func discardStaleActionJSON(fs fsx.FileSystem, actionDir string, cause error) error {
	var refusal *AnnotationRefusal
	if !errors.As(cause, &refusal) {
		return cause
	}

	if err := fs.Remove(filepath.Join(actionDir, "action.json")); err != nil {
		return fmt.Errorf("%w (and its stale action.json could not be removed: %v)", cause, err)
	}

	return cause
}

// describeActionFromSource is implemented in metadata_generator.go
// detectActionLanguage is implemented in env.go, and is the same reading the
// compiler's path makes.
