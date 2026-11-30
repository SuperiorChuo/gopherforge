package adapter_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-admin-kit/clients/hermes-manager/internal/adapter"
	"github.com/go-admin-kit/clients/hermes-manager/internal/manager"
	"github.com/go-admin-kit/clients/hermes-manager/internal/protocol"
	"github.com/go-admin-kit/clients/hermes-manager/internal/state"
)

const lifecycleOld = "fixture-old"
const lifecycleNew = "fixture-new"
const lifecycleCrashExit = 83

// These tests exercise real downloads, digest validation, extraction, profile
// files, version pointers, signed desired states and durable Manager state.
// Only dependency-install commands and OS process supervision are substituted.
type lifecycleFixture struct {
	t         *testing.T
	home      string
	server    *httptest.Server
	store     *state.Store
	mu        sync.Mutex
	desired   protocol.UnsignedDesiredState
	private   ed25519.PrivateKey
	archives  map[string][]byte
	downloads map[string]int
	events    []protocol.DeviceEvent
}

func lifecycleArchive(t *testing.T, version string) []byte {
	t.Helper()
	var data bytes.Buffer
	gz := gzip.NewWriter(&data)
	tw := tar.NewWriter(gz)
	body := []byte("[project]\nname = \"" + version + "\"\n")
	if err := tw.WriteHeader(&tar.Header{Name: "source/pyproject.toml", Mode: 0o600, Size: int64(len(body))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func newLifecycleFixture(t *testing.T) *lifecycleFixture {
	t.Helper()
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	f := &lifecycleFixture{t: t, home: t.TempDir(), private: private,
		archives: map[string][]byte{lifecycleOld: lifecycleArchive(t, lifecycleOld), lifecycleNew: lifecycleArchive(t, lifecycleNew)}, downloads: map[string]int{}}
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.server.Close)
	f.store, err = state.NewStore(f.home)
	if err != nil {
		t.Fatal(err)
	}
	devicePublic, _, err := f.store.EnsureDeviceKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.SaveConfig(&state.Config{ServerURL: f.server.URL, DeviceID: "11111111-2222-4333-8444-555555555555",
		PublicKey: base64.RawStdEncoding.EncodeToString(devicePublic), PolicySigningPublicKey: base64.RawStdEncoding.EncodeToString(public), ManagerVersion: manager.Version}); err != nil {
		t.Fatal(err)
	}
	f.setTarget(lifecycleOld, 1, "")
	if err := f.sync(""); err != nil {
		t.Fatalf("initial installation: %v", err)
	}
	writeLifecycleFile(t, filepath.Join(f.home, "profiles", "company", ".env"), []byte("EMPLOYEE_VALUE=TEST_ONLY_SENTINEL\n"))
	for _, name := range []string{"memory/keep.txt", "sessions/keep.txt", "SOUL.md"} {
		writeLifecycleFile(t, filepath.Join(f.home, "profiles", "company", filepath.FromSlash(name)), []byte("employee-owned: "+name))
	}
	f.mu.Lock()
	f.events = nil
	f.mu.Unlock()
	return f
}

func (f *lifecycleFixture) setTarget(version string, revision uint64, action string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sum := sha256.Sum256(f.archives[version])
	id := uint64(1)
	if version == lifecycleNew {
		id = 2
	} else if version == "fixture-next" {
		id = 3
	}
	f.desired = protocol.UnsignedDesiredState{SchemaVersion: 1, Revision: revision, DesiredState: "active", LeaseExpiresAt: time.Now().Add(time.Hour), Profile: "company",
		Hermes: protocol.DesiredStateArtifact{ID: id, Version: version, SHA256: hex.EncodeToString(sum[:]), SourceURL: f.server.URL + "/artifacts/" + version},
		Model:  protocol.DesiredStateModel{Mode: "byo", Model: version}, Toolsets: []string{"clarify", "memory", "no_mcp", "todo"}, PendingAction: action}
}

func (f *lifecycleFixture) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/artifacts/"):
		version := strings.TrimPrefix(r.URL.Path, "/artifacts/")
		data, ok := f.archives[version]
		if !ok {
			http.NotFound(w, r)
			return
		}
		f.downloads[version]++
		_, _ = w.Write(data)
	case r.Method == "GET" && r.URL.Path == "/api/v1/ai/hermes/device/desired-state":
		payload, err := json.Marshal(f.desired)
		if err != nil {
			f.t.Error(err)
			w.WriteHeader(500)
			return
		}
		signed := protocol.DesiredState{UnsignedDesiredState: f.desired, Signature: base64.RawStdEncoding.EncodeToString(ed25519.Sign(f.private, payload))}
		_ = json.NewEncoder(w).Encode(protocol.Envelope[protocol.DesiredState]{Code: 200, Data: signed})
	case r.Method == "POST" && r.URL.Path == "/api/v1/ai/hermes/device/events":
		var event protocol.DeviceEvent
		if err := json.NewDecoder(r.Body).Decode(&event); err != nil {
			f.t.Error(err)
			w.WriteHeader(400)
			return
		}
		f.events = append(f.events, event)
		_ = json.NewEncoder(w).Encode(protocol.Envelope[map[string]bool]{Code: 200, Data: map[string]bool{"ok": true}})
	default:
		f.t.Errorf("unhandled lifecycle request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(500)
	}
}

type lifecycleTransport struct {
	origin    string
	transport *http.Transport
}

func (l lifecycleTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme+"://"+r.URL.Host != l.origin {
		return nil, errors.New("lifecycle fixture rejected an external request")
	}
	return l.transport.RoundTrip(r)
}

func writeLifecycleFile(t *testing.T, path string, content []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
}

func lifecycleBinary(home, version string) string {
	if runtime.GOOS == "windows" {
		return filepath.Join(home, "versions", version, ".venv", "Scripts", "hermes.exe")
	}
	return filepath.Join(home, "versions", version, ".venv", "bin", "hermes")
}

func lifecycleVersion(home string) (string, error) {
	data, err := os.ReadFile(filepath.Join(home, "current.json"))
	if err != nil {
		return "", err
	}
	var pointer struct {
		Version string `json:"version"`
	}
	err = json.Unmarshal(data, &pointer)
	return pointer.Version, err
}

type lifecycleRunner struct{ home, fault string }

func (r lifecycleRunner) Run(_ context.Context, dir string, _ []string, name string, args ...string) ([]byte, error) {
	uv := "uv"
	if runtime.GOOS == "windows" {
		uv += ".exe"
	}
	version := filepath.Base(dir)
	if name == filepath.Join(r.home, "tools", uv) {
		switch strings.Join(args, " ") {
		case "venv --python 3.11 .venv":
			binary := lifecycleBinary(r.home, version)
			if err := os.MkdirAll(filepath.Dir(binary), 0o700); err != nil {
				return nil, err
			}
			return nil, os.WriteFile(binary, []byte("TEST_BINARY:"+version), 0o600)
		case "pip install --python " + filepath.Join(".venv", "bin", "python") + " -e .", "pip install --python " + filepath.Join(".venv", "Scripts", "python.exe") + " -e .":
			if r.fault == "dependencies" && version == lifecycleNew {
				return nil, errors.New("fixture dependency failure")
			}
			_, err := os.ReadFile(filepath.Join(dir, "pyproject.toml"))
			return nil, err
		}
	}
	if name == lifecycleBinary(r.home, version) && strings.Join(args, " ") == "--version" {
		return os.ReadFile(name)
	}
	return nil, fmt.Errorf("unhandled lifecycle command: %s %v", filepath.Base(name), args)
}

type lifecycleAdapter struct {
	adapter.Adapter
	home, fault string
}

func (a lifecycleAdapter) InstalledVersion() (string, error) {
	if a.fault == "read-pointer" {
		return "", errors.New("fixture transient pointer read failure")
	}
	return a.Adapter.InstalledVersion()
}

func (a lifecycleAdapter) ApplyProfile(ctx context.Context, desired *protocol.DesiredState, token string) (string, bool, error) {
	if desired.Hermes.Version == lifecycleNew && a.fault == "after-switch" {
		os.Exit(lifecycleCrashExit)
	}
	digest, changed, err := a.Adapter.ApplyProfile(ctx, desired, token)
	if err != nil {
		return digest, changed, err
	}
	if desired.Hermes.Version == lifecycleNew {
		if a.fault == "after-profile" {
			os.Exit(lifecycleCrashExit)
		}
		if a.fault == "rollback-before-pointer" {
			binary := lifecycleBinary(a.home, lifecycleOld)
			if err := os.Rename(binary, binary+".held"); err != nil {
				return "", false, err
			}
			return digest, changed, adapter.Coded(adapter.ErrCodeProfileFailed, errors.New("fixture unavailable rollback binary"))
		}
		if a.fault == "profile" || a.fault == "old-start" || a.fault == "rollback-start" {
			return digest, changed, adapter.Coded(adapter.ErrCodeProfileFailed, errors.New("fixture post-write profile failure"))
		}
	}
	return digest, changed, nil
}

func lifecycleManager(t *testing.T, home, origin, fault string) *manager.Manager {
	t.Helper()
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Scheme != "http" || parsed.Hostname() != "127.0.0.1" {
		t.Fatal("lifecycle origin must be owned loopback HTTP")
	}
	transport := &http.Transport{Proxy: nil}
	t.Cleanup(transport.CloseIdleConnections)
	client := &http.Client{Transport: lifecycleTransport{origin: origin, transport: transport}, Timeout: 10 * time.Second}
	processFile := filepath.Join(home, "fixture-process")
	proc := adapter.LifecycleProcess{
		Start: func(context.Context) error {
			version, err := lifecycleVersion(home)
			if err != nil {
				return err
			}
			if version == lifecycleOld && fault == "rollback-start" {
				os.Exit(lifecycleCrashExit)
			}
			if (version == lifecycleNew && fault == "new-start") || (version == lifecycleOld && fault == "old-start") {
				return errors.New("fixture start failure")
			}
			data, err := os.ReadFile(lifecycleBinary(home, version))
			if err != nil || string(data) != "TEST_BINARY:"+version {
				return errors.New("version binary is missing or corrupted")
			}
			return os.WriteFile(processFile, []byte(version), 0o600)
		},
		Stop: func(context.Context) error {
			if fault == "before-switch" {
				os.Exit(lifecycleCrashExit)
			}
			err := os.Remove(processFile)
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		},
		Running: func(context.Context) (bool, error) {
			data, err := os.ReadFile(processFile)
			if errors.Is(err, os.ErrNotExist) {
				return false, nil
			}
			if err != nil {
				return false, err
			}
			version, err := lifecycleVersion(home)
			return string(data) == version, err
		},
	}
	base, err := adapter.NewLifecycleTestAdapter(adapter.Options{Home: home, HTTPClient: client, Runner: lifecycleRunner{home, fault}, AllowInsecureHTTP: true}, proc)
	if err != nil {
		t.Fatal(err)
	}
	uv := "uv"
	if runtime.GOOS == "windows" {
		uv += ".exe"
	}
	writeLifecycleFile(t, filepath.Join(home, "tools", uv), []byte("TEST_ONLY_UV_COMMAND_BOUNDARY"))
	store, err := state.NewStore(home)
	if err != nil {
		t.Fatal(err)
	}
	m := manager.New(store, client)
	m.SetAdapter(lifecycleAdapter{Adapter: base, home: home, fault: fault})
	return m
}

func (f *lifecycleFixture) sync(fault string) error {
	_, err := lifecycleManager(f.t, f.home, f.server.URL, fault).Sync(f.t.Context())
	return err
}
func (f *lifecycleFixture) config() *state.Config {
	f.t.Helper()
	c, err := f.store.LoadConfig()
	if err != nil {
		f.t.Fatal(err)
	}
	return c
}
func (f *lifecycleFixture) count(version string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.downloads[version]
}
func (f *lifecycleFixture) profile() []byte {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(f.home, "profiles", "company", "config.yaml"))
	if err != nil {
		f.t.Fatal(err)
	}
	return data
}
func (f *lifecycleFixture) assertCurrent(version string, running bool) {
	f.t.Helper()
	actual, err := lifecycleVersion(f.home)
	if err != nil || actual != version {
		f.t.Fatalf("pointer = %q, err=%v; want %q", actual, err, version)
	}
	data, err := os.ReadFile(filepath.Join(f.home, "fixture-process"))
	if running && (err != nil || string(data) != version) {
		f.t.Fatalf("process version = %q, err=%v; want %q", data, err, version)
	}
	if !running && !errors.Is(err, os.ErrNotExist) {
		f.t.Fatalf("process should be stopped, data=%q err=%v", data, err)
	}
	for _, name := range []string{"memory/keep.txt", "sessions/keep.txt", "SOUL.md"} {
		data, err := os.ReadFile(filepath.Join(f.home, "profiles", "company", filepath.FromSlash(name)))
		if err != nil || string(data) != "employee-owned: "+name {
			f.t.Fatalf("employee file changed: %s", name)
		}
	}
	data, err = os.ReadFile(filepath.Join(f.home, "profiles", "company", ".env"))
	if err != nil || !bytes.Contains(data, []byte("EMPLOYEE_VALUE=TEST_ONLY_SENTINEL")) {
		f.t.Fatal("employee environment was not preserved")
	}
}
func (f *lifecycleFixture) assertRollback(oldProfile []byte, code string) {
	f.t.Helper()
	f.assertCurrent(lifecycleOld, true)
	c := f.config()
	if c.HermesVersion != lifecycleOld || c.AppliedPolicyRevision != 1 || c.ActualState != "active" || c.HealthStatus != "degraded" || c.LastErrorCode != code || c.FailedUpdateArtifactID != 2 || c.UpdateInProgressArtifactID != 0 {
		f.t.Fatalf("rollback durable state = %+v", c)
	}
	if !bytes.Equal(f.profile(), oldProfile) {
		f.t.Fatal("rollback did not restore the exact previous profile")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.events) != 2 || f.events[0].EventType != "update" || f.events[0].Result != "failed" || f.events[1].EventType != "rollback" || f.events[1].Result != "succeeded" {
		f.t.Fatalf("rollback events = %+v", f.events)
	}
}

