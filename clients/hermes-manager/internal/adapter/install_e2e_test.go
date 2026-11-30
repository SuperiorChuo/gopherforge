//go:build darwin || linux

package adapter

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-admin-kit/clients/hermes-manager/internal/protocol"
)

// 真实安装只按需执行一次，各测试都可独立或乱序运行。进程控制使用替身，
// 下载、SHA256、uv、venv、editable 安装及上游探针仍走真实实现。
// 普通测试默认跳过；严格入口见 scripts/verify-product.sh hermes-e2e。
const (
	e2eDefaultVersion   = "v2026.7.20"
	e2eDefaultCommit    = "3ef6bbd20126"
	e2eDefaultSHA256    = "285f3fc134ff466a90065e1517801a68993733b807158ee8f32aa01613786990"
	e2eDefaultSourceURL = "https://codeload.github.com/NousResearch/hermes-agent/tar.gz/refs/tags/v2026.7.20"
	e2eSentinel         = "sentinel-token-0a1b2c3d"
)

var e2eShared struct {
	once sync.Once
	root string
	base *Base
	err  error
}

func TestMain(m *testing.M) {
	code := m.Run()
	if e2eShared.root != "" {
		if err := os.RemoveAll(e2eShared.root); err != nil {
			fmt.Fprintf(os.Stderr, "Hermes E2E cleanup failed: %v\n", err)
			code = 1
		} else {
			fmt.Printf("Hermes E2E cleanup complete: %s\n", e2eShared.root)
		}
	}
	os.Exit(code)
}

// 清空子进程环境，不继承模型密钥、Python 注入路径、用户配置和代理凭据。
// 独立 HOME 与 uv/Python 缓存全部位于本次夹具下，不修改用户安装。
type e2eRunner struct {
	root string
	home string
}

func (r e2eRunner) Run(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, error) {
	bin := filepath.Join(r.home, "versions", e2eArtifact().Version, ".venv", "bin")
	clean := []string{
		"-i", "PATH=" + bin + ":" + filepath.Join(r.home, "tools") + ":/usr/bin:/bin:/usr/sbin:/sbin",
		"HOME=" + filepath.Join(r.root, "user"), "TMPDIR=" + filepath.Join(r.root, "tmp"),
		"XDG_CONFIG_HOME=" + filepath.Join(r.root, "config"), "XDG_CACHE_HOME=" + filepath.Join(r.root, "cache"),
		"XDG_DATA_HOME=" + filepath.Join(r.root, "data"), "UV_CACHE_DIR=" + filepath.Join(r.root, "uv-cache"),
		"UV_PYTHON_INSTALL_DIR=" + filepath.Join(r.root, "python"), "UV_PYTHON_PREFERENCE=only-managed", "UV_NO_CONFIG=1",
		"HERMES_HOME=" + filepath.Join(r.home, "profiles", "company"), "AWS_EC2_METADATA_DISABLED=true",
		"PYTHONNOUSERSITE=1", "PYTHONUTF8=1", "NO_COLOR=1", "TERM=dumb", "LANG=en_US.UTF-8",
	}
	clean = append(clean, env...)
	clean = append(clean, name)
	clean = append(clean, args...)
	return (ExecRunner{Timeout: 15 * time.Minute}).Run(ctx, dir, nil, "/usr/bin/env", clean...)
}

