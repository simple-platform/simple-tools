package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"simple-cli/internal/fsx"
	"simple-cli/internal/home"
)

const (
	publicSkillsRepo    = "simple-platform/simple-tools"
	internalSkillsRepo  = "simple-platform/skills"
	skillsDefaultBranch = "main"

	publicSkillsArchiveURL   = "https://github.com/" + publicSkillsRepo + "/archive/refs/heads/" + skillsDefaultBranch + ".tar.gz"
	internalSkillsTarballURL = "https://api.github.com/repos/" + internalSkillsRepo + "/tarball/" + skillsDefaultBranch
	internalSkillsHTTPSURL   = "https://github.com/" + internalSkillsRepo + ".git"
	internalSkillsSSHURL     = "git@github.com:" + internalSkillsRepo + ".git"

	skillsManifestFile = "skills-manifest.json"
	skillsFetchTimeout = 2 * time.Minute
	maxSkillsArchive   = 64 << 20 // 64 MiB
	maxSkillFile       = 16 << 20 // 16 MiB
)

var (
	skillsInternal bool
	skillsDir      string

	errInternalRepoAccess = errors.New("private repository " + internalSkillsRepo + " is not accessible")

	// skillsDepsFor builds runtime dependencies; replaced in tests.
	skillsDepsFor = defaultSkillsDeps
)

var skillsCmd = &cobra.Command{
	Use:   "skills",
	Short: "Fetch and update Simple Platform agent skills",
	Long: `Fetch and install or update Simple Platform agent skills from GitHub.

By default, only public app-building skills from simple-platform/simple-tools
are fetched and installed. Engineers with access to the private
simple-platform/skills repository can pass --internal to fetch internal skills
as well.`,
	Args: cobra.NoArgs,
}

var skillsUpdateCmd = &cobra.Command{
	Use:     "update",
	Aliases: []string{"install"},
	Short:   "Fetch and install or update public agent skills (--internal for internal skills)",
	Long: `Download the latest public platform skills from simple-platform/simple-tools
and install or update them in your global agent skill directories:

  ~/.agents/skills/          (Codex IDE extension, Antigravity, Cursor, Copilot)
  ~/.gemini/config/skills/   (Antigravity primary global directory)

Use --dir to install into a specific directory instead.
Pass --internal to also fetch internal skills from the private
simple-platform/skills repository (accessible only to Simple Platform engineers
via GH_TOKEN, GITHUB_TOKEN, git credentials, or SSH).

Previously installed skills removed upstream are pruned using
~/.simple/skills-manifest.json. Existing symlinks and skills not managed by
this command are left untouched.

Examples:
  simple skills update
  simple skills install
  simple skills update --internal
  simple skills update --dir ./my-skills`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		deps, err := skillsDepsFor()
		if err != nil {
			return err
		}
		return runSkillsUpdate(cmd.Context(), cmd.OutOrStdout(), deps, skillsUpdateOptions{
			internal: skillsInternal,
			dir:      skillsDir,
			jsonMode: jsonOutput,
		})
	},
}

func init() {
	RootCmd.AddCommand(skillsCmd)
	skillsCmd.AddCommand(skillsUpdateCmd)
	skillsUpdateCmd.Flags().BoolVar(&skillsInternal, "internal", false, "also fetch internal skills from "+internalSkillsRepo+" (engineers with private repo access only)")
	skillsUpdateCmd.Flags().StringVar(&skillsDir, "dir", "", "install skills into this directory instead of the default global skill directories")
}

// skillsFS adds link-aware inspection to fsx.FileSystem so symlinks are never
// overwritten or deleted.
type skillsFS interface {
	fsx.FileSystem
	Lstat(name string) (fs.FileInfo, error)
}

type skillsDeps struct {
	fsys          skillsFS
	homeDir       string
	fetchPublic   func(ctx context.Context) ([]fetchedSkill, error)
	fetchInternal func(ctx context.Context) ([]fetchedSkill, error)
}

type skillsUpdateOptions struct {
	internal bool
	dir      string
	jsonMode bool
}

type fetchedSkillFile struct {
	relPath    string // slash-separated path relative to the skill directory
	content    []byte
	executable bool
}

type fetchedSkill struct {
	name  string
	files []fetchedSkillFile
}

