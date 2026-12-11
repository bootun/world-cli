package app

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bootun/world-cli/internal/config"
)

func TestHookCLIEndToEnd(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".gemini", "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}

	a, out, errBuf, store := newTestApp(t, "")
	a.homeDir = func() (string, error) { return home, nil }
	a.workDir = func() (string, error) { return work, nil }
	a.execPath = func() (string, error) { return "/Users/dev/.gvm/bin/world", nil }

	// Install auto-detected targets using resolved absolute executable path.
	code := a.Run(context.Background(), []string{"hook", "install", "--json"})
	if code != exitOK {
		t.Fatalf("hook install failed (%d): %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), `"target":"antigravity"`) || !strings.Contains(out.String(), `"target":"claude"`) {
		t.Fatalf("expected antigravity and claude installed, got: %s", out.String())
	}
	agyHooksRaw, err := os.ReadFile(filepath.Join(home, ".gemini", "config", "hooks.json"))
	if err != nil || !strings.Contains(string(agyHooksRaw), "/Users/dev/.gvm/bin/world hook session-start") {
		t.Fatalf("expected absolute world binary path in hooks.json, got %q (err=%v)", string(agyHooksRaw), err)
	}

	// Status shows installed.
	out.Reset()
	errBuf.Reset()
	code = a.Run(context.Background(), []string{"hook", "status"})
	if code != exitOK {
		t.Fatalf("hook status failed (%d): %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "installed (SessionStart, Stop)") {
		t.Fatalf("unexpected hook status output: %s", out.String())
	}

	// Unauthenticated session-start silently returns {}.
	out.Reset()
	errBuf.Reset()
	a.stdin = strings.NewReader(`{"hookEventName":"SessionStart"}`)
	code = a.Run(context.Background(), []string{"hook", "session-start"})
	if code != exitOK || strings.TrimSpace(out.String()) != "{}" {
		t.Fatalf("expected empty JSON when unauthenticated, got code=%d out=%q err=%q", code, out.String(), errBuf.String())
	}

	// Save API key + mock digest server, then verify authenticated session-start
	// and zero-blocking async stop -> digest-turn callback flow.
	var seenDigest map[string]any
	var seenDigestKey string
	digestSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/memories:digest" {
			t.Fatalf("unexpected digest request %s %s", r.Method, r.URL.Path)
		}
		seenDigestKey = r.Header.Get("Idempotency-Key")
		_ = json.NewDecoder(r.Body).Decode(&seenDigest)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"eventIds":["evt_digested_1"],"skipped":false}`))
	}))
	defer digestSrv.Close()

	var spawned int
	a.spawnDetached = func(bin string, workerArgs []string) error {
		spawned++
		if bin != "/Users/dev/.gvm/bin/world" {
			t.Fatalf("expected resolved world binary, got %q", bin)
		}
		var workerOut, workerErr bytes.Buffer
		worker := New(store, strings.NewReader(""), &workerOut, &workerErr)
		worker.homeDir = a.homeDir
		worker.workDir = a.workDir
		if code := worker.Run(context.Background(), workerArgs); code != exitOK {
			t.Fatalf("digest-turn worker failed (%d): %s", code, workerErr.String())
		}
		return nil
	}

	if err := store.Save(config.File{
		ActiveProfile: "default",
		Profiles: map[string]config.Profile{
			"default": {Endpoint: digestSrv.URL, APIKey: "wm_k_test_key"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	out.Reset()
	a.stdin = strings.NewReader(`{"hookEventName":"SessionStart","conversationId":"c1"}`)
	code = a.Run(context.Background(), []string{"hook", "session-start"})
	if code != exitOK {
		t.Fatalf("authenticated session-start failed (%d): %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), `"injectSteps"`) || !strings.Contains(out.String(), "world recall") {
		t.Fatalf("unexpected session-start output: %s", out.String())
	}

	stopPayload := `{"hook_event_name":"Stop","session_id":"s-1","stop_hook_active":false,"prompt":"我们决定把上线时间调整到下周三，并由张三负责最终验收。","last_assistant_message":"明白，已经记录上线时间调整和验收分工。"}`
	out.Reset()
	a.stdin = strings.NewReader(stopPayload)
	code = a.Run(context.Background(), []string{"hook", "stop"})
	if code != exitOK {
		t.Fatalf("authenticated stop failed (%d): %s", code, errBuf.String())
	}
	if strings.TrimSpace(out.String()) != "{}" {
		t.Fatalf("expected zero-blocking {} response from hook stop, got %s", out.String())
	}
	if spawned != 1 || seenDigest == nil || !strings.HasPrefix(seenDigestKey, "hook-") {
		t.Fatalf("expected 1 background digest-turn dispatch, got spawned=%d key=%q body=%v", spawned, seenDigestKey, seenDigest)
	}
	if !strings.Contains(seenDigest["userText"].(string), "下周三") || seenDigest["source"] != "hook" {
		t.Fatalf("unexpected digest payload: %+v", seenDigest)
	}

	// Repeating the identical turn on the same session cursor deduplicates locally without spawning again.
	out.Reset()
	a.stdin = strings.NewReader(stopPayload)
	code = a.Run(context.Background(), []string{"hook", "stop"})
	if code != exitOK || strings.TrimSpace(out.String()) != "{}" || spawned != 1 {
		t.Fatalf("expected duplicate turn to be skipped by cursor, got code=%d spawned=%d out=%s", code, spawned, out.String())
	}

	// Uninstall cleans up.
	out.Reset()
	code = a.Run(context.Background(), []string{"hook", "uninstall", "--json"})
	if code != exitOK {
		t.Fatalf("hook uninstall failed (%d): %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), `"uninstalled"`) {
		t.Fatalf("unexpected uninstall output: %s", out.String())
	}
}

func TestWorldHookDisableSkipsConfigAndNetwork(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("unexpected network call %s %s when WORLD_HOOK_DISABLE is set", r.Method, r.URL.Path)
	}))
	defer srv.Close()

	// Write a corrupt config file; disabled hooks must not read it.
	badCfgPath := filepath.Join(t.TempDir(), "world", "config.json")
	if err := os.MkdirAll(filepath.Dir(badCfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(badCfgPath, []byte(`{corrupt-json`), 0o600); err != nil {
		t.Fatal(err)
	}

	payloadFile := filepath.Join(t.TempDir(), "turn.json")
	if err := os.WriteFile(payloadFile, []byte(`{"turnDigestKey":"abc123","userText":"记住我喜欢深色模式","assistantText":"好的"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, envVal := range []string{"1", "true", " YES "} {
		t.Setenv("WORLD_HOOK_DISABLE", envVal)

		for _, tc := range []struct {
			name    string
			args    []string
			stdin   string
			wantOut string
		}{
			{"session-start", []string{"hook", "session-start"}, `{"hookEventName":"SessionStart","conversationId":"c1"}`, "{}"},
			{"stop", []string{"hook", "stop"}, `{"hook_event_name":"Stop","prompt":"记住我喜欢深色模式","last_assistant_message":"好的"}`, "{}"},
			{"digest-turn", []string{"hook", "digest-turn", "--endpoint", srv.URL, "--api-key", "wm_k_1234", "--payload-file", payloadFile}, "", ""},
		} {
			var out, errBuf bytes.Buffer
			a := New(config.NewStore(badCfgPath), strings.NewReader(tc.stdin), &out, &errBuf)
			a.spawnDetached = func(string, []string) error {
				t.Fatalf("%s: unexpected spawnDetached when WORLD_HOOK_DISABLE=%q", tc.name, envVal)
				return nil
			}
			code := a.Run(context.Background(), tc.args)
			if code != exitOK {
				t.Fatalf("%s (WORLD_HOOK_DISABLE=%q): got code=%d, want 0 (stderr=%s)", tc.name, envVal, code, errBuf.String())
			}
			if got := strings.TrimSpace(out.String()); got != tc.wantOut {
				t.Fatalf("%s (WORLD_HOOK_DISABLE=%q): out=%q, want %q", tc.name, envVal, got, tc.wantOut)
			}
			if errBuf.Len() != 0 {
				t.Fatalf("%s (WORLD_HOOK_DISABLE=%q): unexpected stderr %q", tc.name, envVal, errBuf.String())
			}
		}
	}
}