func e2eEnvOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func requireE2E(t *testing.T) *Base {
	t.Helper()
	if os.Getenv("GAK_HERMES_E2E") != "1" {
		t.Skip("GAK_HERMES_E2E=1 打开真实制品验收（需联网 + 数分钟）")
	}
	e2eShared.once.Do(func() {
		// HOME 仅指定父目录：永不复用或删除该目录内已有的安装。
		parent := os.Getenv("GAK_HERMES_E2E_HOME")
		if parent != "" {
			if err := os.MkdirAll(parent, 0o700); err != nil {
				e2eShared.err = err
				return
			}
		}
		root, err := os.MkdirTemp(parent, "hermes-e2e-")
		if err != nil {
			e2eShared.err = err
			return
		}
		e2eShared.root = root
		for _, name := range []string{"user", "tmp", "run", "config", "cache", "data"} {
			if err := os.Mkdir(filepath.Join(root, name), 0o700); err != nil {
				e2eShared.err = err
				return
			}
		}
		home := filepath.Join(root, "manager")
		proc := &fakeProcess{}
		base, err := newBase(Options{Home: home, Runner: e2eRunner{root: root, home: home}}, proc)
		if err == nil {
			e2eShared.base = base
			ctx, cancel := context.WithTimeout(context.Background(), 35*time.Minute)
			defer cancel()
			err = base.Install(ctx, e2eArtifact())
			if err == nil && strings.Join(proc.calls, ",") != "stop" {
				err = fmt.Errorf("unexpected process lifecycle: %v", proc.calls)
			}
		}
		e2eShared.err = err
	})
	if e2eShared.err != nil {
		t.Fatalf("shared real installation failed: %v", e2eShared.err)
	}
	base := e2eShared.base
	version, err := base.InstalledVersion()
	if err != nil || version != e2eArtifact().Version {
		t.Fatalf("installed version = %q, err=%v, want %q", version, err, e2eArtifact().Version)
	}
	if _, err := os.Stat(base.hermesBinary(version)); err != nil {
		t.Fatalf("installed Hermes binary missing: %v", err)
	}
	t.Logf("shared real installation: %s; artifact SHA256=%s", base.home, e2eArtifact().SHA256)
	return base
}

func e2eArtifact() protocol.DesiredStateArtifact {
	return protocol.DesiredStateArtifact{
		ID: 1, Version: e2eEnvOr("GAK_HERMES_E2E_VERSION", e2eDefaultVersion),
		Commit:    e2eEnvOr("GAK_HERMES_E2E_COMMIT", e2eDefaultCommit),
		SHA256:    e2eEnvOr("GAK_HERMES_E2E_SHA256", e2eDefaultSHA256),
		SourceURL: e2eEnvOr("GAK_HERMES_E2E_URL", e2eDefaultSourceURL),
	}
}

func e2eDesiredState(artifact protocol.DesiredStateArtifact) *protocol.DesiredState {
	return &protocol.DesiredState{UnsignedDesiredState: protocol.UnsignedDesiredState{
		SchemaVersion: 1, Revision: 7, DesiredState: "active", Profile: "company", Hermes: artifact,
		Model:    protocol.DesiredStateModel{Mode: "company_proxy", BaseURL: "https://ai.example.invalid/v1", Model: "hermes-4-70b"},
		Toolsets: []string{"clarify", "memory", "todo", "no_mcp"},
	}}
}

func e2eApplyProfile(t *testing.T, base *Base) {
	t.Helper()
	if _, _, err := base.ApplyProfile(context.Background(), e2eDesiredState(e2eArtifact()), e2eSentinel); err != nil {
		t.Fatalf("render managed profile: %v", err)
	}
}

func e2eRun(base *Base, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	// 探针从干净目录启动，Python 用 -I；只加载本次实际安装的包。
	return base.runner.Run(ctx, filepath.Join(e2eShared.root, "run"), nil, name, args...)
}

func TestE2EInstallRealArtifact(t *testing.T) {
	base := requireE2E(t)
	for _, arg := range []string{"--version", "version"} {
		output, err := e2eRun(base, base.hermesBinary(e2eArtifact().Version), arg)
		if err != nil || !strings.Contains(string(output), "Hermes") {
			t.Fatalf("Hermes %s health probe failed: %v\n%s", arg, err, e2eTail(string(output), 1500))
		}
		t.Logf("Hermes %s: %s", arg, strings.TrimSpace(string(output)))
	}
}

