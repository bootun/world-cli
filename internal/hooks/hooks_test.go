package hooks

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallStatusUninstallAcrossTargets(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()

	// Pre-populate existing user configs to ensure non-world settings/hooks are preserved.
	agyPath := filepath.Join(home, ".gemini", "config", "hooks.json")
	if err := os.MkdirAll(filepath.Dir(agyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agyPath, []byte(`{"existing-hook":{"Stop":[{"type":"command","command":"echo hi"}]}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	claudePath := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(claudePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(claudePath, []byte(`{"model":"claude-sonnet","hooks":{"Stop":[{"hooks":[{"type":"command","command":"./my-check.sh"}]}]}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	codexDir := filepath.Join(home, ".codex")
	if err := os.MkdirAll(codexDir, 0o755); err != nil {
		t.Fatal(err)
	}

	opts := ManageOptions{
		Target:  TargetAuto,
		Scope:   ScopeUser,
		HomeDir: home,
		WorkDir: work,
	}

	installed, err := Install(opts)
	if err != nil {
		t.Fatalf("Install auto failed: %v", err)
	}
	if len(installed) != 3 {
		t.Fatalf("expected 3 detected targets, got %d: %+v", len(installed), installed)
	}
	for _, st := range installed {
		if !st.Changed || !st.SessionStartInstalled || !st.StopInstalled {
			t.Fatalf("unexpected install status: %+v", st)
		}
	}

	// Second install must be idempotent (Changed == false).
	again, err := Install(opts)
	if err != nil {
		t.Fatalf("second Install failed: %v", err)
	}
	for _, st := range again {
		if st.Changed {
			t.Fatalf("expected idempotent install for %s, got Changed=true", st.Target)
		}
	}

	// Verify existing configs are preserved.
	agyRaw, _ := os.ReadFile(agyPath)
	if !strings.Contains(string(agyRaw), "existing-hook") || !strings.Contains(string(agyRaw), "world hook stop") {
		t.Fatalf("unexpected agy hooks.json: %s", string(agyRaw))
	}
	claudeRaw, _ := os.ReadFile(claudePath)
	if !strings.Contains(string(claudeRaw), `"claude-sonnet"`) || !strings.Contains(string(claudeRaw), "./my-check.sh") || !strings.Contains(string(claudeRaw), "world hook session-start") {
		t.Fatalf("unexpected claude settings.json: %s", string(claudeRaw))
	}

	// Status reports all installed.
	statuses, err := Status(opts)
	if err != nil {
		t.Fatalf("Status failed: %v", err)
	}
	for _, st := range statuses {
		if !st.SessionStartInstalled || !st.StopInstalled {
			t.Fatalf("expected installed status for %s: %+v", st.Target, st)
		}
	}

	// Uninstall removes only world hooks while preserving unrelated settings/hooks.
	removed, err := Uninstall(opts)
	if err != nil {
		t.Fatalf("Uninstall failed: %v", err)
	}
	if len(removed) != 3 {
		t.Fatalf("expected 3 uninstalled targets, got %d", len(removed))
	}

	agyRaw, _ = os.ReadFile(agyPath)
	if !strings.Contains(string(agyRaw), "existing-hook") || strings.Contains(string(agyRaw), "world-machine") {
		t.Fatalf("uninstall corrupted agy hooks.json: %s", string(agyRaw))
	}
	claudeRaw, _ = os.ReadFile(claudePath)
	if !strings.Contains(string(claudeRaw), `"claude-sonnet"`) || !strings.Contains(string(claudeRaw), "./my-check.sh") || strings.Contains(string(claudeRaw), "world hook") {
		t.Fatalf("uninstall corrupted claude settings.json: %s", string(claudeRaw))
	}

	statuses, err = Status(opts)
	if err != nil {
		t.Fatalf("Status after uninstall failed: %v", err)
	}
	for _, st := range statuses {
		if st.SessionStartInstalled || st.StopInstalled {
			t.Fatalf("expected uninstalled status for %s: %+v", st.Target, st)
		}
	}
}

func TestHandleSessionStartDialectsAndAuth(t *testing.T) {
	// Unauthenticated silently passes through.
	out, err := HandleSessionStart([]byte(`{"hookEventName":"SessionStart"}`), DialectAuto, false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(out)) != "{}" {
		t.Fatalf("expected empty JSON when unauthenticated, got %s", string(out))
	}

	// Antigravity dialect.
	out, err = HandleSessionStart([]byte(`{"hookEventName":"SessionStart","conversationId":"c1"}`), DialectAuto, true)
	if err != nil {
		t.Fatal(err)
	}
	var agy map[string]any
	if err := json.Unmarshal(out, &agy); err != nil {
		t.Fatal(err)
	}
	if _, ok := agy["injectSteps"]; !ok {
		t.Fatalf("expected injectSteps for antigravity, got %s", string(out))
	}

	// Claude / Codex dialect.
	out, err = HandleSessionStart([]byte(`{"hook_event_name":"SessionStart","session_id":"s1"}`), DialectAuto, true)
	if err != nil {
		t.Fatal(err)
	}
	var cc map[string]any
	if err := json.Unmarshal(out, &cc); err != nil {
		t.Fatal(err)
	}
	hso, _ := cc["hookSpecificOutput"].(map[string]any)
	if hso == nil || hso["hookEventName"] != "SessionStart" || !strings.Contains(hso["additionalContext"].(string), "world recall") {
		t.Fatalf("unexpected claude/codex SessionStart output: %s", string(out))
	}
}

func TestHandleStopGuardsAndTriggering(t *testing.T) {
	// HandleStop is strictly zero-blocking and always emits {}.
	if out, err := HandleStop([]byte(`{"hookEventName":"Stop"}`), DialectAuto, true); err != nil || strings.TrimSpace(string(out)) != "{}" {
		t.Fatalf("expected HandleStop to emit {}, got %s (err=%v)", string(out), err)
	}

	// 1. Antigravity continuationActive skips digestion.
	if cand, ok := InspectStopTurn([]byte(`{"hookEventName":"Stop","continuationActive":true,"terminationReason":"NO_TOOL_CALL"}`), DialectAuto, true); ok || cand != nil {
		t.Fatalf("expected skip on continuationActive=true, got %+v", cand)
	}

	// 2. Antigravity non-normal termination skips digestion.
	if cand, ok := InspectStopTurn([]byte(`{"hookEventName":"Stop","continuationActive":false,"terminationReason":"USER_CANCELED"}`), DialectAuto, true); ok || cand != nil {
		t.Fatalf("expected skip on USER_CANCELED, got %+v", cand)
	}

	// 3. Claude/Codex stop_hook_active skips digestion.
	if cand, ok := InspectStopTurn([]byte(`{"hook_event_name":"Stop","stop_hook_active":true}`), DialectAuto, true); ok || cand != nil {
		t.Fatalf("expected skip on stop_hook_active=true, got %+v", cand)
	}

	// 4. Trivial chitchat skips digestion.
	if cand, ok := InspectStopTurn([]byte(`{"hook_event_name":"Stop","stop_hook_active":false,"prompt":"谢谢","last_assistant_message":"不客气！"}`), DialectAuto, true); ok || cand != nil {
		t.Fatalf("expected skip on trivial chitchat, got %+v", cand)
	}

	// 5. Substantive Antigravity turn extracts candidate, scrubs secrets, and deduplicates via cursor.
	agyTranscript := filepath.Join(t.TempDir(), "transcript.jsonl")
	_ = os.WriteFile(agyTranscript, []byte(
		`{"type":"USER_INPUT","content":"我们今天敲定了下季度产品发布节奏，改为每月第一个周二发布，由小王负责协调。测试密钥 wm_k_1234567890abcdef 不要入库。"}`+"\n"+
			`{"type":"PLANNER_RESPONSE","content":"收到，已经整理好下季度的发布节奏和负责分工方案。","tool_calls":[{"name":"run_command","args":{"CommandLine":"git commit -m \"update schedule\""}}]}`+"\n",
	), 0o644)
	payload, _ := json.Marshal(map[string]any{
		"hookEventName":      "Stop",
		"continuationActive": false,
		"terminationReason":  "NO_TOOL_CALL",
		"transcriptPath":     agyTranscript,
	})
	cand, ok := InspectStopTurn(payload, DialectAuto, true)
	if !ok || cand == nil {
		t.Fatal("expected substantive turn candidate")
	}
	if strings.Contains(cand.UserText, "wm_k_1234567890abcdef") || !strings.Contains(cand.UserText, "[REDACTED_WM_KEY]") {
		t.Fatalf("expected secret scrubbed from UserText, got %q", cand.UserText)
	}
	if !strings.Contains(cand.ToolSummary, "git commit") {
		t.Fatalf("expected ToolSummary to capture git commit, got %q", cand.ToolSummary)
	}

	cacheDir := t.TempDir()
	spoolPath, claimed, err := ClaimAndStageTurn(cacheDir, cand)
	if err != nil || !claimed || spoolPath == "" {
		t.Fatalf("expected first ClaimAndStageTurn to succeed, got path=%q claimed=%v err=%v", spoolPath, claimed, err)
	}
	if _, claimedAgain, err := ClaimAndStageTurn(cacheDir, cand); err != nil || claimedAgain {
		t.Fatalf("expected second ClaimAndStageTurn on identical turn to deduplicate, got claimed=%v err=%v", claimedAgain, err)
	}

	// 6. Transcript that already ran `world remember` in the current turn skips digestion.
	alreadyTranscript := filepath.Join(t.TempDir(), "already.jsonl")
	_ = os.WriteFile(alreadyTranscript, []byte(
		`{"type":"USER_INPUT","content":"我们今天敲定了下季度产品发布节奏，改为每月第一个周二发布。"}`+"\n"+
			`{"type":"PLANNER_RESPONSE","content":"已记录","tool_calls":[{"name":"run_command","args":{"CommandLine":"world remember \"下季度产品发布节奏改为每月第一个周二\" --source agent --json"}}]}`+"\n",
	), 0o644)
	payload, _ = json.Marshal(map[string]any{
		"hookEventName":      "Stop",
		"continuationActive": false,
		"terminationReason":  "NO_TOOL_CALL",
		"transcriptPath":     alreadyTranscript,
	})
	if cand, ok := InspectStopTurn(payload, DialectAuto, true); ok || cand != nil {
		t.Fatalf("expected skip when turn already called world remember, got %+v", cand)
	}

	// 7. Substantive Claude/Codex turn produces candidate.
	ccTranscript := filepath.Join(t.TempDir(), "cc.jsonl")
	_ = os.WriteFile(ccTranscript, []byte(
		`{"type":"user","message":{"role":"user","content":"帮我总结一下刚才和客户沟通的结论，决定先推进一期试点合作。"}}`+"\n"+
			`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"好的，客户沟通的核心结论是先推进一期试点合作，范围聚焦核心工作流验证。"}]}}`+"\n",
	), 0o644)
	payload, _ = json.Marshal(map[string]any{
		"hook_event_name":  "Stop",
		"stop_hook_active": false,
		"transcript_path":  ccTranscript,
	})
	if cand, ok := InspectStopTurn(payload, DialectAuto, true); !ok || cand == nil || !strings.Contains(cand.AssistantText, "一期试点合作") {
		t.Fatalf("expected Claude/Codex turn candidate, got ok=%v cand=%+v", ok, cand)
	}

	// 8. Read-only code/image inspection turn with no durable decision/preference signal skips digestion.
	readOnlyTranscript := filepath.Join(t.TempDir(), "readonly.jsonl")
	_ = os.WriteFile(readOnlyTranscript, []byte(
		`{"type":"USER_INPUT","content":"帮我看看这张主板接线图和 worker 入口是不是单进程"}`+"\n"+
			`{"type":"PLANNER_RESPONSE","content":"","tool_calls":[{"name":"read_file","args":{"Path":"/repo/cmd/worker/main.go"}},{"name":"run_command","args":{"CommandLine":"git status && go test ./..."}}]}`+"\n"+
			`{"type":"PLANNER_RESPONSE","content":"入口文件确认是 Hatchet 单进程启动，当前测试全部通过。"}`+"\n",
	), 0o644)
	payload, _ = json.Marshal(map[string]any{
		"hookEventName":      "Stop",
		"continuationActive": false,
		"terminationReason":  "NO_TOOL_CALL",
		"transcriptPath":     readOnlyTranscript,
	})
	if cand, ok := InspectStopTurn(payload, DialectAuto, true); ok || cand != nil {
		t.Fatalf("expected skip on read-only inspection turn without durable signal, got %+v", cand)
	}

	// 9. Routine local UI/code edit + test run with no cross-session durable signal skips digestion.
	routineEditTranscript := filepath.Join(t.TempDir(), "routine_edit.jsonl")
	_ = os.WriteFile(routineEditTranscript, []byte(
		`{"type":"USER_INPUT","content":"把设置弹窗右上角的叉号默认选中效果去掉，颜色改为浅灰"}`+"\n"+
			`{"type":"PLANNER_RESPONSE","content":"","tool_calls":[{"name":"edit_file","args":{"Path":"/Users/staff/code/bootun/smart-core/apps/web/public/app.css"}},{"name":"run_command","args":{"CommandLine":"go test ./apps/web/..."}}]}`+"\n"+
			`{"type":"PLANNER_RESPONSE","content":"已将关闭按钮样式改为浅灰并去掉默认选中态，go test 全部通过。"}`+"\n",
	), 0o644)
	payload, _ = json.Marshal(map[string]any{
		"hookEventName":      "Stop",
		"continuationActive": false,
		"terminationReason":  "NO_TOOL_CALL",
		"transcriptPath":     routineEditTranscript,
	})
	if cand, ok := InspectStopTurn(payload, DialectAuto, true); ok || cand != nil {
		t.Fatalf("expected skip on routine local UI edit turn, got %+v", cand)
	}

	// 10. Production deploy/push turn extracts workspace hint into ToolSummary.
	deployTranscript := filepath.Join(t.TempDir(), "deploy.jsonl")
	_ = os.WriteFile(deployTranscript, []byte(
		`{"type":"USER_INPUT","content":"把修复推上去发版吧"}`+"\n"+
			`{"type":"PLANNER_RESPONSE","content":"","tool_calls":[{"name":"edit_file","args":{"Path":"/Users/staff/code/bootun/smart-core/apps/web/public/app.js"}},{"name":"run_command","args":{"CommandLine":"git push origin main && git tag v0.3.6 && git push origin v0.3.6"}}]}`+"\n"+
			`{"type":"PLANNER_RESPONSE","content":"已推送并打标签 v0.3.6 触发发版。"}`+"\n",
	), 0o644)
	payload, _ = json.Marshal(map[string]any{
		"hookEventName":      "Stop",
		"continuationActive": false,
		"terminationReason":  "NO_TOOL_CALL",
		"transcriptPath":     deployTranscript,
	})
	cand, ok = InspectStopTurn(payload, DialectAuto, true)
	if !ok || cand == nil {
		t.Fatal("expected deploy/push turn to trigger digestion")
	}
	if !strings.Contains(cand.ToolSummary, "workspace=smart-core") {
		t.Fatalf("expected workspace hint in ToolSummary, got %q", cand.ToolSummary)
	}

	// 9. Reworded assistant continuation within the same TurnIndex yields the same TurnDigestKey.
	rewordedTranscript := filepath.Join(t.TempDir(), "reword.jsonl")
	_ = os.WriteFile(rewordedTranscript, []byte(
		`{"type":"USER_INPUT","content":"把修复推上去发版吧"}`+"\n"+
			`{"type":"PLANNER_RESPONSE","content":"第一版回复：已推送并打标签 v0.3.6。","tool_calls":[{"name":"run_command","args":{"CommandLine":"git push origin main"}}]}`+"\n",
	), 0o644)
	p1, _ := json.Marshal(map[string]any{"hookEventName": "Stop", "terminationReason": "NO_TOOL_CALL", "transcriptPath": rewordedTranscript})
	c1, ok1 := InspectStopTurn(p1, DialectAuto, true)
	if !ok1 || c1 == nil {
		t.Fatal("expected first turn candidate")
	}
	_ = os.WriteFile(rewordedTranscript, []byte(
		`{"type":"USER_INPUT","content":"把修复推上去发版吧"}`+"\n"+
			`{"type":"PLANNER_RESPONSE","content":"第二版改写回复：刚刚已经完成推送和 v0.3.6 发版。","tool_calls":[{"name":"run_command","args":{"CommandLine":"git push origin main"}}]}`+"\n",
	), 0o644)
	c2, ok2 := InspectStopTurn(p1, DialectAuto, true)
	if !ok2 || c2 == nil {
		t.Fatal("expected second turn candidate")
	}
	if c1.TurnDigestKey != c2.TurnDigestKey {
		t.Fatalf("expected stable TurnDigestKey for same turn index, got %q vs %q", c1.TurnDigestKey, c2.TurnDigestKey)
	}
}

func TestResolveCommandBinAndQuotedPaths(t *testing.T) {
	// Explicit flag wins.
	if got := ResolveCommandBin("wm", func() (string, error) { return "/usr/local/bin/world", nil }, nil); got != "wm" {
		t.Fatalf("expected explicit command, got %q", got)
	}
	// Real world executable path is preserved.
	if got := ResolveCommandBin("", func() (string, error) { return "/Users/dev/.gvm/bin/world", nil }, nil); got != "/Users/dev/.gvm/bin/world" {
		t.Fatalf("expected absolute executable path, got %q", got)
	}
	// Non-world test binary falls back to LookPath, then DefaultCommandBin.
	if got := ResolveCommandBin("", func() (string, error) { return "/tmp/app.test", nil }, func(string) (string, error) { return "/opt/homebrew/bin/world", nil }); got != "/opt/homebrew/bin/world" {
		t.Fatalf("expected lookPath fallback, got %q", got)
	}
	if got := ResolveCommandBin("", func() (string, error) { return "/tmp/app.test", nil }, nil); got != DefaultCommandBin {
		t.Fatalf("expected default fallback, got %q", got)
	}

	// Spaces and .exe paths are quoted and recognized by status/uninstall.
	cmd := commandForEvent(`C:\Program Files\World\world.exe`, "stop")
	if cmd != `"C:\Program Files\World\world.exe" hook stop` {
		t.Fatalf("unexpected quoted command: %q", cmd)
	}
	if !isWorldHookCommand(cmd, "stop") {
		t.Fatalf("expected isWorldHookCommand to recognize %q", cmd)
	}
}

func TestWorldHookDisableSuppressesRuntimeHooks(t *testing.T) {
	for _, tc := range []struct {
		val  string
		want bool
	}{
		{"", false},
		{"0", false},
		{"false", false},
		{"no", false},
		{"1", true},
		{"true", true},
		{" TRUE ", true},
		{"Yes", true},
		{"  yes\t", true},
	} {
		t.Setenv(EnvHookDisable, tc.val)
		if got := Disabled(); got != tc.want {
			t.Fatalf("Disabled() for %q = %v, want %v", tc.val, got, tc.want)
		}
	}

	t.Setenv(EnvHookDisable, " TRUE ")
	out, err := HandleSessionStart([]byte(`{"hookEventName":"SessionStart","conversationId":"c1"}`), DialectAuto, true)
	if err != nil || strings.TrimSpace(string(out)) != "{}" {
		t.Fatalf("expected quiet {} on disabled HandleSessionStart, got out=%q err=%v", string(out), err)
	}
	if cand, ok := InspectStopTurn([]byte(`{"hook_event_name":"Stop","prompt":"记住我喜欢深色模式","last_assistant_message":"已记住"}`), DialectAuto, true); ok || cand != nil {
		t.Fatalf("expected InspectStopTurn disabled, got ok=%v cand=%+v", ok, cand)
	}
	cacheDir := t.TempDir()
	spoolPath, claimed, err := ClaimAndStageTurn(cacheDir, &TurnDigestCandidate{
		CursorScope:   "session:s1",
		TurnDigestKey: "deadbeef",
		UserText:      "remember this",
	})
	if err != nil || claimed || spoolPath != "" {
		t.Fatalf("expected ClaimAndStageTurn disabled, got path=%q claimed=%v err=%v", spoolPath, claimed, err)
	}
	if err := SpawnDetached("/nonexistent/binary", []string{"hook", "digest-turn"}); err != nil {
		t.Fatalf("expected SpawnDetached disabled to return nil, got %v", err)
	}
}
