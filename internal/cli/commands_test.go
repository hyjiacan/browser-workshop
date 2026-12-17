package cli

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/bws/bws/internal/instance"
	"github.com/bws/bws/internal/source"
	"github.com/bws/bws/internal/version"
)

// Mock providers for testing

type mockConfig struct {
	defaultBrowser string
	defaultVersion string
	defaultChannel string
	logLevel       string
	dataDir        string
	configPath     string
	aliases        map[string]string
	repoPath       string
	setRepoPathErr error
	remoteSource   string
}

func (m *mockConfig) DefaultBrowser() string { return m.defaultBrowser }
func (m *mockConfig) SetDefaultBrowser(browser string) error {
	m.defaultBrowser = browser
	return nil
}
func (m *mockConfig) DefaultVersion() string { return m.defaultVersion }
func (m *mockConfig) SetDefaultVersion(version string) error {
	m.defaultVersion = version
	return nil
}
func (m *mockConfig) DefaultChannel() string {
	if m.defaultChannel == "" {
		return "stable"
	}
	return m.defaultChannel
}
func (m *mockConfig) SetDefaultChannel(channel string) error {
	m.defaultChannel = channel
	return nil
}
func (m *mockConfig) GetLogLevel() string {
	if m.logLevel == "" {
		return "info"
	}
	return m.logLevel
}
func (m *mockConfig) SetLogLevel(level string) error {
	m.logLevel = level
	return nil
}
func (m *mockConfig) GetDataDir() string {
	if m.dataDir == "" {
		return "/tmp/bm-data"
	}
	return m.dataDir
}
func (m *mockConfig) SetDataDir(path string) error {
	m.dataDir = path
	return nil
}
func (m *mockConfig) ConfigPath() string {
	if m.configPath == "" {
		return "/tmp/bm-data/bws-client.ini"
	}
	return m.configPath
}
func (m *mockConfig) GetRemoteSource() string {
	return m.remoteSource
}
func (m *mockConfig) SetRemoteSource(url string) error {
	m.remoteSource = url
	return nil
}
func (m *mockConfig) ClearRemoteSource() error {
	return nil
}
func (m *mockConfig) GetRemoteSourceToken() string            { return "" }
func (m *mockConfig) SetRemoteSourceToken(token string) error { return nil }
func (m *mockConfig) IsServeSourceEnabled() bool              { return true }
func (m *mockConfig) SetServeSourceEnabled(v bool) error      { return nil }
func (m *mockConfig) IsFirefoxFTPEnabled() bool               { return true }
func (m *mockConfig) SetFirefoxFTPEnabled(v bool) error       { return nil }
func (m *mockConfig) GetDiskSpaceThresholdGB() int            { return 5 }
func (m *mockConfig) SetDiskSpaceThresholdGB(v int) error     { return nil }
func (m *mockConfig) GetProxy() string                        { return "" }
func (m *mockConfig) SetProxy(proxy string) error             { return nil }
func (m *mockConfig) GetAlias(name string) (string, bool) {
	v, ok := m.aliases[name]
	return v, ok
}
func (m *mockConfig) AddAlias(name, target string) error {
	if m.aliases == nil {
		m.aliases = make(map[string]string)
	}
	m.aliases[name] = target
	return nil
}
func (m *mockConfig) RemoveAlias(name string) error {
	delete(m.aliases, name)
	return nil
}
func (m *mockConfig) ListAliases() map[string]string {
	return m.aliases
}
func (m *mockConfig) GetRepoPath() string { return m.repoPath }
func (m *mockConfig) SetRepoPath(path string) error {
	if m.setRepoPathErr != nil {
		return m.setRepoPathErr
	}
	m.repoPath = path
	return nil
}
func (m *mockConfig) GetLanguage() string           { return "zh" }
func (m *mockConfig) SetLanguage(lang string) error { return nil }

type mockBrowsers struct {
	list []BrowserDescriptor
}

func (m *mockBrowsers) Get(name string) BrowserDescriptor {
	for _, b := range m.list {
		if b.Name == name {
			return b
		}
	}
	return BrowserDescriptor{}
}
func (m *mockBrowsers) List() []BrowserDescriptor { return m.list }
func (m *mockBrowsers) Has(name string) bool {
	for _, b := range m.list {
		if b.Name == name {
			return true
		}
	}
	return false
}
func (m *mockBrowsers) ResolveName(name string) (string, bool) {
	for _, b := range m.list {
		if b.Name == name {
			return b.Name, true
		}
	}
	return name, false
}

type mockInstall struct {
	records map[string]map[string]*version.InstallRecord // browser -> version -> record
	system  map[string]map[string]version.Version        // system browsers
}

func newMockInstall() *mockInstall {
	return &mockInstall{
		records: make(map[string]map[string]*version.InstallRecord),
		system:  make(map[string]map[string]version.Version),
	}
}

func (m *mockInstall) add(browser, ver string, size int64) {
	if m.records[browser] == nil {
		m.records[browser] = make(map[string]*version.InstallRecord)
	}
	m.records[browser][ver] = &version.InstallRecord{
		Browser: browser,
		Version: ver,
		Size:    size,
		Source:  "test",
	}
}

func (m *mockInstall) addSystem(browser, ver, channel string) {
	if m.system[browser] == nil {
		m.system[browser] = make(map[string]version.Version)
	}
	m.system[browser][ver] = version.Version{
		Browser:  browser,
		Version:  ver,
		Channel:  channel,
		IsSystem: true,
		Source:   "system",
	}
}

func (m *mockInstall) HasSystem() bool {
	return len(m.system) > 0
}