type skillsManifest struct {
	Targets map[string]skillsTargetManifest `json:"targets"`
}

type skillsTargetManifest struct {
	Public   []string `json:"public,omitempty"`
	Internal []string `json:"internal,omitempty"`
}

type skillsTierResult struct {
	Skills  []string `json:"skills"`
	Updated []string `json:"updated"`
	Removed []string `json:"removed"`
	Skipped []string `json:"skipped,omitempty"`
}

type skillsUpdateResult struct {
	Targets  []string          `json:"targets"`
	Public   skillsTierResult  `json:"public"`
	Internal *skillsTierResult `json:"internal,omitempty"`
	UpToDate bool              `json:"upToDate"`
}

func defaultSkillsDeps() (skillsDeps, error) {
	homeDir, err := home.Dir()
	if err != nil {
		return skillsDeps{}, fmt.Errorf("failed to find the home directory: %w", err)
	}
	client := &http.Client{}
	userAgent := "simple-cli/" + Version
	return skillsDeps{
		fsys:    fsx.OSFileSystem{},
		homeDir: homeDir,
		fetchPublic: func(ctx context.Context) ([]fetchedSkill, error) {
			return fetchPublicSkills(ctx, client, userAgent)
		},
		fetchInternal: func(ctx context.Context) ([]fetchedSkill, error) {
			return fetchInternalSkills(ctx, client, userAgent)
		},
	}, nil
}

func runSkillsUpdate(ctx context.Context, out io.Writer, deps skillsDeps, opts skillsUpdateOptions) error {
	targets, err := resolveSkillTargets(deps.homeDir, opts.dir)
	if err != nil {
		return err
	}
	manifestPath := filepath.Join(deps.homeDir, ".simple", skillsManifestFile)
	manifest, err := loadSkillsManifest(deps.fsys, manifestPath)
	if err != nil {
		return err
	}

	publicCtx, cancelPublic := context.WithTimeout(ctx, skillsFetchTimeout)
	defer cancelPublic()
	publicSkills, err := deps.fetchPublic(publicCtx)
	if err != nil {
		return fmt.Errorf("failed to fetch public skills from %s: %w", publicSkillsRepo, err)
	}

	publicRes, publicClaimed, err := syncSkillsTier(deps.fsys, targets, manifest, "public", publicSkills, nil)
	if err != nil {
		return err
	}
	// Persist public updates before attempting the optional private repo so a
	// failed --internal access check leaves public manifest state accurate.
	if err := saveSkillsManifest(deps.fsys, manifestPath, manifest); err != nil {
		return err
	}

	var internalRes *skillsTierResult
	if opts.internal {
		internalCtx, cancelInternal := context.WithTimeout(ctx, skillsFetchTimeout)
		defer cancelInternal()
		internalSkills, err := deps.fetchInternal(internalCtx)
		if err != nil {
			return fmt.Errorf("public skills were updated, but internal skills could not be fetched: %w", err)
		}
		res, _, err := syncSkillsTier(deps.fsys, targets, manifest, "internal", internalSkills, publicClaimed)
		if err != nil {
			return err
		}
		if err := saveSkillsManifest(deps.fsys, manifestPath, manifest); err != nil {
			return err
		}
		internalRes = &res
	}

	result := skillsUpdateResult{
		Targets:  targets,
		Public:   publicRes,
		Internal: internalRes,
		UpToDate: isTierUpToDate(publicRes) && (internalRes == nil || isTierUpToDate(*internalRes)),
	}

	if opts.jsonMode {
		return printJSONTo(out, result)
	}
	printSkillsUpdateResult(out, result)
	return nil
}

func isTierUpToDate(res skillsTierResult) bool {
	return len(res.Updated) == 0 && len(res.Removed) == 0
}

func printSkillsUpdateResult(out io.Writer, result skillsUpdateResult) {
	if result.UpToDate && len(result.Public.Skipped) == 0 && (result.Internal == nil || len(result.Internal.Skipped) == 0) {
		_, _ = fmt.Fprintln(out, "Skills are already up to date.")
		return
	}
	printSkillsTier(out, "Public skills", result.Public)
	if result.Internal != nil {
		printSkillsTier(out, "Internal skills", *result.Internal)
	}
	_, _ = fmt.Fprintf(out, "Installed into: %s\n", strings.Join(result.Targets, ", "))
}