// doctor 的正常返回码并不代表没有问题。要求必需检查出现，并拒绝显式失败
// 及配置解析/版本告警；可选集成未配置仍允许。凭据正确性由独立解析测试判断。
func e2eValidateDoctor(output []byte, err error) error {
	if err != nil {
		return fmt.Errorf("doctor command failed: %w", err)
	}
	text := regexp.MustCompile(`\x1b\[[0-9;]*m`).ReplaceAllString(string(output), "")
	for _, line := range strings.Split(text, "\n") {
		// Manager 以 venv 绝对路径启动，不安装用户 shell 的全局别名。
		if strings.TrimSpace(line) == "✗ ~/.local/bin/hermes not found (hermes command may not work outside the venv)" {
			continue
		}
		if strings.Contains(line, "✗") {
			return fmt.Errorf("doctor reported failure: %s", strings.TrimSpace(line))
		}
	}
	if !strings.Contains(text, "All checks passed!") && !regexp.MustCompile(`Found [1-9][0-9]* issue\(s\) to address:`).MatchString(text) {
		return fmt.Errorf("doctor missing completion summary")
	}
	for _, failure := range []string{"Config version outdated", "Could not validate model/provider config", "config.yaml not found"} {
		if strings.Contains(text, failure) {
			return fmt.Errorf("doctor reported %q", failure)
		}
	}
	for _, required := range []string{"Hermes Doctor", "Virtual environment active", "OpenAI SDK", "Rich (terminal UI)", "python-dotenv", "PyYAML", "HTTPX", "/.env file exists", "/config.yaml exists", fmt.Sprintf("Config version up to date (v%d)", managedConfigVersion)} {
		if !strings.Contains(text, required) {
			return fmt.Errorf("doctor missing required result %q", required)
		}
	}
	return nil
}

const e2eConfigProbe = `
import json
from hermes_cli.config import load_config, check_config_version
c = load_config()
current, latest = check_config_version()
p = c.get("providers", {}).get("gak-company", {})
print(json.dumps({"version": current, "latest": latest,
    "provider": c.get("model", {}).get("provider"), "model": c.get("model", {}).get("default"),
    "base_url": p.get("base_url"), "key_env": p.get("key_env"),
    "toolsets": sorted(c.get("platform_toolsets", {}).get("cli", [])),
    "guardrails": c.get("tool_loop_guardrails", {}).get("hard_stop_enabled")}))
`

func e2eValidateConfig(output []byte) error {
	var result struct {
		Version    int      `json:"version"`
		Latest     int      `json:"latest"`
		Provider   string   `json:"provider"`
		Model      string   `json:"model"`
		BaseURL    string   `json:"base_url"`
		KeyEnv     string   `json:"key_env"`
		Toolsets   []string `json:"toolsets"`
		Guardrails bool     `json:"guardrails"`
	}
	if err := json.Unmarshal(output, &result); err != nil {
		return fmt.Errorf("invalid upstream config JSON: %w", err)
	}
	desired := e2eDesiredState(e2eArtifact())
	if result.Version != managedConfigVersion || result.Latest != managedConfigVersion || result.Provider != managedProviderName || result.Model != desired.Model.Model || result.BaseURL != desired.Model.BaseURL || result.KeyEnv != envManagedKey || strings.Join(result.Toolsets, ",") != "clarify,memory,no_mcp,todo" || !result.Guardrails {
		return fmt.Errorf("upstream config does not match managed policy: %+v", result)
	}
	return nil
}

