package agents

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"simple-cli/internal/fsx"
)

const recordFileSuffix = ".scl"

// checkRecordNames refuses record file names the platform's installer cannot
// load, and names it would mix up. It looks at the same files a deploy
// uploads under records/: every file ending in exactly ".scl", skipping any
// folder named "coverage".
func (a *App) checkRecordNames(fsys fsx.FileSystem, add func(string, int, string)) error {
	files, err := uploadedRecordFiles(fsys, filepath.Join(a.Dir, "records"))
	if err != nil {
		return fmt.Errorf("failed to list %s: %w", relative(a.RepoRoot, filepath.Join(a.Dir, "records")), err)
	}
	first := map[string]string{}
	for _, file := range files {
		rel := relative(a.RepoRoot, file)
		key := strings.TrimSuffix(filepath.Base(file), recordFileSuffix)
		if !recordNameLoads(key) {
			add(rel, 0, "the platform reads the number at the start of a record file's name to order the records, and cannot read one here: name it <number>_<name>.scl or <number>.<number>_<name>.scl, such as 10_actions.scl or 24.1_knowledge.scl")
			continue
		}
		if other, ok := first[key]; ok {
			add(rel, 0, fmt.Sprintf("has the same name as %s: the platform tells record files apart by name alone, ignoring folders, so one would silently replace the other; rename one of them", other))
			continue
		}
		first[key] = rel
	}
	return nil
}

// recordNameLoads reports whether the installer can order a record file whose
// name, without its ".scl" ending, is key: an "_" must follow one or more
// dot-separated whole numbers, each with an optional sign.
func recordNameLoads(key string) bool {
	number, _, found := strings.Cut(key, "_")
	if !found {
		return false
	}
	for _, group := range strings.Split(number, ".") {
		digits := group
		if strings.HasPrefix(group, "+") || strings.HasPrefix(group, "-") {
			digits = group[1:]
		}
		if digits == "" || strings.Trim(digits, "0123456789") != "" {
			return false
		}
	}
	return true
}

// uploadedRecordFiles lists, sorted, the files under root that a deploy
// uploads and the installer loads as records.
func uploadedRecordFiles(fsys fsx.FileSystem, root string) ([]string, error) {
	all, err := allFiles(fsys, root)
	if err != nil {
		return nil, err
	}
	var result []string
	for _, path := range all {
		if !strings.HasSuffix(path, recordFileSuffix) {
			continue
		}
		rel, err := filepath.Rel(root, path)
		if err != nil || slices.Contains(strings.Split(filepath.ToSlash(rel), "/"), "coverage") {
			continue
		}
		result = append(result, path)
	}
	return result, nil
}