func printSkillsTier(out io.Writer, label string, res skillsTierResult) {
	_, _ = fmt.Fprintf(out, "%s: %d available, %d updated, %d removed\n", label, len(res.Skills), len(res.Updated), len(res.Removed))
	for _, name := range res.Updated {
		_, _ = fmt.Fprintf(out, "  Updated %s\n", name)
	}
	for _, name := range res.Removed {
		_, _ = fmt.Fprintf(out, "  Removed %s\n", name)
	}
	for _, note := range res.Skipped {
		_, _ = fmt.Fprintf(out, "  Skipped %s\n", note)
	}
}

func resolveSkillTargets(homeDir, customDir string) ([]string, error) {
	if strings.TrimSpace(customDir) != "" {
		abs, err := filepath.Abs(customDir)
		if err != nil {
			return nil, fmt.Errorf("failed to resolve --dir %q: %w", customDir, err)
		}
		return []string{filepath.Clean(abs)}, nil
	}
	return []string{
		filepath.Join(homeDir, ".agents", "skills"),
		filepath.Join(homeDir, ".gemini", "config", "skills"),
	}, nil
}

func loadSkillsManifest(fsys skillsFS, manifestPath string) (*skillsManifest, error) {
	raw, err := fsys.ReadFile(manifestPath)
	if err != nil {
		if os.IsNotExist(err) {
			return &skillsManifest{Targets: make(map[string]skillsTargetManifest)}, nil
		}
		return nil, fmt.Errorf("failed to read skills manifest %s: %w", manifestPath, err)
	}
	var m skillsManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return &skillsManifest{Targets: make(map[string]skillsTargetManifest)}, nil
	}
	if m.Targets == nil {
		m.Targets = make(map[string]skillsTargetManifest)
	}
	return &m, nil
}

func saveSkillsManifest(fsys skillsFS, manifestPath string, manifest *skillsManifest) error {
	if err := fsys.MkdirAll(filepath.Dir(manifestPath), fsx.DirPerm); err != nil {
		return fmt.Errorf("failed to create skills manifest directory: %w", err)
	}
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to encode skills manifest: %w", err)
	}
	raw = append(raw, '\n')
	if err := fsys.WriteFile(manifestPath, raw, fsx.FilePerm); err != nil {
		return fmt.Errorf("failed to write skills manifest %s: %w", manifestPath, err)
	}
	return nil
}