func (m *mockInstall) ListWithSystem() (version.List, error) {
	var result version.List
	for _, b := range m.records {
		for _, r := range b {
			result = append(result, r.ToVersion())
		}
	}
	for _, b := range m.system {
		for _, v := range b {
			result = append(result, v)
		}
	}
	return result, nil
}

func (m *mockInstall) ListWithSystemByBrowser(browser string) (version.List, error) {
	var result version.List
	if b, ok := m.records[browser]; ok {
		for _, r := range b {
			result = append(result, r.ToVersion())
		}
	}
	if b, ok := m.system[browser]; ok {
		for _, v := range b {
			result = append(result, v)
		}
	}
	return result, nil
}

func (m *mockInstall) IsSystemVersion(browser, ver string) bool {
	b, ok := m.system[browser]
	if !ok {
		return false
	}
	_, ok = b[ver]
	return ok
}

func (m *mockInstall) ResolveInstalledVersion(browser, ver string) (string, error) {
	all, _ := m.ListWithSystemByBrowser(browser)

	// Handle "system" special version
	if ver == "system" {
		for _, v := range all {
			if v.IsSystem {
				return v.Version, nil
			}
		}
		return "", fmt.Errorf("未找到 %s 的系统浏览器", browser)
	}

	// Handle "latest"
	if ver == "latest" {
		for _, v := range all {
			return v.Version, nil
		}
		return "", fmt.Errorf("%s 没有已安装的版本", browser)
	}

	// exact match
	for _, v := range all {
		if v.Version == ver {
			return ver, nil
		}
	}
	// prefix match
	prefix := ver + "."
	for _, v := range all {
		if v.Version == ver || strings.HasPrefix(v.Version, prefix) {
			return v.Version, nil
		}
	}
	return "", fmt.Errorf("%s@%s 未安装", browser, ver)
}

func (m *mockInstall) IsInstalled(browser, ver string) bool {
	b, ok := m.records[browser]
	if !ok {
		return false
	}
	_, ok = b[ver]
	return ok
}

func (m *mockInstall) ExecutablePath(browser, ver string) (string, bool) {
	if m.IsInstalled(browser, ver) || m.IsSystemVersion(browser, ver) {
		return "/fake/versions/" + browser + "/" + ver + "/" + browser, true
	}
	return "", false
}

func (m *mockInstall) ListInstalled() (version.List, error) {
	var result version.List
	for _, b := range m.records {
		for _, r := range b {
			result = append(result, r.ToVersion())
		}
	}
	return result, nil
}

func (m *mockInstall) ListInstalledByBrowser(browser string) (version.List, error) {
	b, ok := m.records[browser]
	if !ok {
		return nil, nil
	}
	var result version.List
	for _, r := range b {
		result = append(result, r.ToVersion())
	}
	return result, nil
}

func (m *mockInstall) GetRecord(browser, ver string) (*version.InstallRecord, error) {
	if b, ok := m.records[browser]; ok {
		if r, ok := b[ver]; ok {
			return r, nil
		}
	}
	return nil, fmt.Errorf("not found")
}

func (m *mockInstall) Uninstall(browser, ver string) error {
	if b, ok := m.records[browser]; ok {
		delete(b, ver)
	}
	return nil
}

func (m *mockInstall) InstallFromDir(browser, ver, sourceDir string) (*version.InstallRecord, error) {
	rec := &version.InstallRecord{
		Browser: browser,
		Version: ver,
		Size:    1024 * 1024,
		Source:  "test",
	}
	if m.records == nil {
		m.records = make(map[string]map[string]*version.InstallRecord)
	}
	if m.records[browser] == nil {
		m.records[browser] = make(map[string]*version.InstallRecord)
	}
	m.records[browser][ver] = rec
	return rec, nil
}

func (m *mockInstall) InstallFromFile(browser, ver, filePath string) (*version.InstallRecord, error) {
	return m.InstallFromDir(browser, ver, "")
}

func (m *mockInstall) ImportFromDir(dir string, force bool, onProgress func(current int, total int, message string)) (*ImportSummary, error) {
	// Simple mock: just return empty summary
	return &ImportSummary{
		Total:   0,
		Success: 0,
	}, nil
}

type mockLaunch struct {
	lastOpts   LaunchOptions
	startCalls int
	startErr   error
	profileDir string // overrides the default profile dir returned by Start
}

func (m *mockLaunch) Run(opts LaunchOptions) error {
	m.lastOpts = opts
	return nil
}

func (m *mockLaunch) PreviewCommand(opts LaunchOptions) (string, []string, error) {
	return "/fake/path/browser", []string{"--arg", "value"}, nil
}

func (m *mockLaunch) Start(opts LaunchOptions) (*LaunchResult, error) {
	m.lastOpts = opts
	m.startCalls++
	if m.startErr != nil {
		return nil, m.startErr
	}
	profileDir := "/fake/profile/" + opts.Browser + "/" + opts.Version
	if m.profileDir != "" {
		profileDir = m.profileDir
	}
	return &LaunchResult{
		PID:        4242,
		Binary:     "/fake/versions/" + opts.Browser + "/" + opts.Version + "/" + opts.Browser,
		ProfileDir: profileDir,
		Proc:       &mockProc{},
	}, nil
}

// mockProc is a no-op LaunchedProcess handle for tests.
type mockProc struct {
	killed bool
}

func (p *mockProc) Wait() error { return nil }
func (p *mockProc) Kill() error { p.killed = true; return nil }