func TestLifecycleUpgradeAndRollback(t *testing.T) {
	t.Run("successful upgrade", func(t *testing.T) {
		f := newLifecycleFixture(t)
		old := f.profile()
		f.setTarget(lifecycleNew, 2, "")
		if err := f.sync(""); err != nil {
			t.Fatal(err)
		}
		f.assertCurrent(lifecycleNew, true)
		c := f.config()
		if c.HermesVersion != lifecycleNew || c.AppliedPolicyRevision != 2 || c.HealthStatus != "healthy" || c.UpdateInProgressArtifactID != 0 || bytes.Equal(old, f.profile()) {
			t.Fatalf("upgrade state = %+v", c)
		}
		if err := f.sync(""); err != nil {
			t.Fatal(err)
		}
		if f.count(lifecycleNew) != 1 {
			t.Fatal("converged restart reinstalled the version")
		}
	})
	for _, tt := range []struct{ fault, code string }{{"profile", adapter.ErrCodeProfileFailed}, {"new-start", adapter.ErrCodeStartFailed}} {
		t.Run(tt.fault, func(t *testing.T) {
			f := newLifecycleFixture(t)
			old := f.profile()
			f.setTarget(lifecycleNew, 2, "")
			if err := f.sync(tt.fault); err == nil {
				t.Fatal("failed update returned success")
			}
			f.assertRollback(old, tt.code)
			if err := f.sync("read-pointer"); err == nil {
				t.Fatal("quarantined pointer read failure returned success")
			}
			if f.config().FailedUpdateArtifactID != 2 {
				t.Fatal("pointer read error discarded failed-target quarantine")
			}
			if err := f.sync(""); err == nil {
				t.Fatal("quarantined target reported convergence")
			}
			f.assertCurrent(lifecycleOld, true)
			if f.count(lifecycleNew) != 1 || !bytes.Equal(old, f.profile()) {
				t.Fatal("quarantine reinstalled or applied the failed target")
			}
		})
	}
	for _, fault := range []string{"digest", "dependencies"} {
		t.Run(fault, func(t *testing.T) {
			f := newLifecycleFixture(t)
			old := f.profile()
			f.setTarget(lifecycleNew, 2, "")
			if fault == "digest" {
				f.mu.Lock()
				f.desired.Hermes.SHA256 = strings.Repeat("0", 64)
				f.mu.Unlock()
			}
			if err := f.sync(fault); err == nil {
				t.Fatal("failed install returned success")
			}
			f.assertCurrent(lifecycleOld, true)
			if !bytes.Equal(old, f.profile()) || f.config().AppliedPolicyRevision != 1 {
				t.Fatal("pre-switch failure modified old configuration")
			}
			if err := f.sync(""); err == nil {
				t.Fatal("failed target not quarantined")
			}
			if f.count(lifecycleNew) != 1 {
				t.Fatal("failed target downloaded again without retry")
			}
		})
	}
}