func syncSkillsTier(
	fsys skillsFS,
	targets []string,
	manifest *skillsManifest,
	tier string,
	skills []fetchedSkill,
	reserved map[string]bool,
) (skillsTierResult, map[string]bool, error) {
	res := skillsTierResult{
		Skills:  make([]string, 0, len(skills)),
		Updated: []string{},
		Removed: []string{},
	}
	updatedSet := make(map[string]bool)
	removedSet := make(map[string]bool)
	skippedSet := make(map[string]bool)
	claimed := make(map[string]bool, len(skills))

	sortedSkills := append([]fetchedSkill(nil), skills...)
	sort.Slice(sortedSkills, func(i, j int) bool { return sortedSkills[i].name < sortedSkills[j].name })
	for _, skill := range sortedSkills {
		res.Skills = append(res.Skills, skill.name)
		if !reserved[skill.name] {
			claimed[skill.name] = true
		}
	}

	for _, target := range targets {
		if err := fsys.MkdirAll(target, fsx.DirPerm); err != nil {
			return skillsTierResult{}, nil, fmt.Errorf("failed to create skills directory %s: %w", target, err)
		}

		entry := manifest.Targets[target]
		var prevPaths []string
		if tier == "public" {
			prevPaths = entry.Public
		} else {
			prevPaths = entry.Internal
		}

		nextPaths := make([]string, 0)
		nextPathSet := make(map[string]bool)

		for _, skill := range sortedSkills {
			if reserved[skill.name] {
				skippedSet[skill.name+" (conflicts with public skill)"] = true
				continue
			}
			skillRoot := filepath.Join(target, skill.name)
			if isSymlinkPath(fsys, skillRoot) {
				skippedSet[skill.name+" (symlink)"] = true
				continue
			}
			skillChanged := false
			for _, f := range skill.files {
				rel := path.Join(skill.name, f.relPath)
				if !isSafeRelativeSkillPath(rel) {
					return skillsTierResult{}, nil, fmt.Errorf("refusing unsafe skill path %q", rel)
				}
				dest := filepath.Join(target, filepath.FromSlash(rel))
				if isSymlinkPath(fsys, dest) {
					skippedSet[rel+" (symlink)"] = true
					continue
				}
				nextPaths = append(nextPaths, rel)
				nextPathSet[rel] = true

				current, readErr := fsys.ReadFile(dest)
				if readErr != nil && !os.IsNotExist(readErr) {
					return skillsTierResult{}, nil, fmt.Errorf("failed to read %s: %w", dest, readErr)
				}
				if readErr == nil && bytes.Equal(current, f.content) {
					continue
				}
				if err := fsys.MkdirAll(filepath.Dir(dest), fsx.DirPerm); err != nil {
					return skillsTierResult{}, nil, fmt.Errorf("failed to create directory for %s: %w", dest, err)
				}
				perm := fsx.FilePerm
				if f.executable {
					perm = fsx.ExecPerm
				}
				if err := fsys.WriteFile(dest, f.content, perm); err != nil {
					return skillsTierResult{}, nil, fmt.Errorf("failed to write %s: %w", dest, err)
				}
				skillChanged = true
			}
			if skillChanged {
				updatedSet[skill.name] = true
			}
		}

		for _, oldRel := range prevPaths {
			if nextPathSet[oldRel] || !isSafeRelativeSkillPath(oldRel) {
				continue
			}
			skillName, _, _ := strings.Cut(oldRel, "/")
			skillRoot := filepath.Join(target, skillName)
			if isSymlinkPath(fsys, skillRoot) {
				continue
			}
			dest := filepath.Join(target, filepath.FromSlash(oldRel))
			info, err := fsys.Lstat(dest)
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			if err := fsys.Remove(dest); err != nil {
				return skillsTierResult{}, nil, fmt.Errorf("failed to remove stale skill file %s: %w", dest, err)
			}
			removeEmptySkillDirs(fsys, target, filepath.Dir(dest))
			if !claimed[skillName] {
				removedSet[skillName] = true
			}
		}

		sort.Strings(nextPaths)
		if tier == "public" {
			entry.Public = nextPaths
		} else {
			entry.Internal = nextPaths
		}
		manifest.Targets[target] = entry
	}

	res.Updated = sortedKeys(updatedSet)
	res.Removed = sortedKeys(removedSet)
	if len(skippedSet) > 0 {
		res.Skipped = sortedKeys(skippedSet)
	}
	return res, claimed, nil
}

func isSymlinkPath(fsys skillsFS, name string) bool {
	info, err := fsys.Lstat(name)
	return err == nil && info.Mode()&fs.ModeSymlink != 0
}

func removeEmptySkillDirs(fsys skillsFS, targetRoot, dir string) {
	cleanRoot := filepath.Clean(targetRoot)
	for current := filepath.Clean(dir); current != cleanRoot && strings.HasPrefix(current, cleanRoot+string(filepath.Separator)); current = filepath.Dir(current) {
		entries, err := fsys.ReadDir(current)
		if err != nil || len(entries) != 0 {
			return
		}
		if err := fsys.Remove(current); err != nil {
			return
		}
	}
}