// mockInstance is an in-memory InstanceProvider for command tests.
type mockInstance struct {
	instances     []instance.Instance
	addErr        error
	stopErr       error
	alreadyExited bool
	stopped       []string
}

func (m *mockInstance) List() ([]instance.Instance, error) { return m.instances, nil }

func (m *mockInstance) Get(name string) (*instance.Instance, error) {
	for i := range m.instances {
		if m.instances[i].Name == name {
			return &m.instances[i], nil
		}
	}
	return nil, fmt.Errorf("实例不存在: %s", name)
}

func (m *mockInstance) Add(inst instance.Instance) error {
	if m.addErr != nil {
		return m.addErr
	}
	m.instances = append(m.instances, inst)
	return nil
}

func (m *mockInstance) Stop(name string) (*instance.Instance, bool, error) {
	if m.stopErr != nil {
		return nil, false, m.stopErr
	}
	for i := range m.instances {
		if m.instances[i].Name == name {
			inst := m.instances[i]
			m.instances = append(m.instances[:i], m.instances[i+1:]...)
			m.stopped = append(m.stopped, name)
			return &inst, m.alreadyExited, nil
		}
	}
	return nil, false, fmt.Errorf("实例不存在: %s", name)
}

func setupTestApp(t *testing.T) (*App, *bytes.Buffer, *mockInstall, *mockLaunch) {
	t.Helper()
	var buf bytes.Buffer

	inst := newMockInstall()
	inst.add("chrome", "120.0.6099.109", 842000000)
	inst.add("chrome", "121.0.6167.85", 861000000)
	inst.add("firefox", "121.0", 67000000)

	launcher := &mockLaunch{}

	cfg := &mockConfig{
		defaultBrowser: "chrome",
		aliases:        map[string]string{"stable": "chrome@120.0.6099.109"},
	}

	ctx := &Context{
		Stdout: &buf,
		Stderr: &buf,
		Cfg: &Settings{
			Aliases:  cfg,
			Repo:     cfg,
			Defaults: cfg,
			Data:     cfg,
			Proxy:    cfg,
			Source:   cfg,
			Disk:     cfg,
			Log:      cfg,
			Language: cfg,
		},
		Browsers: &mockBrowsers{
			list: []BrowserDescriptor{
				{Name: "chrome", DisplayName: "Google Chrome"},
				{Name: "firefox", DisplayName: "Mozilla Firefox"},
			},
		},
		Install: inst,
		Launch:  launcher,
	}

	app := NewApp("bws", "0.1.0", ctx)
	RegisterCommands(app)

	return app, &buf, inst, launcher
}

func TestLsCommand(t *testing.T) {
	app, buf, _, _ := setupTestApp(t)

	t.Run("list all", func(t *testing.T) {
		buf.Reset()
		err := app.Execute([]string{"ls"})
		if err != nil {
			t.Fatalf("error = %v", err)
		}
		output := buf.String()
		if len(output) == 0 {
			t.Error("no output")
		}
		if !bytes.Contains(buf.Bytes(), []byte("Google Chrome")) {
			t.Errorf("output missing Chrome: %s", output)
		}
		if !bytes.Contains(buf.Bytes(), []byte("Mozilla Firefox")) {
			t.Errorf("output missing Firefox: %s", output)
		}
		if !bytes.Contains(buf.Bytes(), []byte("120.0.6099.109")) {
			t.Errorf("output missing version 120: %s", output)
		}
	})

	t.Run("list by browser", func(t *testing.T) {
		buf.Reset()
		err := app.Execute([]string{"ls", "chrome"})
		if err != nil {
			t.Fatalf("error = %v", err)
		}
		output := buf.String()
		if !bytes.Contains(buf.Bytes(), []byte("120.0.6099.109")) {
			t.Errorf("output missing chrome version: %s", output)
		}
	})

	t.Run("list with alias", func(t *testing.T) {
		buf.Reset()
		err := app.Execute([]string{"list"})
		if err != nil {
			t.Fatalf("error = %v", err)
		}
		if buf.Len() == 0 {
			t.Error("no output for 'list' alias")
		}
	})
}

func TestRunCommand(t *testing.T) {
	app, buf, _, launcher := setupTestApp(t)

	t.Run("run basic", func(t *testing.T) {
		buf.Reset()
		err := app.Execute([]string{"run", "chrome@120.0.6099.109"})
		if err != nil {
			t.Fatalf("error = %v", err)
		}
		if launcher.lastOpts.Browser != "chrome" {
			t.Errorf("browser = %q", launcher.lastOpts.Browser)
		}
		if launcher.lastOpts.Version != "120.0.6099.109" {
			t.Errorf("version = %q", launcher.lastOpts.Version)
		}
	})

	t.Run("run with flags", func(t *testing.T) {
		buf.Reset()
		err := app.Execute([]string{"run", "chrome@120.0.6099.109", "--headless", "--incognito"})
		if err != nil {
			t.Fatalf("error = %v", err)
		}
		if !launcher.lastOpts.Headless {
			t.Error("headless should be true")
		}
		if !launcher.lastOpts.Incognito {
			t.Error("incognito should be true")
		}
	})

	t.Run("run with URLs", func(t *testing.T) {
		buf.Reset()
		err := app.Execute([]string{"run", "chrome@120.0.6099.109", "https://example.com"})
		if err != nil {
			t.Fatalf("error = %v", err)
		}
		if len(launcher.lastOpts.URLs) != 1 || launcher.lastOpts.URLs[0] != "https://example.com" {
			t.Errorf("URLs = %v", launcher.lastOpts.URLs)
		}
	})

	t.Run("run dry-run", func(t *testing.T) {
		buf.Reset()
		err := app.Execute([]string{"run", "chrome@120.0.6099.109", "--dry-run"})
		if err != nil {
			t.Fatalf("error = %v", err)
		}
		if !bytes.Contains(buf.Bytes(), []byte("将要执行:")) {
			t.Errorf("dry-run output: %s", buf.String())
		}
	})

	t.Run("run with extra args after --", func(t *testing.T) {
		buf.Reset()
		err := app.Execute([]string{"run", "chrome@120.0.6099.109", "--", "--custom-flag"})
		if err != nil {
			t.Fatalf("error = %v", err)
		}
		if len(launcher.lastOpts.ExtraArgs) != 1 || launcher.lastOpts.ExtraArgs[0] != "--custom-flag" {
			t.Errorf("ExtraArgs = %v", launcher.lastOpts.ExtraArgs)
		}
	})

	t.Run("run no version specified", func(t *testing.T) {
		buf.Reset()
		err := app.Execute([]string{"run"})
		if err == nil {
			t.Error("should error with no version specified")
		}
	})
}

