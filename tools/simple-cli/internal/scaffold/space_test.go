package scaffold

import (
	"bytes"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"simple-cli/internal/fsx"
)

func TestCreateSpaceStructure_Success(t *testing.T) {
	written := make(map[string][]byte)

	mockFS := &mockWriteTrackingFS{
		written: written,
		statFn: func(name string) bool {
			// Simulate that app exists but space dir and 10_spaces.scl don't
			if strings.Contains(name, "10_spaces.scl") {
				return false
			}
			return strings.Contains(name, "apps/com.acme.app") && !strings.Contains(name, "spaces/my-space")
		},
	}

	mockTpl := &fsx.MockTemplateFS{
		Files: map[string][]byte{
			"templates/space/package.json":         []byte(`{"name": "{{.SpaceName}}"}`),
			"templates/space/vite.config.ts":       []byte(`// vite config`),
			"templates/space/vitest.config.ts":     []byte(`// vitest config`),
			"templates/space/tsconfig.json":        []byte(`// ts config`),
			"templates/space/index.html":           []byte(`<title>{{.DisplayName}}</title>`),
			"templates/space/src/styles/theme.css": []byte(`/* theme */`),
			"templates/space/src/main.tsx":         []byte(`// main`),
			"templates/space/src/App.tsx":          []byte(`<h1>{{.DisplayNameJSX}}</h1>`),
			"templates/space/tests/App.test.tsx":   []byte(`// test`),
			"templates/space/10_spaces.scl":        []byte("set dev_simple_system.space, {{.SpaceNameScl}} { display_name \"{{.DisplayName}}\" }"),
		},
	}

	cfg := SpaceConfig{
		AppID:       "com.acme.app",
		SpaceName:   "my-space",
		DisplayName: "My Space",
		Description: "A test space",
	}

	err := CreateSpaceStructure(mockFS, mockTpl, "/root", cfg)
	if err != nil {
		t.Fatalf("CreateSpaceStructure failed: %v", err)
	}

	// Verify package.json was written with correct content
	pkgJson := written["/root/apps/com.acme.app/spaces/my-space/package.json"]
	if !strings.Contains(string(pkgJson), `"name": "my-space"`) {
		t.Errorf("package.json missing or incorrect, got: %s", string(pkgJson))
	}

	appTsx := written["/root/apps/com.acme.app/spaces/my-space/src/App.tsx"]
	if !strings.Contains(string(appTsx), `<h1>My Space</h1>`) {
		t.Errorf("App.tsx missing or incorrect, got: %s", string(appTsx))
	}

	// Verify 10_spaces.scl was created
	spacesScl := written["/root/apps/com.acme.app/records/10_spaces.scl"]
	if !strings.Contains(string(spacesScl), "my_space") {
		t.Errorf("10_spaces.scl doesn't contain space name, got: %s", string(spacesScl))
	}
}

func TestEscapeSpaceDisplayNameForJSX(t *testing.T) {
	tests := []struct {
		name        string
		displayName string
		want        string
	}{
		{name: "plain name", displayName: "Service Board", want: "Service Board"},
		{name: "ampersand", displayName: "&", want: "&amp;"},
		{name: "less than", displayName: "<", want: "&lt;"},
		{name: "greater than", displayName: ">", want: "&gt;"},
		{name: "opening brace", displayName: "{", want: "&#123;"},
		{name: "closing brace", displayName: "}", want: "&#125;"},
		{name: "several special characters", displayName: "R&D <Ops> {beta}", want: "R&amp;D &lt;Ops&gt; &#123;beta&#125;"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := escapeSpaceDisplayNameForJSX(tt.displayName); got != tt.want {
				t.Errorf("escapeSpaceDisplayNameForJSX(%q) = %q, want %q", tt.displayName, got, tt.want)
			}
		})
	}
}

func TestCreateSpaceStructureEscapesDisplayNameInAppHeading(t *testing.T) {
	written := make(map[string][]byte)
	mockFS := &mockWriteTrackingFS{
		written: written,
		statFn:  func(name string) bool { return name == "/root/apps/com.acme.app" },
	}
	cfg := SpaceConfig{AppID: "com.acme.app", SpaceName: "ops", DisplayName: "R&D <Ops> {beta}"}
	if err := CreateSpaceStructure(mockFS, TemplatesFS, "/root", cfg); err != nil {
		t.Fatalf("scaffold Space with special display name: %v", err)
	}

	app := string(written["/root/apps/com.acme.app/spaces/ops/src/App.tsx"])
	wantLine := `      <h1 className="text-2xl font-bold mb-4">R&amp;D &lt;Ops&gt; &#123;beta&#125;</h1>`
	if !strings.Contains(app, wantLine) {
		t.Errorf("App.tsx heading does not preserve the display name as JSX text; want line %q", wantLine)
	}
}