func TestE2EManagedProfileAcceptedByHermes(t *testing.T) {
	base := requireE2E(t)
	e2eApplyProfile(t, base)
	if _, changed, err := base.ApplyProfile(context.Background(), e2eDesiredState(e2eArtifact()), ""); err != nil || changed {
		t.Fatalf("managed profile is not idempotent: changed=%v err=%v", changed, err)
	}
	python := filepath.Join(base.versionDir(e2eArtifact().Version), ".venv", "bin", "python")
	output, err := e2eRun(base, python, "-I", "-c", e2eConfigProbe)
	if err != nil {
		t.Fatalf("upstream config probe failed: %v\n%s", err, e2eTail(string(output), 1500))
	}
	if err := e2eValidateConfig(output); err != nil {
		t.Fatal(err)
	}
	t.Logf("upstream config: %s", output)
	output, err = e2eRun(base, base.hermesBinary(e2eArtifact().Version), "doctor")
	if err := e2eValidateDoctor(output, err); err != nil {
		t.Fatalf("%v\n%s", err, e2eTail(string(output), 12000))
	}
	t.Logf("doctor accepted managed profile:\n%s", output)

	// 真实上游负控：损坏配置不能被默认配置或 doctor 的零退出码掩盖。
	path := filepath.Join(base.profileDir(), "config.yaml")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.WriteFile(path, original, 0o600); err != nil {
			t.Error(err)
		}
	})
	if err := os.WriteFile(path, []byte("model: [broken\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	output, probeErr := e2eRun(base, python, "-I", "-c", e2eConfigProbe)
	if probeErr == nil && e2eValidateConfig(output) == nil {
		t.Fatal("corrupt managed config unexpectedly accepted")
	}
	t.Log("negative control rejected corrupt managed config")
}

const e2eTokenProbe = `
import json
from hermes_cli.env_loader import load_hermes_dotenv
load_hermes_dotenv()
from hermes_cli.runtime_provider import resolve_runtime_provider
r = resolve_runtime_provider()
print(json.dumps({"provider": r.get("provider"), "base_url": r.get("base_url"),
    "source": r.get("source"), "api_key_is_sentinel": r.get("api_key") == "sentinel-token-0a1b2c3d",
    "api_key_is_placeholder": r.get("api_key") == "no-key-required"}))
`

func e2eValidateToken(output []byte) error {
	var result struct {
		Provider    string `json:"provider"`
		BaseURL     string `json:"base_url"`
		Source      string `json:"source"`
		Sentinel    *bool  `json:"api_key_is_sentinel"`
		Placeholder *bool  `json:"api_key_is_placeholder"`
	}
	if err := json.Unmarshal(output, &result); err != nil {
		return fmt.Errorf("invalid upstream token JSON: %w", err)
	}
	if result.Provider != "custom" || result.BaseURL != e2eDesiredState(e2eArtifact()).Model.BaseURL || result.Source != "custom_provider:"+managedProviderName || result.Sentinel == nil || !*result.Sentinel || result.Placeholder == nil || *result.Placeholder {
		return fmt.Errorf("upstream credential resolution does not match managed endpoint/sentinel")
	}
	return nil
}

func TestE2EModelTokenActuallyResolves(t *testing.T) {
	base := requireE2E(t)
	e2eApplyProfile(t, base)
	python := filepath.Join(base.versionDir(e2eArtifact().Version), ".venv", "bin", "python")
	output, err := e2eRun(base, python, "-I", "-c", e2eTokenProbe)
	if err != nil {
		t.Fatalf("upstream token probe failed: %v\n%s", err, e2eTail(string(output), 1500))
	}
	if err := e2eValidateToken(output); err != nil {
		t.Fatal(err)
	}
	t.Logf("upstream credential resolution (no secret values): %s", output)
	path := filepath.Join(base.profileDir(), ".env")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.WriteFile(path, original, 0o600); err != nil {
			t.Error(err)
		}
	})
	for _, value := range []string{"", "wrong-test-token"} {
		if err := os.WriteFile(path, []byte(envManagedKey+"="+value+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		output, err := e2eRun(base, python, "-I", "-c", e2eTokenProbe)
		if err != nil {
			t.Fatalf("negative token probe did not return a result: %v", err)
		}
		if e2eValidateToken(output) == nil {
			t.Fatal("missing/wrong managed credential unexpectedly accepted")
		}
		t.Logf("negative control rejected missing/wrong credential: %s", output)
	}
}

func e2eTail(text string, limit int) string {
	text = strings.TrimSpace(text)
	if len(text) <= limit {
		return text
	}
	return "…（截断）…\n" + text[len(text)-limit:]
}