func TestUninstallCommand(t *testing.T) {
	app, buf, inst, _ := setupTestApp(t)

	t.Run("uninstall existing", func(t *testing.T) {
		buf.Reset()
		err := app.Execute([]string{"uninstall", "chrome@120.0.6099.109"})
		if err != nil {
			t.Fatalf("error = %v", err)
		}
		if inst.IsInstalled("chrome", "120.0.6099.109") {
			t.Error("version should be uninstalled")
		}
		if !bytes.Contains(buf.Bytes(), []byte("已卸载")) {
			t.Errorf("output: %s", buf.String())
		}
	})

	t.Run("uninstall not installed", func(t *testing.T) {
		buf.Reset()
		err := app.Execute([]string{"uninstall", "chrome@999.0.0.0"})
		if err != nil {
			t.Fatalf("error = %v", err)
		}
		if !bytes.Contains(buf.Bytes(), []byte("未安装")) {
			t.Errorf("output: %s", buf.String())
		}
	})
}

func TestAliasCommand(t *testing.T) {
	app, buf, _, _ := setupTestApp(t)

	t.Run("list aliases", func(t *testing.T) {
		buf.Reset()
		err := app.Execute([]string{"alias", "list"})
		if err != nil {
			t.Fatalf("error = %v", err)
		}
		if !bytes.Contains(buf.Bytes(), []byte("stable")) {
			t.Errorf("output missing alias: %s", buf.String())
		}
	})

	t.Run("add alias", func(t *testing.T) {
		buf.Reset()
		err := app.Execute([]string{"alias", "add", "my-chrome", "chrome@120"})
		if err != nil {
			t.Fatalf("error = %v", err)
		}
		if !bytes.Contains(buf.Bytes(), []byte("别名已添加:")) {
			t.Errorf("output: %s", buf.String())
		}
	})

	t.Run("remove alias", func(t *testing.T) {
		buf.Reset()
		err := app.Execute([]string{"alias", "remove", "stable"})
		if err != nil {
			t.Fatalf("error = %v", err)
		}
		if !bytes.Contains(buf.Bytes(), []byte("别名已删除:")) {
			t.Errorf("output: %s", buf.String())
		}
	})
}

func TestUseCommand(t *testing.T) {
	app, buf, _, _ := setupTestApp(t)

	buf.Reset()
	err := app.Execute([]string{"use", "chrome@120.0.6099.109"})
	if err != nil {
		t.Fatalf("error = %v", err)
	}
	if !bytes.Contains(buf.Bytes(), []byte("当前使用")) {
		t.Errorf("output: %s", buf.String())
	}
}

func TestParseBrowserVersion(t *testing.T) {
	tests := []struct {
		input           string
		defaultBrowser  string
		expectedBrowser string
		expectedVersion string
		expectedAlias   bool
	}{
		{"chrome@120.0.6099.109", "chrome", "chrome", "120.0.6099.109", false},
		{"firefox@beta", "chrome", "firefox", "beta", true},
		{"120", "chrome", "chrome", "120", false},
		{"v121.0", "chrome", "chrome", "v121.0", false},
		{"firefox", "chrome", "firefox", "latest", true},
		{"", "chrome", "chrome", "latest", true},
		{"latest", "chrome", "chrome", "latest", true},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			result := parseBrowserVersion(tt.input, tt.defaultBrowser)
			if result.Browser != tt.expectedBrowser {
				t.Errorf("Browser = %q, want %q", result.Browser, tt.expectedBrowser)
			}
			if result.Version != tt.expectedVersion {
				t.Errorf("Version = %q, want %q", result.Version, tt.expectedVersion)
			}
			if result.IsAlias != tt.expectedAlias {
				t.Errorf("IsAlias = %v, want %v", result.IsAlias, tt.expectedAlias)
			}
		})
	}
}

func TestCompareVersions(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"120.0.6099.109", "120.0.6099.109", 0},
		{"121.0.6167.85", "120.0.6099.109", 1},
		{"120.0.6099.109", "121.0.6167.85", -1},
		{"120.0", "120.0.0.0", 0},
	}

	for _, tt := range tests {
		t.Run(tt.a+"_vs_"+tt.b, func(t *testing.T) {
			result := version.Compare(tt.a, tt.b)
			if result != tt.want {
				t.Errorf("version.Compare(%q, %q) = %d, want %d", tt.a, tt.b, result, tt.want)
			}
		})
	}
}