func TestSpaceTemplateUsesSharedTheme(t *testing.T) {
	written := make(map[string][]byte)
	mockFS := &mockWriteTrackingFS{
		written: written,
		statFn:  func(name string) bool { return name == "/root/apps/com.acme.app" },
	}
	cfg := SpaceConfig{AppID: "com.acme.app", SpaceName: "my-space", DisplayName: "My Space"}
	if err := CreateSpaceStructure(mockFS, TemplatesFS, "/root", cfg); err != nil {
		t.Fatalf("scaffold Space from embedded templates: %v", err)
	}
	theme := string(written["/root/apps/com.acme.app/spaces/my-space/src/styles/theme.css"])
	for _, required := range []string{
		`@import 'tailwindcss';`,
		`@import '@simpleplatform/ui-kit/theme.css';`,
		"var(--simple-color-canvas)",
		"var(--simple-color-text-primary)",
		"var(--simple-font-family-sans)",
	} {
		if !strings.Contains(theme, required) {
			t.Errorf("scaffolded theme must use shared theme import or token %q", required)
		}
	}
	for _, independentPalette := range []string{":root", ".dark", "@theme", "hsl(", "rgb(", "oklch(", "#"} {
		if strings.Contains(theme, independentPalette) {
			t.Errorf("scaffolded theme must not define an independent palette: %q", independentPalette)
		}
	}
}

// TestSpaceTemplatePinsMatchingVitestVersions keeps the test runner and coverage
// add-on compatible with the workspace toolchain. The vitest 2.1.9 release brought
// its own vite 5.4.21, which a repo with pnpm's trustPolicy: no-downgrade refuses
// to install. The coverage add-on must use the same version as vitest. Version
// 4.1.12 is the newest release that states support for the Node version pinned by
// the workspace template (25.9.0); 5.x leaves Node 25 out, so move to 5.x only
// together with that Node pin.
func TestSpaceTemplatePinsMatchingVitestVersions(t *testing.T) {
	var manifest struct {
		DevDependencies map[string]string `json:"devDependencies"`
	}
	readTemplateJSON(t, "templates/space/package.json", &manifest)
	for _, dependency := range []string{"vitest", "@vitest/coverage-v8"} {
		if got := manifest.DevDependencies[dependency]; got != "4.1.12" {
			t.Errorf("space package.json %s = %q, want 4.1.12", dependency, got)
		}
	}
}

func TestSpaceDesignSkillCopiesEmbeddedResourcesUnchanged(t *testing.T) {
	written := make(map[string][]byte)
	if err := copyAgentDocs(&mockWriteTrackingFS{written: written}, TemplatesFS, "/root"); err != nil {
		t.Fatalf("copy embedded agent documentation: %v", err)
	}
	for _, resource := range []string{
		"SKILL.md",
		"agents/openai.yaml",
		"references/platform.md",
		"references/layouts.md",
		"references/research.md",
		"assets/space-layout.css",
		"assets/workspace.html",
	} {
		t.Run(resource, func(t *testing.T) {
			source := "templates/agent/skills/space-frontend-design/" + resource
			content, err := TemplatesFS.ReadFile(source)
			if err != nil {
				t.Fatalf("read embedded skill resource: %v", err)
			}
			if len(content) == 0 {
				t.Fatal("embedded skill resource must not be empty")
			}
			destination := filepath.Join("/root/.agent/skills/space-frontend-design", resource)
			if !bytes.Equal(written[destination], content) {
				t.Error("workspace scaffold must copy the complete skill resource unchanged")
			}
		})
	}
	buildSkill := string(written["/root/.agent/skills/build-spaces/SKILL.md"])
	if !strings.Contains(buildSkill, "../space-frontend-design/SKILL.md") {
		t.Error("build-spaces must route visual work to the bundled frontend design skill")
	}
}

