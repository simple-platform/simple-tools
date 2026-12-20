package deploy

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
)

// FileInfo represents a file to deploy.
type FileInfo struct {
	Path    string // Relative path from app root
	Hash    string // SHA256 hash of content
	Size    int64  // File size in bytes
	Content []byte // File content (loaded in parallel)
}

// FileCollector handles parallel file collection with dependency injection.
type FileCollector struct {
	FS         FileSystem
	NumWorkers int

	// OnProgress, when set, is called once for every path after it is
	// processed, whether it was read, had vanished or failed, so done always
	// reaches total. It runs on the worker goroutines, concurrently and
	// outside any lock, so values can arrive out of order: keep the largest.
	OnProgress func(done, total int)
}

// NewFileCollector creates a FileCollector with default settings.
func NewFileCollector() *FileCollector {
	return &FileCollector{
		FS:         OSFileSystem{},
		NumWorkers: runtime.NumCPU(),
	}
}

// CollectFiles gathers all deployable files with MAXIMUM parallelization.
// Mirrors Publisher.stream_files/1 logic from simple_devops.
func (c *FileCollector) CollectFiles(appPath string) (map[string]FileInfo, error) {
	// Collect file paths first (fast, single-threaded)
	paths, err := c.collectPaths(appPath)
	if err != nil {
		return nil, err
	}

	if len(paths) == 0 {
		return make(map[string]FileInfo), nil
	}

	// Process files in parallel
	numWorkers := min(max(c.NumWorkers, 1), len(paths))
	total := len(paths)

	jobs := make(chan string, len(paths))
	results := make(chan *FileInfo, len(paths))
	errs := make(chan error, len(paths))

	var processed atomic.Int64
	var wg sync.WaitGroup
	for range numWorkers {
		wg.Go(func() {
			for path := range jobs {
				fi, err := c.processFile(appPath, path)
				switch {
				case err != nil:
					errs <- err
				case fi != nil:
					results <- fi
				}

				done := processed.Add(1)
				if c.OnProgress != nil {
					c.OnProgress(int(done), total)
				}
			}
		})
	}

	// Send jobs
	for _, p := range paths {
		jobs <- p
	}
	close(jobs)

	// Wait for workers to finish
	wg.Wait()
	close(results)
	close(errs)

	// Check for errors
	var firstErr error
	for err := range errs {
		if firstErr == nil {
			firstErr = err
		}
	}
	if firstErr != nil {
		return nil, firstErr
	}

	// Collect results
	files := make(map[string]FileInfo)
	for fi := range results {
		files[fi.Path] = *fi
	}

	return files, nil
}

// collectPaths returns all file paths to be deployed.
//
// This is a HAND-COPIED MIRROR of the platform's own allowlist, which lives in
// SimpleDevOps.Publisher.stream_files/1 and again in SimpleDevOps.CasBuilder --
// three copies of one list, in two languages, across two repositories, with
// nothing comparing them. The copies have already disagreed once: this one was
// missing action.json while both of the others carried it, so an app deployed
// through this command uploaded a file set the platform would have included and
// then failed to install. A comment claiming a mirror is not a mirror. Anything
// added on either side has to be added by hand on the other.
func (c *FileCollector) collectPaths(appPath string) ([]string, error) {
	var paths []string

	// Root config files
	for _, name := range []string{"app.scl", "tables.scl"} {
		fullPath := filepath.Join(appPath, name)
		if _, err := c.FS.Stat(fullPath); err == nil {
			paths = append(paths, name)
		}
	}

	// Security directory - all files
	paths = append(paths, c.globFiles(appPath, "security")...)

	// Scripts directory - all files
	paths = append(paths, c.globFiles(appPath, "scripts")...)

	// Records directory - all files
	paths = append(paths, c.globFiles(appPath, "records")...)

	// Assets directory - all files
	paths = append(paths, c.globFiles(appPath, "assets")...)

	// Knowledge directory - all files
	paths = append(paths, c.globFiles(appPath, "knowledge")...)

	// Actions - the built modules, and the metadata a record can read.
	//
	// action.json IS DEPLOYED, and leaving it out breaks the install rather than
	// the upload. A record file may source a field from the generated artifact
	// instead of restating it -- `$file('actions/<name>/action.json') | $json() |
	// $jq('.description')` -- which is the arrangement that keeps a logic record's
	// description and parameter schema from drifting away from the action they
	// describe. That expression resolves against the deployed file set, so an app
	// using it uploaded cleanly and then failed every such record with a
	// file_not_found out of content storage.
	actionsDir := filepath.Join(appPath, "actions")
	entries, err := os.ReadDir(actionsDir)
	if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("failed to read actions directory: %w", err)
	}

	for _, entry := range entries {
		if entry.IsDir() {
			// release.wasm
			wasmPath := filepath.Join("actions", entry.Name(), "build", "release.wasm")
			if _, err := c.FS.Stat(filepath.Join(appPath, wasmPath)); err == nil {
				paths = append(paths, wasmPath)
			}
			// release.async.wasm
			asyncWasmPath := filepath.Join("actions", entry.Name(), "build", "release.async.wasm")
			if _, err := c.FS.Stat(filepath.Join(appPath, asyncWasmPath)); err == nil {
				paths = append(paths, asyncWasmPath)
			}
			// source.json: the action's source, which the platform keeps
			// privately for its own use and never shows to app users.
			sourcePath := filepath.Join("actions", entry.Name(), "build", "source.json")
			if _, err := c.FS.Stat(filepath.Join(appPath, sourcePath)); err == nil {
				paths = append(paths, sourcePath)
			}
			// action.json
			metadataPath := filepath.Join("actions", entry.Name(), "action.json")
			if _, err := c.FS.Stat(filepath.Join(appPath, metadataPath)); err == nil {
				paths = append(paths, metadataPath)
			}
		}
	}

	// Spaces - dist/ build outputs only (source not deployed)
	spacesDir := filepath.Join(appPath, "spaces")
	spaceEntries, err := os.ReadDir(spacesDir)
	if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("failed to read spaces directory: %w", err)
	}

	for _, entry := range spaceEntries {
		if entry.IsDir() {
			paths = append(paths, c.globFiles(appPath, filepath.Join("spaces", entry.Name(), "dist"))...)
		}
	}

	return paths, nil
}

// globFiles recursively finds all files in a directory.
func (c *FileCollector) globFiles(appPath, dir string) []string {
	var result []string
	dirPath := filepath.Join(appPath, dir)

	_ = filepath.WalkDir(dirPath, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			// Skip coverage directories
			if d.Name() == "coverage" {
				return filepath.SkipDir
			}
			return nil
		}

		// Skip test files
		if strings.HasSuffix(d.Name(), ".test.js") || strings.HasSuffix(d.Name(), ".test.ts") {
			return nil
		}

		rel, _ := filepath.Rel(appPath, path)
		result = append(result, rel)
		return nil
	})

	return result
}

// processFile reads a file, computes hash, and returns FileInfo.
func (c *FileCollector) processFile(appPath, relPath string) (*FileInfo, error) {
	absPath := filepath.Join(appPath, relPath)

	content, err := c.FS.ReadFile(absPath)
	if err != nil {
		// File might have been deleted between path collection and processing
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	hash := sha256.Sum256(content)

	return &FileInfo{
		Path:    relPath,
		Hash:    hex.EncodeToString(hash[:]),
		Size:    int64(len(content)),
		Content: content,
	}, nil
}

// DeployResult represents the result of a successful deployment.
type DeployResult struct {
	AppID     string `json:"app_id"`
	Version   string `json:"version"`
	FileCount int    `json:"file_count"`
}