func TestRepoCommand(t *testing.T) {
	app, buf, _, _ := setupTestApp(t)

	t.Run("repo path - no path set", func(t *testing.T) {
		buf.Reset()
		err := app.Execute([]string{"repo", "path"})
		if err != nil {
			t.Fatalf("error = %v", err)
		}
		if !bytes.Contains(buf.Bytes(), []byte("未配置仓库路径")) {
			t.Errorf("expected '未配置仓库路径', got: %s", buf.String())
		}
	})

	t.Run("repo (default shows path)", func(t *testing.T) {
		buf.Reset()
		err := app.Execute([]string{"repo"})
		if err != nil {
			t.Fatalf("error = %v", err)
		}
		if !bytes.Contains(buf.Bytes(), []byte("未配置仓库路径")) {
			t.Errorf("expected '未配置仓库路径', got: %s", buf.String())
		}
	})

	t.Run("repo set", func(t *testing.T) {
		buf.Reset()
		err := app.Execute([]string{"repo", "set", "/tmp/browsers"})
		if err != nil {
			t.Fatalf("error = %v", err)
		}
		if !bytes.Contains(buf.Bytes(), []byte("仓库路径已设置为")) {
			t.Errorf("expected '仓库路径已设置为', got: %s", buf.String())
		}
		// Verify path was set
		cfg := app.Context.Cfg.Repo.(*mockConfig)
		if cfg.repoPath != "/tmp/browsers" {
			t.Errorf("repoPath = %q, want '/tmp/browsers'", cfg.repoPath)
		}
	})

	t.Run("repo set - no path", func(t *testing.T) {
		buf.Reset()
		err := app.Execute([]string{"repo", "set"})
		if err == nil {
			t.Error("expected error when no path provided")
		}
	})

	t.Run("repo path - with path set", func(t *testing.T) {
		// Set a path first
		cfg := app.Context.Cfg.Repo.(*mockConfig)
		cfg.repoPath = "/tmp/test-repo"

		buf.Reset()
		err := app.Execute([]string{"repo", "path"})
		if err != nil {
			t.Fatalf("error = %v", err)
		}
		if !bytes.Contains(buf.Bytes(), []byte("/tmp/test-repo")) {
			t.Errorf("expected path in output, got: %s", buf.String())
		}
	})

	t.Run("repo scan - no repo provider", func(t *testing.T) {
		cfg := app.Context.Cfg.Repo.(*mockConfig)
		cfg.repoPath = "/tmp/test-repo"

		buf.Reset()
		err := app.Execute([]string{"repo", "scan"})
		if err == nil {
			t.Error("expected error when repo provider not available")
		}
	})

	t.Run("repo import - no repo provider", func(t *testing.T) {
		cfg := app.Context.Cfg.Repo.(*mockConfig)
		cfg.repoPath = "/tmp/test-repo"

		buf.Reset()
		err := app.Execute([]string{"repo", "import"})
		if err == nil {
			t.Error("expected error when repo provider not available")
		}
	})
}

// --- System browser CLI tests ---

func setupTestAppWithSystem(t *testing.T) (*App, *bytes.Buffer, *mockInstall, *mockLaunch) {
	t.Helper()
	app, buf, inst, launcher := setupTestApp(t)
	inst.addSystem("chrome", "125.0.6422.112", "stable")
	inst.addSystem("edge", "125.0.2535.67", "stable")
	return app, buf, inst, launcher
}

func TestLsCommand_WithSystem(t *testing.T) {
	app, buf, _, _ := setupTestAppWithSystem(t)

	t.Run("list includes system browsers", func(t *testing.T) {
		buf.Reset()
		err := app.Execute([]string{"ls"})
		if err != nil {
			t.Fatalf("error = %v", err)
		}
		output := buf.String()
		if !bytes.Contains(buf.Bytes(), []byte("[系统]")) {
			t.Errorf("output should contain '[系统]' tag: %s", output)
		}
		if !bytes.Contains(buf.Bytes(), []byte("125.0.6422.112")) {
			t.Errorf("output missing system chrome version: %s", output)
		}
	})

	t.Run("list by browser with system", func(t *testing.T) {
		buf.Reset()
		err := app.Execute([]string{"ls", "chrome"})
		if err != nil {
			t.Fatalf("error = %v", err)
		}
		output := buf.String()
		// Should have both local and system versions
		if !bytes.Contains(buf.Bytes(), []byte("120.0.6099.109")) {
			t.Errorf("missing local version: %s", output)
		}
		if !bytes.Contains(buf.Bytes(), []byte("125.0.6422.112")) {
			t.Errorf("missing system version: %s", output)
		}
	})

	t.Run("list with --no-system", func(t *testing.T) {
		buf.Reset()
		err := app.Execute([]string{"ls", "--no-system"})
		if err != nil {
			t.Fatalf("error = %v", err)
		}
		output := buf.String()
		if bytes.Contains(buf.Bytes(), []byte("125.0.6422.112")) {
			t.Errorf("--no-system should hide system versions: %s", output)
		}
	})

	t.Run("system count in header", func(t *testing.T) {
		buf.Reset()
		err := app.Execute([]string{"ls", "chrome"})
		if err != nil {
			t.Fatalf("error = %v", err)
		}
		output := buf.String()
		if !bytes.Contains(buf.Bytes(), []byte("系统")) {
			t.Errorf("header should include system count: %s", output)
		}
	})
}