func TestSpaceTemplatesUseUnifiedSDK(t *testing.T) {
	packageJSON, err := TemplatesFS.ReadFile("templates/space/package.json")
	if err != nil {
		t.Fatalf("read package template: %v", err)
	}
	if !strings.Contains(string(packageJSON), `"@simpleplatform/sdk"`) {
		t.Error("space package template must depend on @simpleplatform/sdk")
	}

	appSource, err := TemplatesFS.ReadFile("templates/space/src/App.tsx")
	if err != nil {
		t.Fatalf("read app template: %v", err)
	}
	content := string(appSource)
	if !strings.Contains(content, "@simpleplatform/sdk/space") {
		t.Error("space app template must use the Space SDK entry point")
	}
	if strings.Contains(content, "GRAPHQL_REQUEST") {
		t.Error("space app template must not copy the GraphQL MessagePort protocol")
	}
	if strings.Contains(content, "getSimple") {
		t.Error("space app template must call connect directly without a local SDK wrapper")
	}
	if strings.Contains(content, "connectSpace") {
		t.Error("space app template must not call removed connectSpace")
	}
	if !strings.Contains(content, "connect({") {
		t.Error("space app template must call connect({ targetOrigin }) directly")
	}
	if !strings.Contains(content, "document.referrer || import.meta.env.VITE_SIMPLE_HOST_ORIGIN") || !strings.Contains(content, "configure a trusted host origin") {
		t.Error("space app template must fall back only to trusted host configuration when the referrer is absent")
	}
	if !strings.Contains(content, `role="alert"`) {
		t.Error("space app template must render connection failures accessibly")
	}

	themeCSS, err := TemplatesFS.ReadFile("templates/space/src/styles/theme.css")
	if err != nil {
		t.Fatalf("read theme template: %v", err)
	}
	if strings.Contains(string(themeCSS), "loadTheme") {
		t.Error("space theme template must not document an unavailable loadTheme API")
	}

	skill, err := TemplatesFS.ReadFile("templates/agent/skills/build-spaces/SKILL.md")
	if err != nil {
		t.Fatalf("read build-spaces skill template: %v", err)
	}
	if strings.Contains(string(skill), "case 'list'") {
		t.Error("build-spaces skill template must not document unsupported list context")
	}
	if strings.Contains(string(skill), "connectSpace") {
		t.Error("build-spaces skill template must not instruct customers to import or call connectSpace")
	}
	if !strings.Contains(string(skill), "connect({") {
		t.Error("build-spaces skill template must document connect({ targetOrigin })")
	}
	if strings.Contains(string(skill), "ONLY be used within the `client-bnv`") || strings.Contains(string(skill), "`client-bnv` repository root") {
		t.Error("build-spaces skill template must describe the configured workspace instead of hard-coding a repository")
	}
	if !strings.Contains(string(skill), "simple.actions.run") || strings.Contains(string(skill), "Actions) cannot be invoked from Spaces") {
		t.Error("build-spaces skill template must document the supported Space action API")
	}
	for _, component := range []string{"ListView", "DataGrid", "Board"} {
		if !strings.Contains(string(skill), component) {
			t.Errorf("build-spaces skill template must document %s", component)
		}
	}
	for _, component := range []string{"ConditionBuilder", "ConditionSummary", "InboxView"} {
		if strings.Contains(string(skill), "<"+component) {
			t.Errorf("build-spaces skill template must not demonstrate unsupported Space API %s", component)
		}
	}

	appTest, err := TemplatesFS.ReadFile("templates/space/tests/App.test.tsx")
	if err != nil {
		t.Fatalf("read app test template: %v", err)
	}
	if strings.Contains(string(appTest), "connectSpace") {
		t.Error("space app test template must not mock deprecated connectSpace")
	}
	if !strings.Contains(string(appTest), "connect:") {
		t.Error("space app test template must mock connect")
	}
}