func TestLifecycleExplicitRetry(t *testing.T) {
	f := newLifecycleFixture(t)
	old := f.profile()
	f.setTarget(lifecycleNew, 2, "")
	if err := f.sync("profile"); err == nil {
		t.Fatal("expected profile failure")
	}
	f.assertRollback(old, adapter.ErrCodeProfileFailed)
	f.setTarget(lifecycleNew, 2, "retry_update")
	if err := f.sync(""); err != nil {
		t.Fatal(err)
	}
	f.assertCurrent(lifecycleNew, true)
	c := f.config()
	if c.AppliedPolicyRevision != 2 || c.FailedUpdateArtifactID != 0 || c.UpdateInProgressArtifactID != 0 || f.count(lifecycleNew) != 2 {
		t.Fatalf("retry durable state = %+v", c)
	}
}

func TestLifecycleRollbackStartFailureKeepsTargetQuarantined(t *testing.T) {
	f := newLifecycleFixture(t)
	old := f.profile()
	f.setTarget(lifecycleNew, 2, "")
	if err := f.sync("old-start"); err == nil {
		t.Fatal("rollback start failure returned success")
	}
	f.assertCurrent(lifecycleOld, false)
	if !bytes.Equal(old, f.profile()) {
		t.Fatal("rollback pointer and profile disagree")
	}
	if err := f.sync(""); err == nil {
		t.Fatal("failed target must remain quarantined during old-version recovery")
	}
	f.assertCurrent(lifecycleOld, true)
	if f.count(lifecycleNew) != 1 || !bytes.Equal(old, f.profile()) {
		t.Fatal("rollback recovery reinstalled the failed target")
	}
}