func TestRunCommand_WithSystem(t *testing.T) {
	app, buf, _, launcher := setupTestAppWithSystem(t)

	t.Run("run system version", func(t *testing.T) {
		buf.Reset()
		err := app.Execute([]string{"run", "chrome@125.0.6422.112"})
		if err != nil {
			t.Fatalf("error = %v", err)
		}
		if launcher.lastOpts.Browser != "chrome" {
			t.Errorf("browser = %q", launcher.lastOpts.Browser)
		}
		if launcher.lastOpts.Version != "125.0.6422.112" {
			t.Errorf("version = %q", launcher.lastOpts.Version)
		}
	})

	t.Run("run with --native flag", func(t *testing.T) {
		buf.Reset()
		err := app.Execute([]string{"run", "chrome@120.0.6099.109", "--native"})
		if err != nil {
			t.Fatalf("error = %v", err)
		}
		if !launcher.lastOpts.NativeMode {
			t.Error("NativeMode should be true with --native flag")
		}
	})

	t.Run("run chrome@system alias", func(t *testing.T) {
		buf.Reset()
		err := app.Execute([]string{"run", "chrome@system"})
		if err != nil {
			t.Fatalf("error = %v", err)
		}
		if launcher.lastOpts.Version != "125.0.6422.112" {
			t.Errorf("system alias should resolve to stable version, got %q", launcher.lastOpts.Version)
		}
	})
}

func TestUseCommand_WithSystem(t *testing.T) {
	app, buf, _, _ := setupTestAppWithSystem(t)

	t.Run("use system version", func(t *testing.T) {
		buf.Reset()
		err := app.Execute([]string{"use", "chrome@system"})
		if err != nil {
			t.Fatalf("error = %v", err)
		}
		output := buf.String()
		if !bytes.Contains(buf.Bytes(), []byte("当前使用")) {
			t.Errorf("output: %s", output)
		}
		if !bytes.Contains(buf.Bytes(), []byte("125.0.6422.112")) {
			t.Errorf("should resolve system alias to actual version: %s", output)
		}
	})

	t.Run("use specific system version", func(t *testing.T) {
		buf.Reset()
		err := app.Execute([]string{"use", "chrome@125.0.6422.112"})
		if err != nil {
			t.Fatalf("error = %v", err)
		}
		if !bytes.Contains(buf.Bytes(), []byte("chrome@125.0.6422.112")) {
			t.Errorf("output: %s", buf.String())
		}
	})
}

func TestIsVersionAlias_System(t *testing.T) {
	if !isVersionAlias("system") {
		t.Error("'system' should be recognized as a version alias")
	}
	if !isVersionAlias("SYSTEM") {
		t.Error("'SYSTEM' (uppercase) should be recognized as a version alias")
	}
}

// mockSourceProvider is a minimal SourceProvider for version resolution tests.
type mockSourceProvider struct {
	resolveErr error
	resolved   source.VersionInfo
	listed     []source.VersionInfo
	listCalls  int
}

func (m *mockSourceProvider) ResolveVersion(browser, version string) (source.VersionInfo, error) {
	if m.resolveErr != nil {
		return source.VersionInfo{}, m.resolveErr
	}
	return m.resolved, nil
}

func (m *mockSourceProvider) ListVersions(browser, channel, versionPrefix string) ([]source.VersionInfo, error) {
	m.listCalls++
	return m.listed, nil
}

func (m *mockSourceProvider) Describe() string { return "mock" }

// mockDownloadProvider counts download attempts.
type mockDownloadProvider struct{ calls int }

func (m *mockDownloadProvider) Download(url, destPath string, onProgress func(downloaded, total int64, percent float64)) (string, error) {
	m.calls++
	return destPath, nil
}

// TestFetchAndInstall_UnknownVersionDoesNotFallback 验证远程源中不存在指定版本时
// 直接报错，而不是自动回退去下载最新版本。
func TestFetchAndInstall_UnknownVersionDoesNotFallback(t *testing.T) {
	src := &mockSourceProvider{
		resolveErr: fmt.Errorf("version 999.0.0.0 not found for chrome"),
		listed: []source.VersionInfo{{
			Browser:     "chrome",
			Version:     "121.0.6167.85",
			DownloadURL: "https://example.test/chrome-121.exe",
		}},
	}
	dl := &mockDownloadProvider{}
	ctx := &Context{Stdout: io.Discard, Stderr: io.Discard, Source: src, Download: dl}

	err := fetchAndInstall(ctx, "chrome", "999.0.0.0", "stable", false, false, false)
	if err == nil {
		t.Fatal("期望报错，实际未报错")
	}
	if !strings.Contains(err.Error(), "版本不存在") {
		t.Errorf("错误信息 = %q，期望包含 '版本不存在'", err.Error())
	}
	if !strings.Contains(err.Error(), "121.0.6167.85") {
		t.Errorf("错误信息 = %q，期望列出相近版本 121.0.6167.85", err.Error())
	}
	if dl.calls != 0 {
		t.Errorf("不应触发下载，实际下载 %d 次", dl.calls)
	}
}