func TestSpaceTemplatesUseManagedRecordViews(t *testing.T) {
	packageJSON, err := TemplatesFS.ReadFile("templates/space/package.json")
	if err != nil {
		t.Fatalf("read package template: %v", err)
	}
	pkgContent := string(packageJSON)
	if !strings.Contains(pkgContent, `"@simpleplatform/ui-kit"`) {
		t.Error("space package template must depend on @simpleplatform/ui-kit")
	}
	if !strings.Contains(pkgContent, `"@simpleplatform/sdk": "^4.1.0"`) {
		t.Error("space package template must depend on @simpleplatform/sdk ^4.1.0 for the managed UI bridge")
	}
	if !strings.Contains(pkgContent, `"@simpleplatform/ui-kit": "^0.4.0"`) {
		t.Error("space package template must depend on the UI Kit release that provides the current managed tile contract")
	}

	appSource, err := TemplatesFS.ReadFile("templates/space/src/App.tsx")
	if err != nil {
		t.Fatalf("read app template: %v", err)
	}
	content := string(appSource)
	if !strings.Contains(content, "@simpleplatform/ui-kit/react") {
		t.Error("space app template must import from @simpleplatform/ui-kit/react")
	}
	if !strings.Contains(content, "ListView") {
		t.Error("space app template must use ListView")
	}
	if !strings.Contains(content, "TableRecordSource") {
		t.Error("space app template must use the public TableRecordSource type")
	}
	if !strings.Contains(content, "kind: 'table'") || strings.Contains(content, "kind: 'items'") {
		t.Error("space app template must keep its default managed view database-backed")
	}
	if !strings.Contains(content, "ListPreset") {
		t.Error("space app template must use the public ListPreset type")
	}
	if !strings.Contains(content, "presentation: 'standard'") || strings.Contains(content, "presentation: 'row'") {
		t.Error("space app template must use a supported standard tile presentation")
	}
	if strings.Contains(content, "iconId:") {
		t.Error("space app template must derive the preset icon from kind")
	}
	if !strings.Contains(content, `tableId,`) || !strings.Contains(content, "application_tables") {
		t.Error("space app template must resolve a table ID and use it as the managed view source")
	}
	if strings.Contains(content, "simple-record-view") {
		t.Error("space app template must not directly reference or copy simple-record-view protocol element")
	}

	appTest, err := TemplatesFS.ReadFile("templates/space/tests/App.test.tsx")
	if err != nil {
		t.Fatalf("read app test template: %v", err)
	}
	testContent := string(appTest)
	if !strings.Contains(testContent, "@simpleplatform/ui-kit/react") {
		t.Error("space app test template must mock @simpleplatform/ui-kit/react")
	}
	if !strings.Contains(testContent, "managed-list-view") {
		t.Error("space app test template must test ListView rendering")
	}

	skill, err := TemplatesFS.ReadFile("templates/agent/skills/build-spaces/SKILL.md")
	if err != nil {
		t.Fatalf("read build-spaces skill template: %v", err)
	}
	skillContent := string(skill)
	if !strings.Contains(skillContent, "TableRecordSource") || !strings.Contains(skillContent, "kind: 'table'") {
		t.Error("build-spaces skill template must document TableRecordSource")
	}
	if !strings.Contains(skillContent, "lucide:star") {
		t.Error("build-spaces skill template must document provider-qualified tile icons")
	}
	if !strings.Contains(skillContent, "subtitleFieldNames") || !strings.Contains(skillContent, "`message`") {
		t.Error("build-spaces skill template must document the current tile presentation contract")
	}
	if !strings.Contains(skillContent, "authorized database table source") || !strings.Contains(skillContent, "kind: 'table'") {
		t.Error("build-spaces skill template must document the database-backed table source")
	}
	if strings.Contains(skillContent, "ItemsRecordSourceV1") || strings.Contains(skillContent, "kind: 'items'") {
		t.Error("build-spaces skill template must not describe a caller-owned item source")
	}
	if !strings.Contains(skillContent, "No Protocol Code Copying") {
		t.Error("build-spaces skill template must explain not copying protocol code")
	}

	createViewSkill, err := TemplatesFS.ReadFile("templates/agent/skills/create-view/SKILL.md")
	if err != nil {
		t.Fatalf("read create-view skill template: %v", err)
	}
	createViewContent := string(createViewSkill)
	if !strings.Contains(createViewContent, `"presentation": "standard"`) || strings.Contains(createViewContent, `"presentation": "row"`) {
		t.Error("create-view skill must use a supported standard tile presentation")
	}
}

func TestCreateSpaceStructure_AppNotExists(t *testing.T) {
	mockFS := &mockWriteTrackingFS{} // Default: everything returns NotExist

	cfg := SpaceConfig{
		AppID:     "nonexistent",
		SpaceName: "test",
	}

	err := CreateSpaceStructure(mockFS, &fsx.MockTemplateFS{}, "/root", cfg)
	if err == nil {
		t.Error("Expected error for non-existent app")
	}
	if !strings.Contains(err.Error(), "app does not exist") {
		t.Errorf("Expected 'app does not exist' error, got: %v", err)
	}
}