func sortedKeys(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func fetchPublicSkills(ctx context.Context, client *http.Client, userAgent string) ([]fetchedSkill, error) {
	files, err := downloadGitHubTarball(ctx, client, publicSkillsArchiveURL, userAgent, "")
	if err != nil {
		return nil, err
	}
	return extractSkillsFromFiles(files)
}

func fetchInternalSkills(ctx context.Context, client *http.Client, userAgent string) ([]fetchedSkill, error) {
	token := strings.TrimSpace(os.Getenv("GH_TOKEN"))
	if token == "" {
		token = strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
	}
	var tokenErr error
	if token != "" {
		files, err := downloadGitHubTarball(ctx, client, internalSkillsTarballURL, userAgent, token)
		if err == nil {
			return extractSkillsFromFiles(files)
		}
		if !errors.Is(err, errInternalRepoAccess) {
			return nil, err
		}
		tokenErr = err
	}

	if _, err := exec.LookPath("git"); err != nil {
		if tokenErr != nil {
			return nil, fmt.Errorf("%w: token was rejected and git is not installed", errInternalRepoAccess)
		}
		return nil, fmt.Errorf("%w: set GH_TOKEN/GITHUB_TOKEN or install git with access to %s", errInternalRepoAccess, internalSkillsRepo)
	}

	var lastErr error
	for _, repoURL := range []string{internalSkillsHTTPSURL, internalSkillsSSHURL} {
		files, err := fetchSkillsViaGitClone(ctx, repoURL)
		if err == nil {
			return extractSkillsFromFiles(files)
		}
		lastErr = err
	}
	return nil, fmt.Errorf("%w: %v (only authorized Simple Platform engineers can fetch internal skills)", errInternalRepoAccess, lastErr)
}

type repoFileEntry struct {
	content    []byte
	executable bool
}

func downloadGitHubTarball(ctx context.Context, client *http.Client, url, userAgent, bearerToken string) (map[string]repoFileEntry, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to build request for %s: %w", url, err)
	}
	req.Header.Set("User-Agent", userAgent)
	if bearerToken != "" {
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("Authorization", "Bearer "+bearerToken)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to reach %s: %w", url, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusNotFound {
		if bearerToken != "" {
			return nil, fmt.Errorf("%w (HTTP %d)", errInternalRepoAccess, resp.StatusCode)
		}
		return nil, fmt.Errorf("%s answered %s", url, resp.Status)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %s", url, resp.Status)
	}

	gz, err := gzip.NewReader(io.LimitReader(resp.Body, maxSkillsArchive+1))
	if err != nil {
		return nil, fmt.Errorf("failed to decompress archive from %s: %w", url, err)
	}
	defer func() { _ = gz.Close() }()

	return readTarFiles(tar.NewReader(gz))
}

func readTarFiles(tr *tar.Reader) (map[string]repoFileEntry, error) {
	files := make(map[string]repoFileEntry)
	var total int64
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("failed to read skills archive: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		rawName := strings.TrimPrefix(hdr.Name, "./")
		if !isSafeRelativeSkillPath(rawName) {
			continue
		}
		_, rel, ok := strings.Cut(rawName, "/")
		if !ok || !isSafeRelativeSkillPath(rel) {
			continue
		}
		if hdr.Size > maxSkillFile {
			return nil, fmt.Errorf("archive file %s exceeds %d bytes", rel, maxSkillFile)
		}
		data, err := io.ReadAll(io.LimitReader(tr, maxSkillFile+1))
		if err != nil {
			return nil, fmt.Errorf("failed to read %s from archive: %w", rel, err)
		}
		if int64(len(data)) > maxSkillFile {
			return nil, fmt.Errorf("archive file %s exceeds %d bytes", rel, maxSkillFile)
		}
		total += int64(len(data))
		if total > maxSkillsArchive {
			return nil, fmt.Errorf("skills archive exceeds %d bytes", maxSkillsArchive)
		}
		files[rel] = repoFileEntry{
			content:    data,
			executable: hdr.Mode&0o111 != 0,
		}
	}
	return files, nil
}