// TestDownload_UnknownVersionShowsNearbyVersions 验证 bws dl 在版本不存在时
// 报错并列出相近版本，且不触发下载。
func TestDownload_UnknownVersionShowsNearbyVersions(t *testing.T) {
	src := &mockSourceProvider{
		resolveErr: fmt.Errorf("version 999.0.0.0 not found for chrome"),
		listed: []source.VersionInfo{{
			Browser:     "chrome",
			Version:     "121.0.6167.85",
			DownloadURL: "https://example.test/chrome-121.exe",
		}},
	}
	dl := &mockDownloadProvider{}
	cfg := &mockConfig{defaultBrowser: "chrome"}
	ctx := &Context{
		Stdout:   io.Discard,
		Stderr:   io.Discard,
		Browsers: &mockBrowsers{},
		Cfg: &Settings{
			Aliases: cfg, Repo: cfg, Defaults: cfg, Data: cfg,
			Proxy: cfg, Source: cfg, Disk: cfg, Log: cfg, Language: cfg,
		},
		Source:   src,
		Download: dl,
	}

	err := runDownload(ctx, []string{"chrome@999.0.0.0"})
	if err == nil {
		t.Fatal("期望报错，实际未报错")
	}
	if !strings.Contains(err.Error(), "版本不存在") {
		t.Errorf("错误信息 = %q，期望包含 '版本不存在'", err.Error())
	}
	if !strings.Contains(err.Error(), "121.0.6167.85") {
		t.Errorf("错误信息 = %q，期望列出相近版本 121.0.6167.85", err.Error())
	}
	if dl.calls != 0 {
		t.Errorf("不应触发下载，实际下载 %d 次", dl.calls)
	}
}

// TestFallbackResolver_NearbyVersions 验证 run 的版本解析兜底提示：
// 具体版本号会列出相近版本，别名不会。
func TestFallbackResolver_NearbyVersions(t *testing.T) {
	src := &mockSourceProvider{
		listed: []source.VersionInfo{{Browser: "chrome", Version: "121.0.6167.85"}},
	}
	ctx := &Context{Stdout: io.Discard, Stderr: io.Discard, Source: src}
	r := &fallbackResolver{}

	_, err := r.Resolve(ctx, "chrome", "999.0.0.0", false)
	if err == nil {
		t.Fatal("期望报错，实际未报错")
	}
	if !strings.Contains(err.Error(), "121.0.6167.85") {
		t.Errorf("错误信息 = %q，期望列出相近版本 121.0.6167.85", err.Error())
	}

	_, err = r.Resolve(ctx, "chrome", "latest", false)
	if err == nil {
		t.Fatal("期望报错，实际未报错")
	}
	if strings.Contains(err.Error(), "可用的相近版本") {
		t.Errorf("别名不应附带相近版本提示: %q", err.Error())
	}
}

// TestCheckAndPromptUpdate_DailyOnce 验证每日只检查一次，发现新版本时提示并允许跳过。
func TestCheckAndPromptUpdate_DailyOnce(t *testing.T) {
	platform := strings.ToLower(string(source.CurrentPlatform()))
	arch := strings.ToLower(string(source.CurrentArch()))
	var requests int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "ok",
			"data": []map[string]any{{
				"filename": "bws_2999.01.01_" + platform + "_" + arch + ".zip",
				"platform": platform,
				"arch":     arch,
				"version":  "2999.01.01",
				"size":     1024,
			}},
		})
	}))
	defer srv.Close()

	cfg := &mockConfig{remoteSource: srv.URL}
	var stderr bytes.Buffer
	ctx := &Context{
		Stdout: io.Discard,
		Stderr: &stderr,
		Stdin:  strings.NewReader("n\n"),
		Cfg:    &Settings{Source: cfg},
	}
	stateFile := filepath.Join(t.TempDir(), "update-check.json")

	CheckAndPromptUpdate(ctx, stateFile)
	if requests != 1 {
		t.Errorf("首次检查请求次数 = %d，期望 1", requests)
	}
	out := stderr.String()
	if !strings.Contains(out, "发现新版本") || !strings.Contains(out, "2999.01.01") {
		t.Errorf("stderr = %q，期望包含新版本提示", out)
	}
	if !strings.Contains(out, "已跳过更新") {
		t.Errorf("stderr = %q，期望包含跳过提示", out)
	}
	if updateCheckDue(stateFile, time.Now()) {
		t.Error("检查后应记录检查时间")
	}

	// 24 小时内再次启动不应重复检查。
	CheckAndPromptUpdate(ctx, stateFile)
	if requests != 1 {
		t.Errorf("24 小时内重复检查了，请求次数 = %d", requests)
	}
}

// TestUpdateCheckDue 验证 24 小时间隔判断。
func TestUpdateCheckDue(t *testing.T) {
	stateFile := filepath.Join(t.TempDir(), "update-check.json")
	now := time.Now()
	if !updateCheckDue(stateFile, now) {
		t.Error("无记录时应进行检查")
	}
	if err := writeUpdateCheckTime(stateFile, now); err != nil {
		t.Fatalf("写入检查时间失败: %v", err)
	}
	if updateCheckDue(stateFile, now.Add(time.Hour)) {
		t.Error("1 小时内不应重复检查")
	}
	if !updateCheckDue(stateFile, now.Add(25*time.Hour)) {
		t.Error("超过 24 小时应再次检查")
	}
}

// TestCheckAndPromptUpdate_NoRemoteSource 验证未配置离线源时不会写入检查记录。
func TestCheckAndPromptUpdate_NoRemoteSource(t *testing.T) {
	ctx := &Context{Stdout: io.Discard, Stderr: io.Discard, Cfg: &Settings{Source: &mockConfig{}}}
	stateFile := filepath.Join(t.TempDir(), "update-check.json")
	CheckAndPromptUpdate(ctx, stateFile)
	if !updateCheckDue(stateFile, time.Now()) {
		t.Error("未配置离线源时不应写入检查记录")
	}
	if _, err := os.Stat(stateFile); !os.IsNotExist(err) {
		t.Errorf("未配置离线源时不应创建状态文件: %v", err)
	}
}