func TestCreateSpaceStructure_SpaceExists(t *testing.T) {
	// Mock SCL check
	origCheck := checkSCLEntityMatchType
	defer func() { checkSCLEntityMatchType = origCheck }()
	checkSCLEntityMatchType = func(path, block, typ, name string) (bool, error) {
		return false, nil // Assume it doesn't exist in SCL, but space dir exists
	}

	mockFS := &mockWriteTrackingFS{
		statFn: func(name string) bool {
			// Both app and space dir exist
			return strings.Contains(name, "apps/com.test")
		},
	}

	cfg := SpaceConfig{
		AppID:     "com.test",
		SpaceName: "existing-space",
	}

	err := CreateSpaceStructure(mockFS, &fsx.MockTemplateFS{}, "/root", cfg)
	if err == nil {
		t.Error("Expected error for existing space")
	}
	if !strings.Contains(err.Error(), "space directory already exists") {
		t.Errorf("Expected 'space directory already exists' error, got: %v", err)
	}
}

func TestCreateSpaceStructure_DuplicateSCL(t *testing.T) {
	// Mock SCL check
	origCheck := checkSCLEntityMatchType
	defer func() { checkSCLEntityMatchType = origCheck }()
	checkSCLEntityMatchType = func(path, block, typ, name string) (bool, error) {
		if name == "duplicate_space" {
			return true, nil
		}
		return false, nil
	}

	// Space directory doesn't exist, but it's present in SCL
	mockFS := &mockWriteTrackingFS{
		statFn: func(name string) bool {
			// App exists, SCL exists, space dir doesn't
			if strings.Contains(name, "10_spaces.scl") {
				return true
			}
			return strings.Contains(name, "apps/com.test") && !strings.Contains(name, "spaces/duplicate-space")
		},
		files: map[string][]byte{
			"/root/apps/com.test/records/10_spaces.scl": []byte("set dev_simple_system.space, duplicate_space {"),
		},
	}

	cfg := SpaceConfig{
		AppID:     "com.test",
		SpaceName: "duplicate-space",
	}

	err := CreateSpaceStructure(mockFS, &fsx.MockTemplateFS{}, "/root", cfg)
	if err == nil {
		t.Error("Expected error for duplicate space in SCL")
	}
	if !strings.Contains(err.Error(), "space already exists in records") {
		t.Errorf("Expected 'space already exists in records' error, got: %v", err)
	}
}

func TestCreateSpaceStructure_MkdirError(t *testing.T) {
	mockFS := &mockWriteTrackingFS{
		statFn: func(name string) bool {
			return name == "/root/apps/com.test"
		},
		mkdirErr: errors.New("permission denied"),
	}

	cfg := SpaceConfig{
		AppID:     "com.test",
		SpaceName: "my-space",
	}

	err := CreateSpaceStructure(mockFS, &fsx.MockTemplateFS{}, "/root", cfg)
	if err == nil {
		t.Error("Expected mkdir error")
	}
	if !strings.Contains(err.Error(), "failed to create directory") {
		t.Errorf("Expected 'failed to create directory' error, got: %v", err)
	}
}

func TestAppendSpaceRecord_NewFile(t *testing.T) {
	written := make(map[string][]byte)

	mockFS := &mockWriteTrackingFS{
		written: written,
		statFn:  func(name string) bool { return false }, // File doesn't exist
	}

	mockTpl := &fsx.MockTemplateFS{
		Files: map[string][]byte{
			"templates/space/10_spaces.scl": []byte("set space, {{.SpaceName}}"),
		},
	}

	data := map[string]string{"SpaceName": "test-space"}
	err := appendSpaceRecord(mockFS, mockTpl, "/path/10_spaces.scl", data)
	if err != nil {
		t.Fatalf("appendSpaceRecord failed: %v", err)
	}

	content := written["/path/10_spaces.scl"]
	if !strings.Contains(string(content), "test-space") {
		t.Errorf("Expected space name in output, got: %s", string(content))
	}
}

