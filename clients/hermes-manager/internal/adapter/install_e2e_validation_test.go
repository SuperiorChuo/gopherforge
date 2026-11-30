//go:build darwin || linux

package adapter

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestE2EDoctorRejectsFailedOrIncompleteProbes(t *testing.T) {
	valid := "Hermes Doctor\nVirtual environment active\nOpenAI SDK\nRich (terminal UI)\npython-dotenv\nPyYAML\nHTTPX\nfixture/.env file exists\nfixture/config.yaml exists\nConfig version up to date (v33)\nAll checks passed!"
	if err := e2eValidateDoctor([]byte(valid), nil); err != nil {
		t.Fatal(err)
	}
	if err := e2eValidateDoctor([]byte(valid+"\n✗ ~/.local/bin/hermes not found (hermes command may not work outside the venv)"), nil); err != nil {
		t.Fatal(err)
	}
	for name, output := range map[string]string{
		"no completion":           strings.ReplaceAll(valid, "All checks passed!", ""),
		"different alias failure": valid + "\n✗ ~/.local/bin/hermes broken",
		"empty":                   "",
		"failed":                  valid + "\n✗ missing required dependency",
		"old config":              strings.ReplaceAll(valid, "Config version up to date (v33)", "Config version outdated (v0 → v33)"),
		"parse warning":           valid + "\nCould not validate model/provider config",
		"missing config":          strings.ReplaceAll(valid, "fixture/config.yaml exists", "config.yaml not found"),
		"missing package":         strings.ReplaceAll(valid, "OpenAI SDK", ""),
	} {
		t.Run(name, func(t *testing.T) {
			if e2eValidateDoctor([]byte(output), nil) == nil {
				t.Fatal("bad doctor result accepted")
			}
		})
	}
	if e2eValidateDoctor([]byte(valid), errors.New("probe exited 7")) == nil {
		t.Fatal("nonzero doctor exit accepted")
	}
}

func TestE2ETokenRejectsWrongIdentityOrMalformedResults(t *testing.T) {
	valid := `{"provider":"custom","base_url":"https://ai.example.invalid/v1","source":"custom_provider:gak-company","api_key_is_sentinel":true,"api_key_is_placeholder":false}`
	if err := e2eValidateToken([]byte(valid)); err != nil {
		t.Fatal(err)
	}
	for name, output := range map[string]string{
		"wrong provider": strings.ReplaceAll(valid, `"custom"`, `"openrouter"`),
		"wrong endpoint": strings.ReplaceAll(valid, "ai.example.invalid", "other.example.invalid"),
		"wrong source":   strings.ReplaceAll(valid, "custom_provider:gak-company", "env/config"),
		"wrong token":    strings.ReplaceAll(valid, `"api_key_is_sentinel":true`, `"api_key_is_sentinel":false`),
		"placeholder":    strings.ReplaceAll(valid, `"api_key_is_placeholder":false`, `"api_key_is_placeholder":true`),
		"missing flag":   strings.ReplaceAll(valid, `,"api_key_is_placeholder":false`, ""),
		"null flag":      strings.ReplaceAll(valid, `"api_key_is_placeholder":false`, `"api_key_is_placeholder":null`),
		"truncated":      valid[:len(valid)-1],
		"extra document": valid + valid,
		"log string":     `log: "api_key_is_sentinel": true`,
	} {
		t.Run(name, func(t *testing.T) {
			if e2eValidateToken([]byte(output)) == nil {
				t.Fatal("bad token result accepted")
			}
		})
	}
}

func TestE2EConfigRejectsFallbackAndPolicyDrift(t *testing.T) {
	valid := `{"version":33,"latest":33,"provider":"gak-company","model":"hermes-4-70b","base_url":"https://ai.example.invalid/v1","key_env":"GAK_HERMES_MODEL_TOKEN","toolsets":["clarify","memory","no_mcp","todo"],"guardrails":true}`
	if err := e2eValidateConfig([]byte(valid)); err != nil {
		t.Fatal(err)
	}
	for name, output := range map[string]string{
		"fallback":            `{}`,
		"malformed":           "not json",
		"old version":         strings.ReplaceAll(valid, `"version":33`, `"version":32`),
		"new upstream":        strings.ReplaceAll(valid, `"latest":33`, `"latest":34`),
		"wrong model":         strings.ReplaceAll(valid, "hermes-4-70b", "other-model"),
		"wrong key":           strings.ReplaceAll(valid, "GAK_HERMES_MODEL_TOKEN", "OPENAI_API_KEY"),
		"extra tool":          strings.ReplaceAll(valid, `"todo"]`, `"todo","terminal"]`),
		"guardrails disabled": strings.ReplaceAll(valid, `"guardrails":true`, `"guardrails":false`),
	} {
		t.Run(name, func(t *testing.T) {
			if e2eValidateConfig([]byte(output)) == nil {
				t.Fatal("bad managed config accepted")
			}
		})
	}
}

func TestE2ERunnerIsolatesUserEnvironment(t *testing.T) {
	root := t.TempDir()
	t.Setenv("OPENAI_API_KEY", "not-a-real-key")
	t.Setenv("GAK_HERMES_MODEL_TOKEN", "not-the-fixture-token")
	t.Setenv("PYTHONPATH", "/do-not-inherit")
	t.Setenv("UV_INDEX_URL", "https://do-not-use.example.invalid")
	runner := e2eRunner{root: root, home: filepath.Join(root, "manager")}
	output, err := runner.Run(context.Background(), root, nil, "/usr/bin/env")
	if err != nil {
		t.Fatal(err)
	}
	values := make(map[string]string)
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		key, value, _ := strings.Cut(line, "=")
		values[key] = value
	}
	for _, key := range []string{"OPENAI_API_KEY", "GAK_HERMES_MODEL_TOKEN", "PYTHONPATH", "UV_INDEX_URL"} {
		if _, ok := values[key]; ok {
			t.Errorf("inherited %s", key)
		}
	}
	for _, key := range []string{"HOME", "TMPDIR", "HERMES_HOME", "UV_CACHE_DIR", "UV_PYTHON_INSTALL_DIR", "XDG_CONFIG_HOME"} {
		if !strings.HasPrefix(values[key], root+string(os.PathSeparator)) {
			t.Errorf("%s escaped fixture", key)
		}
	}
}