// TestPrepareUpdateBinary 验证 zip 包会解压出可执行文件，非 zip 内容直接报错。
func TestPrepareUpdateBinary(t *testing.T) {
	binaryName := "bws"
	if runtime.GOOS == "windows" {
		binaryName = "bws.exe"
	}

	t.Run("zip 包解压", func(t *testing.T) {
		dir := t.TempDir()
		zipPath := filepath.Join(dir, "bws_2026.12.17_test.zip")
		zf, err := os.Create(zipPath)
		if err != nil {
			t.Fatalf("创建 zip 失败: %v", err)
		}
		zw := zip.NewWriter(zf)
		w, err := zw.Create(binaryName)
		if err != nil {
			t.Fatalf("写入 zip 条目失败: %v", err)
		}
		if _, err := w.Write([]byte("fake-binary")); err != nil {
			t.Fatalf("写入 zip 内容失败: %v", err)
		}
		if err := zw.Close(); err != nil {
			t.Fatalf("关闭 zip 失败: %v", err)
		}
		if err := zf.Close(); err != nil {
			t.Fatalf("关闭文件失败: %v", err)
		}

		f, err := os.Open(zipPath)
		if err != nil {
			t.Fatalf("打开 zip 失败: %v", err)
		}
		defer f.Close()

		out, err := prepareUpdateBinary(f)
		if err != nil {
			t.Fatalf("prepareUpdateBinary 失败: %v", err)
		}
		defer os.Remove(out)
		if out == zipPath {
			t.Error("应返回解压后的临时文件，而不是 zip 本身")
		}
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatalf("读取解压结果失败: %v", err)
		}
		if string(data) != "fake-binary" {
			t.Errorf("解压内容 = %q，期望 %q", data, "fake-binary")
		}
		if runtime.GOOS != "windows" {
			info, err := os.Stat(out)
			if err != nil {
				t.Fatalf("查看解压结果失败: %v", err)
			}
			if info.Mode()&0o111 == 0 {
				t.Errorf("解压文件权限 = %v，期望包含可执行位", info.Mode())
			}
		}
	})

	t.Run("非 zip 报错", func(t *testing.T) {
		f, err := os.CreateTemp(t.TempDir(), "raw-*")
		if err != nil {
			t.Fatalf("创建临时文件失败: %v", err)
		}
		defer f.Close()
		if _, err := f.WriteString("raw binary content"); err != nil {
			t.Fatalf("写入内容失败: %v", err)
		}

		_, err = prepareUpdateBinary(f)
		if err == nil {
			t.Fatal("期望报错，实际未报错")
		}
		if !strings.Contains(err.Error(), "zip") {
			t.Errorf("错误信息 = %q，期望提示 zip 格式", err.Error())
		}
	})
}

// TestNearbyVersionsHint 验证提示中只列出目标版本前后各 3 个实际存在的版本。
func TestNearbyVersionsHint(t *testing.T) {
	src := &mockSourceProvider{}
	for _, v := range []string{
		"100.0.1", "101.0.2", "102.0.3", "103.0.4",
		"104.0.5", "105.0.6", "106.0.7", "107.0.8",
	} {
		src.listed = append(src.listed, source.VersionInfo{Browser: "chrome", Version: v})
	}
	ctx := &Context{Stdout: io.Discard, Stderr: io.Discard, Source: src}

	hint := nearbyVersionsHint(ctx, "chrome", "103.5", 3)
	for _, want := range []string{"101.0.2", "102.0.3", "103.0.4", "104.0.5", "105.0.6", "106.0.7"} {
		if !strings.Contains(hint, want) {
			t.Errorf("提示 = %q，期望包含 %q", hint, want)
		}
	}
	for _, notWant := range []string{"100.0.1", "107.0.8"} {
		if strings.Contains(hint, notWant) {
			t.Errorf("提示 = %q，不应包含 %q", hint, notWant)
		}
	}
	if got := strings.Count(hint, "\n  "); got != 6 {
		t.Errorf("提示列出 %d 个版本，期望 6 个: %q", got, hint)
	}
}

func TestInstalledVersion_IsSystem(t *testing.T) {
	v := version.Version{
		Browser:  "chrome",
		Version:  "125.0.0.0",
		IsSystem: true,
		Source:   "system",
	}
	if !v.IsSystem {
		t.Error("IsSystem should be true")
	}
	if v.Source != "system" {
		t.Errorf("Source = %q", v.Source)
	}
}

func TestLaunchOptions_NativeMode(t *testing.T) {
	opts := LaunchOptions{
		Browser:    "chrome",
		Version:    "120.0.0.0",
		NativeMode: true,
	}
	if !opts.NativeMode {
		t.Error("NativeMode should be true")
	}
}

func TestMockInstall_HasSystem(t *testing.T) {
	inst := newMockInstall()
	if inst.HasSystem() {
		t.Error("HasSystem should be false initially")
	}
	inst.addSystem("chrome", "125.0.0.0", "stable")
	if !inst.HasSystem() {
		t.Error("HasSystem should be true after adding system browser")
	}
}

func TestMockInstall_IsSystemVersion(t *testing.T) {
	inst := newMockInstall()
	inst.addSystem("chrome", "125.0.0.0", "stable")

	if !inst.IsSystemVersion("chrome", "125.0.0.0") {
		t.Error("IsSystemVersion should be true for system browser")
	}
	if inst.IsSystemVersion("chrome", "120.0.0.0") {
		t.Error("IsSystemVersion should be false for non-system version")
	}
	if inst.IsSystemVersion("firefox", "125.0.0.0") {
		t.Error("IsSystemVersion should be false for wrong browser")
	}
}

// --- Install command tests ---