func TestAppendSpaceRecord_AppendToExisting(t *testing.T) {
	written := make(map[string][]byte)

	mockFS := &mockWriteTrackingFS{
		written: written,
		statFn:  func(name string) bool { return true }, // File exists
		files: map[string][]byte{
			"/path/10_spaces.scl": []byte("# existing content"),
		},
	}

	mockTpl := &fsx.MockTemplateFS{
		Files: map[string][]byte{
			"templates/space/10_spaces.scl": []byte("set space, {{.SpaceName}}"),
		},
	}

	data := map[string]string{"SpaceName": "new-space"}
	err := appendSpaceRecord(mockFS, mockTpl, "/path/10_spaces.scl", data)
	if err != nil {
		t.Fatalf("appendSpaceRecord failed: %v", err)
	}

	content := written["/path/10_spaces.scl"]
	if !strings.Contains(string(content), "# existing content") {
		t.Errorf("Expected existing content preserved, got: %s", string(content))
	}
	if !strings.Contains(string(content), "new-space") {
		t.Errorf("Expected new space added, got: %s", string(content))
	}
}

func TestAppendSpaceRecord_MissingTemplate(t *testing.T) {
	mockFS := &mockWriteTrackingFS{
		statFn: func(name string) bool { return false },
	}

	mockTpl := &fsx.MockTemplateFS{
		ReadFileErr: errors.New("template not found"),
	}

	data := map[string]string{"SpaceName": "test"}
	err := appendSpaceRecord(mockFS, mockTpl, "/path/10_spaces.scl", data)
	if err == nil {
		t.Fatal("Expected error for missing template")
	}
	if !strings.Contains(err.Error(), "failed to read space template") {
		t.Errorf("Expected 'failed to read space template' error, got: %v", err)
	}
}

func TestAppendSpaceRecord_BadTemplate(t *testing.T) {
	mockFS := &mockWriteTrackingFS{
		statFn: func(name string) bool { return false },
	}

	// Invalid Go template syntax
	mockTpl := &fsx.MockTemplateFS{
		Files: map[string][]byte{
			"templates/space/10_spaces.scl": []byte("{{.Invalid"),
		},
	}

	data := map[string]string{"SpaceName": "test"}
	err := appendSpaceRecord(mockFS, mockTpl, "/path/10_spaces.scl", data)
	if err == nil {
		t.Fatal("Expected error for bad template")
	}
	if !strings.Contains(err.Error(), "failed to parse space template") {
		t.Errorf("Expected 'failed to parse space template' error, got: %v", err)
	}
}

func TestAppendSpaceRecord_ReadFileError(t *testing.T) {
	mockFS := &mockWriteTrackingFS{
		statFn:  func(name string) bool { return true }, // File "exists"
		readErr: errors.New("disk read error"),
	}

	mockTpl := &fsx.MockTemplateFS{
		Files: map[string][]byte{
			"templates/space/10_spaces.scl": []byte("set space, {{.SpaceName}}"),
		},
	}

	data := map[string]string{"SpaceName": "test"}
	err := appendSpaceRecord(mockFS, mockTpl, "/path/10_spaces.scl", data)
	if err == nil {
		t.Fatal("Expected error for ReadFile failure")
	}
	if !strings.Contains(err.Error(), "failed to read existing") {
		t.Errorf("Expected 'failed to read existing' error, got: %v", err)
	}
}

func TestAppendSpaceRecord_WriteFileError(t *testing.T) {
	mockFS := &mockWriteTrackingFS{
		statFn:   func(name string) bool { return false },
		writeErr: errors.New("disk write error"),
	}

	mockTpl := &fsx.MockTemplateFS{
		Files: map[string][]byte{
			"templates/space/10_spaces.scl": []byte("set space, {{.SpaceName}}"),
		},
	}

	data := map[string]string{"SpaceName": "test"}
	err := appendSpaceRecord(mockFS, mockTpl, "/path/10_spaces.scl", data)
	if err == nil {
		t.Fatal("Expected error for WriteFile failure")
	}
	if !strings.Contains(err.Error(), "failed to write") {
		t.Errorf("Expected 'failed to write' error, got: %v", err)
	}
}