func fetchSkillsViaGitClone(ctx context.Context, repoURL string) (map[string]repoFileEntry, error) {
	tmpDir, err := os.MkdirTemp("", "simple-skills-*")
	if err != nil {
		return nil, fmt.Errorf("failed to create temporary directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	cmd := exec.CommandContext(ctx, "git", "clone", "--depth", "1", "--branch", skillsDefaultBranch, "--single-branch", repoURL, tmpDir)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("git clone %s failed: %s", repoURL, msg)
	}

	return readRepoFilesFromFS(os.DirFS(tmpDir))
}

func readRepoFilesFromFS(root fs.FS) (map[string]repoFileEntry, error) {
	files := make(map[string]repoFileEntry)
	err := fs.WalkDir(root, ".", func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if p == ".git" {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 || !d.Type().IsRegular() {
			return nil
		}
		if !isSafeRelativeSkillPath(p) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Size() > maxSkillFile {
			return fmt.Errorf("repository file %s exceeds %d bytes", p, maxSkillFile)
		}
		data, err := fs.ReadFile(root, p)
		if err != nil {
			return err
		}
		files[p] = repoFileEntry{
			content:    data,
			executable: info.Mode()&0o111 != 0,
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("failed to read cloned skills repository: %w", err)
	}
	return files, nil
}

type marketplaceCatalog struct {
	Plugins []struct {
		Name   string          `json:"name"`
		Source json.RawMessage `json:"source"`
	} `json:"plugins"`
}

func parseMarketplaceSources(data []byte) ([]string, error) {
	var catalog marketplaceCatalog
	if err := json.Unmarshal(data, &catalog); err != nil {
		return nil, fmt.Errorf("failed to parse marketplace catalog: %w", err)
	}
	sources := make([]string, 0, len(catalog.Plugins))
	for _, plugin := range catalog.Plugins {
		var sourcePath string
		if err := json.Unmarshal(plugin.Source, &sourcePath); err != nil {
			var obj struct {
				Path string `json:"path"`
			}
			if objErr := json.Unmarshal(plugin.Source, &obj); objErr != nil {
				return nil, fmt.Errorf("invalid plugin source for %q in marketplace catalog", plugin.Name)
			}
			sourcePath = obj.Path
		}
		cleaned := path.Clean(strings.TrimPrefix(strings.TrimSpace(sourcePath), "./"))
		if cleaned == "" || cleaned == "." {
			continue
		}
		if !isSafeRelativeSkillPath(cleaned) {
			return nil, fmt.Errorf("unsafe plugin source %q in marketplace catalog", sourcePath)
		}
		sources = append(sources, cleaned)
	}
	return sources, nil
}

func extractSkillsFromFiles(repoFiles map[string]repoFileEntry) ([]fetchedSkill, error) {
	var catalogData []byte
	for _, catalogPath := range []string{".claude-plugin/marketplace.json", ".agents/plugins/marketplace.json"} {
		if entry, ok := repoFiles[catalogPath]; ok {
			catalogData = entry.content
			break
		}
	}
	if len(catalogData) == 0 {
		return nil, fmt.Errorf("marketplace catalog not found in repository")
	}

	sources, err := parseMarketplaceSources(catalogData)
	if err != nil {
		return nil, err
	}

	skillMap := make(map[string]map[string]fetchedSkillFile)
	hasSkillMD := make(map[string]bool)

	for _, source := range sources {
		prefix := source + "/skills/"
		for repoPath, entry := range repoFiles {
			if !strings.HasPrefix(repoPath, prefix) {
				continue
			}
			rest := strings.TrimPrefix(repoPath, prefix)
			skillName, relPath, ok := strings.Cut(rest, "/")
			if !ok || !isValidSkillName(skillName) || !isSafeRelativeSkillPath(relPath) {
				continue
			}
			if skillMap[skillName] == nil {
				skillMap[skillName] = make(map[string]fetchedSkillFile)
			}
			skillMap[skillName][relPath] = fetchedSkillFile{
				relPath:    relPath,
				content:    entry.content,
				executable: entry.executable,
			}
			if relPath == "SKILL.md" {
				hasSkillMD[skillName] = true
			}
		}
	}

	skills := make([]fetchedSkill, 0, len(hasSkillMD))
	skillNames := sortedKeys(hasSkillMD)
	for _, name := range skillNames {
		fileMap := skillMap[name]
		relPaths := make([]string, 0, len(fileMap))
		for rel := range fileMap {
			relPaths = append(relPaths, rel)
		}
		sort.Strings(relPaths)
		files := make([]fetchedSkillFile, 0, len(relPaths))
		for _, rel := range relPaths {
			files = append(files, fileMap[rel])
		}
		skills = append(skills, fetchedSkill{name: name, files: files})
	}
	if len(skills) == 0 {
		return nil, fmt.Errorf("no skills with SKILL.md found in repository")
	}
	return skills, nil
}

func isValidSkillName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	if strings.ContainsAny(name, "/\\") {
		return false
	}
	return true
}

func isSafeRelativeSkillPath(name string) bool {
	if name == "" || strings.Contains(name, "\\") || path.IsAbs(name) {
		return false
	}
	clean := path.Clean(name)
	if clean != name || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return false
	}
	return !slices.Contains(strings.Split(clean, "/"), "..")
}