func (f *lifecycleFixture) interrupt(phase string) {
	f.t.Helper()
	command := exec.CommandContext(f.t.Context(), os.Args[0], "-test.run=^TestLifecycleChild$", "-test.count=1")
	command.Env = []string{"TEST_HERMES_LIFECYCLE_HOME=" + f.home, "TEST_HERMES_LIFECYCLE_ORIGIN=" + f.server.URL, "TEST_HERMES_LIFECYCLE_PHASE=" + phase, "HOME=" + f.home}
	if runtime.GOOS == "windows" {
		command.Env = append(command.Env, "SYSTEMROOT="+os.Getenv("SYSTEMROOT"), "TEMP="+f.home, "TMP="+f.home)
	}
	output, err := command.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != lifecycleCrashExit {
		f.t.Fatalf("child did not interrupt at %s: %v\n%s", phase, err, output)
	}
}

func TestLifecycleInterruptedRecovery(t *testing.T) {
	for _, paused := range []string{"stopped", "revoked"} {
		t.Run(paused+"-during-update", func(t *testing.T) {
			f := newLifecycleFixture(t)
			oldProfile, oldDigest := f.profile(), f.config().ConfigDigest
			f.setTarget(lifecycleNew, 2, "")
			f.interrupt("after-profile")
			f.setTarget(lifecycleNew, 3, "")
			f.mu.Lock()
			f.desired.DesiredState = paused
			f.mu.Unlock()
			_ = f.sync("") // Stopping has priority even while the update is incomplete.
			f.assertCurrent(lifecycleNew, false)
			c := f.config()
			if c.ActualState != paused || c.UpdateInProgressArtifactID != 2 || c.UpdatePreviousVersion != lifecycleOld || c.AppliedPolicyRevision != 1 || c.ConfigDigest != oldDigest {
				t.Fatalf("pause discarded unfinished update baseline: %+v", c)
			}
			f.setTarget(lifecycleNew, 4, "")
			if err := f.sync("new-start"); err == nil {
				t.Fatal("resume reported target convergence before recovery")
			}
			f.assertCurrent(lifecycleOld, true)
			if c := f.config(); c.AppliedPolicyRevision != 1 || c.ConfigDigest != oldDigest || c.UpdateInProgressArtifactID != 0 || !bytes.Equal(oldProfile, f.profile()) {
				t.Fatalf("resume lost previous applied metadata: %+v", c)
			}
		})
	}
	for _, scenario := range []string{"durable-previous", "legacy-checkpoint", "superseding-target", "pointer-read-error"} {
		t.Run(scenario, func(t *testing.T) {
			f := newLifecycleFixture(t)
			oldProfile, oldDigest := f.profile(), f.config().ConfigDigest
			f.setTarget(lifecycleNew, 2, "")
			if scenario == "pointer-read-error" {
				f.interrupt("rollback-start")
				if err := f.sync("read-pointer"); err == nil {
					t.Fatal("pointer read failure returned success")
				}
				if c := f.config(); c.UpdateInProgressArtifactID != 2 || !c.UpdateRollbackRequired {
					t.Fatalf("pointer read error discarded recovery journal: %+v", c)
				}
			} else {
				f.interrupt("after-profile")
				if scenario == "legacy-checkpoint" {
					c := f.config()
					c.UpdatePreviousVersion = ""
					if err := f.store.SaveConfig(c); err != nil {
						t.Fatal(err)
					}
				}
				if err := f.sync("rollback-before-pointer"); err == nil {
					t.Fatal("rollback failure returned success")
				}
				c := f.config()
				if c.HermesVersion != lifecycleNew || !c.UpdateRollbackRequired || c.UpdateInProgressArtifactID != 2 {
					t.Fatalf("pre-pointer rollback failure lost transaction: %+v", c)
				}
				binary := lifecycleBinary(f.home, lifecycleOld)
				if err := os.Rename(binary+".held", binary); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "superseding-target" {
				f.mu.Lock()
				f.archives["fixture-next"] = lifecycleArchive(t, "fixture-next")
				f.mu.Unlock()
				f.setTarget("fixture-next", 3, "")
			}
			if err := f.sync(""); err == nil {
				t.Fatal("unfinished rollback reported target convergence")
			}
			f.assertCurrent(lifecycleOld, true)
			c := f.config()
			if c.HermesVersion != lifecycleOld || c.ConfigDigest != oldDigest || c.AppliedPolicyRevision != 1 || c.UpdateInProgressArtifactID != 0 || c.FailedUpdateArtifactID != 2 || !bytes.Equal(oldProfile, f.profile()) {
				t.Fatalf("recovery lost previous version/profile/applied metadata: %+v", c)
			}
			if f.count(lifecycleNew) != 1 || f.count("fixture-next") != 0 {
				t.Fatal("recovery downloaded a target before restoring the baseline")
			}
			if scenario == "superseding-target" {
				if err := f.sync(""); err != nil {
					t.Fatal(err)
				}
				f.assertCurrent("fixture-next", true)
				if f.config().AppliedPolicyRevision != 3 || f.count("fixture-next") != 1 {
					t.Fatal("new target did not converge after recovery")
				}
			}
		})
	}
	for _, phase := range []string{"before-switch", "after-switch", "after-profile", "rollback-start"} {
		t.Run(phase, func(t *testing.T) {
			f := newLifecycleFixture(t)
			old := f.profile()
			f.setTarget(lifecycleNew, 2, "")
			f.interrupt(phase)
			checkpoint := f.config()
			if checkpoint.UpdateInProgressArtifactID != 2 || checkpoint.AppliedPolicyRevision != 1 {
				t.Fatalf("missing durable update checkpoint: %+v", checkpoint)
			}
			if phase == "rollback-start" {
				if err := f.sync(""); err == nil {
					t.Fatal("interrupted rollback must not retry the failed target")
				}
				f.assertCurrent(lifecycleOld, true)
				if f.count(lifecycleNew) != 1 || !bytes.Equal(old, f.profile()) {
					t.Fatal("interrupted rollback lost the previous version or profile")
				}
			} else {
				if err := f.sync(""); err != nil {
					t.Fatalf("recovery: %v", err)
				}
				f.assertCurrent(lifecycleNew, true)
				wantDownloads := 1
				if phase == "before-switch" {
					wantDownloads = 2
				}
				if f.count(lifecycleNew) != wantDownloads || f.config().AppliedPolicyRevision != 2 || f.config().UpdateInProgressArtifactID != 0 {
					t.Fatal("recovery did not converge exactly once after pointer switch")
				}
			}
		})
	}
}

func TestLifecycleChild(t *testing.T) {
	phase := os.Getenv("TEST_HERMES_LIFECYCLE_PHASE")
	if phase == "" {
		return
	}
	m := lifecycleManager(t, os.Getenv("TEST_HERMES_LIFECYCLE_HOME"), os.Getenv("TEST_HERMES_LIFECYCLE_ORIGIN"), phase)
	_, err := m.Sync(t.Context())
	t.Fatalf("interruption hook was not reached: %v", err)
}