func TestCreateSpaceStructure_RecordsDirError(t *testing.T) {
	mockFS := &mockWriteTrackingFS{
		statFn: func(name string) bool {
			// App exists, SCL does not, space dir does not
			if strings.Contains(name, "10_spaces.scl") {
				return false
			}
			return strings.Contains(name, "apps/com.test") && !strings.Contains(name, "spaces/my-space")
		},
		mkdirFn: func(path string) error {
			if strings.Contains(path, "records") {
				return errors.New("permission denied on records")
			}
			return nil
		},
	}

	mockTpl := &fsx.MockTemplateFS{
		Files: map[string][]byte{
			"templates/space/package.json":         []byte(`{}`),
			"templates/space/vite.config.ts":       []byte(`// vite`),
			"templates/space/vitest.config.ts":     []byte(`// vitest`),
			"templates/space/tsconfig.json":        []byte(`{}`),
			"templates/space/index.html":           []byte(`<html>`),
			"templates/space/src/styles/theme.css": []byte(`/* theme */`),
			"templates/space/src/main.tsx":         []byte(`// main`),
			"templates/space/src/App.tsx":          []byte(`// app`),
			"templates/space/tests/App.test.tsx":   []byte(`// test`),
			"templates/space/10_spaces.scl":        []byte("set dev_simple_system.space, {{.SpaceNameScl}} {}"),
		},
	}

	cfg := SpaceConfig{
		AppID:       "com.test",
		SpaceName:   "my-space",
		DisplayName: "My Space",
	}

	err := CreateSpaceStructure(mockFS, mockTpl, "/root", cfg)
	if err == nil {
		t.Fatal("Expected error when records dir mkdir fails")
	}
	if !strings.Contains(err.Error(), "failed to create records directory") {
		t.Errorf("Expected 'failed to create records directory' error, got: %v", err)
	}
}

// TestSpaceTemplateUsesReact19 keeps a new Space on the React its shadcn
// components are written for. Those components take `ref` as a plain prop,
// which React 18 drops without a warning, so a Radix popover, tooltip or menu
// opened from one has no element to place itself against and never appears.
func TestSpaceTemplateUsesReact19(t *testing.T) {
	var manifest struct {
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	readTemplateJSON(t, "templates/space/package.json", &manifest)

	tests := []struct {
		name string
		got  string
		want string
	}{
		{"react", manifest.Dependencies["react"], "^19.2.5"},
		{"react-dom", manifest.Dependencies["react-dom"], "^19.2.5"},
		{"@types/react", manifest.DevDependencies["@types/react"], "19.2.14"},
		{"@types/react-dom", manifest.DevDependencies["@types/react-dom"], "19.2.3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Errorf("space package.json %s = %q, want %q", tt.name, tt.got, tt.want)
			}
		})
	}
}

// TestScaffoldedSpaceTypeChecksTheCodeItRuns keeps a new Space's own type check
// passing on what a Space's code uses: Vite's `import.meta.env`, and the ES2021
// and ES2022 built-ins (`replaceAll`, `at`, `Object.hasOwn`, `Intl.Segmenter`)
// that every browser a Space runs in provides.
func TestScaffoldedSpaceTypeChecksTheCodeItRuns(t *testing.T) {
	written := make(map[string][]byte)
	mockFS := &mockWriteTrackingFS{
		written: written,
		statFn:  func(name string) bool { return name == "/root/apps/com.acme.app" },
	}
	cfg := SpaceConfig{AppID: "com.acme.app", SpaceName: "my-space", DisplayName: "My Space"}
	if err := CreateSpaceStructure(mockFS, TemplatesFS, "/root", cfg); err != nil {
		t.Fatalf("scaffold Space from embedded templates: %v", err)
	}
	space := "/root/apps/com.acme.app/spaces/my-space/"

	tsconfig := string(written[space+"tsconfig.json"])
	lib := regexp.MustCompile(`"lib":\s*\[([^\]]*)\]`).FindStringSubmatch(tsconfig)
	if lib == nil || !strings.Contains(lib[1], `"ES2022"`) {
		t.Errorf("scaffolded tsconfig.json must name the ES2022 library, got %q", tsconfig)
	}

	include := regexp.MustCompile(`"include":\s*\[([^\]]*)\]`).FindStringSubmatch(tsconfig)
	if include == nil || !strings.Contains(include[1], `"src"`) {
		t.Errorf("scaffolded tsconfig.json must include src, where vite-env.d.ts lives, got %q", tsconfig)
	}

	viteEnv := string(written[space+"src/vite-env.d.ts"])
	if !strings.Contains(viteEnv, `/// <reference types="vite/client" />`) {
		t.Errorf("scaffolded Space must declare Vite's client types in src/vite-env.d.ts, got %q", viteEnv)
	}
}
