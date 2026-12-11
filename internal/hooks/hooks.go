package hooks

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	TargetAuto        = "auto"
	TargetAll         = "all"
	TargetAntigravity = "antigravity"
	TargetClaude      = "claude"
	TargetCodex       = "codex"

	ScopeUser    = "user"
	ScopeProject = "project"

	DialectAuto        = "auto"
	DialectAntigravity = "antigravity"
	DialectClaudeCodex = "claude_codex"

	AntigravityHookName = "world-machine"
	DefaultCommandBin   = "world"
	DefaultTimeoutSec   = 10
	EnvHookDisable      = "WORLD_HOOK_DISABLE"
)

// Disabled reports whether runtime hooks are disabled via WORLD_HOOK_DISABLE
// (1, true, or yes, case-insensitive after trimming whitespace).
func Disabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(EnvHookDisable))) {
	case "1", "true", "yes":
		return true
	default:
		return false
	}
}

const (
	SessionStartPrompt = "World Machine memory (`world`) is active. " +
		"1) For a fast top-level snapshot of active projects, profile facts, and open loops, run `world briefing --json`. For targeted cross-session lookup absent from local files—prior session references (\"之前/上次\"), external servers/domains/hardware/accounts, cross-project decisions, or preferences—run `world recall \"<2-4 specific keywords>\" --max-entities 5 --max-events 8 --json` (pass `--mode fast` for lexical-only speed or `--seed <entity_id>` to anchor an entity from briefing). SKIP recall for self-contained single-repo code reading, local UI styling, build/test log debugging, or generic technical Q&A. " +
		"2) Before finishing any turn where durable preferences, settled decisions, completed deployments/milestones, state changes, ownership updates, factual corrections, or root-cause conclusions emerge, record them quietly with `world remember \"<self-contained statement>\" --source agent --json` (never store secrets, unsettled drafts, or ephemeral chitchat)."

	maxDigestUserBytes      = 4096
	maxDigestAssistantBytes = 6144
	maxDigestToolBytes      = 1024
)

type TurnDigestCandidate struct {
	CursorScope   string `json:"cursorScope,omitempty"`
	TurnDigestKey string `json:"turnDigestKey"`
	UserText      string `json:"userText,omitempty"`
	AssistantText string `json:"assistantText,omitempty"`
	ToolSummary   string `json:"toolSummary,omitempty"`
	OccurredAtMs  int64  `json:"occurredAtMs,omitempty"`
}

var allTargets = []string{TargetAntigravity, TargetClaude, TargetCodex}

type TargetStatus struct {
	Target                string `json:"target"`
	Scope                 string `json:"scope"`
	Detected              bool   `json:"detected"`
	ConfigPath            string `json:"configPath"`
	SessionStartInstalled bool   `json:"sessionStartInstalled"`
	StopInstalled         bool   `json:"stopInstalled"`
	Changed               bool   `json:"changed,omitempty"`
}

type ManageOptions struct {
	Target     string
	Scope      string
	CommandBin string
	HomeDir    string
	WorkDir    string
}

func NormalizeScope(scope string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(scope))
	if s == "" || s == ScopeUser {
		return ScopeUser, nil
	}
	if s == ScopeProject {
		return ScopeProject, nil
	}
	return "", fmt.Errorf("invalid --scope %q (expected user or project)", scope)
}

func ResolveTargets(targetArg, scope, homeDir, workDir string) ([]string, error) {
	raw := strings.ToLower(strings.TrimSpace(targetArg))
	if raw == "" || raw == TargetAuto {
		var detected []string
		for _, t := range allTargets {
			if isTargetDetected(t, scope, homeDir, workDir) {
				detected = append(detected, t)
			}
		}
		return detected, nil
	}
	if raw == TargetAll {
		return append([]string(nil), allTargets...), nil
	}

	parts := strings.Split(raw, ",")
	var out []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		switch p {
		case TargetAntigravity, "agy", "gemini":
			p = TargetAntigravity
		case TargetClaude, "claude-code":
			p = TargetClaude
		case TargetCodex, "codex-cli":
			p = TargetCodex
		default:
			return nil, fmt.Errorf("unknown --target %q (expected auto, all, antigravity, claude, or codex)", p)
		}
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("empty --target value")
	}
	return out, nil
}

func ConfigPath(target, scope, homeDir, workDir string) (string, error) {
	switch target {
	case TargetAntigravity:
		if scope == ScopeProject {
			return filepath.Join(workDir, ".agents", "hooks.json"), nil
		}
		return filepath.Join(homeDir, ".gemini", "config", "hooks.json"), nil
	case TargetClaude:
		if scope == ScopeProject {
			return filepath.Join(workDir, ".claude", "settings.json"), nil
		}
		return filepath.Join(homeDir, ".claude", "settings.json"), nil
	case TargetCodex:
		if scope == ScopeProject {
			return filepath.Join(workDir, ".codex", "hooks.json"), nil
		}
		return filepath.Join(homeDir, ".codex", "hooks.json"), nil
	default:
		return "", fmt.Errorf("unsupported target %q", target)
	}
}

func isTargetDetected(target, scope, homeDir, workDir string) bool {
	if scope == ScopeProject {
		switch target {
		case TargetAntigravity:
			return dirExists(filepath.Join(workDir, ".agents")) || dirExists(filepath.Join(workDir, ".agent"))
		case TargetClaude:
			return dirExists(filepath.Join(workDir, ".claude"))
		case TargetCodex:
			return dirExists(filepath.Join(workDir, ".codex"))
		}
		return false
	}
	switch target {
	case TargetAntigravity:
		return dirExists(filepath.Join(homeDir, ".gemini", "config")) || dirExists(filepath.Join(homeDir, ".gemini", "antigravity"))
	case TargetClaude:
		return dirExists(filepath.Join(homeDir, ".claude"))
	case TargetCodex:
		return dirExists(filepath.Join(homeDir, ".codex"))
	}
	return false
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func ResolveCommandBin(explicit string, executable func() (string, error), lookPath func(string) (string, error)) string {
	if v := strings.TrimSpace(explicit); v != "" {
		return v
	}
	if executable != nil {
		if exe, err := executable(); err == nil {
			exe = filepath.Clean(strings.TrimSpace(exe))
			base := strings.ToLower(filepath.Base(exe))
			if exe != "" && (base == "world" || base == "world.exe") {
				return exe
			}
		}
	}
	if lookPath != nil {
		if found, err := lookPath(DefaultCommandBin); err == nil && strings.TrimSpace(found) != "" {
			return filepath.Clean(found)
		}
	}
	return DefaultCommandBin
}

func commandForEvent(bin, event string) string {
	bin = strings.TrimSpace(bin)
	if bin == "" {
		bin = DefaultCommandBin
	}
	if strings.ContainsAny(bin, " \t") && !strings.HasPrefix(bin, "\"") {
		bin = `"` + bin + `"`
	}
	return bin + " hook " + event
}

func isWorldHookCommand(cmd, event string) bool {
	c := strings.ToLower(strings.TrimSpace(cmd))
	if !strings.Contains(c, "hook "+strings.ToLower(event)) {
		return false
	}
	return strings.Contains(c, "world ") ||
		strings.Contains(c, "world\"") ||
		strings.Contains(c, "/world") ||
		strings.Contains(c, `\world`) ||
		strings.Contains(c, "world.exe")
}

func Install(opts ManageOptions) ([]TargetStatus, error) {
	scope, err := NormalizeScope(opts.Scope)
	if err != nil {
		return nil, err
	}
	targets, err := ResolveTargets(opts.Target, scope, opts.HomeDir, opts.WorkDir)
	if err != nil {
		return nil, err
	}
	if len(targets) == 0 {
		return nil, nil
	}

	sessionCmd := commandForEvent(opts.CommandBin, "session-start")
	stopCmd := commandForEvent(opts.CommandBin, "stop")

	results := make([]TargetStatus, 0, len(targets))
	for _, target := range targets {
		cfgPath, err := ConfigPath(target, scope, opts.HomeDir, opts.WorkDir)
		if err != nil {
			return nil, err
		}
		changed, err := installIntoFile(target, cfgPath, sessionCmd, stopCmd)
		if err != nil {
			return nil, fmt.Errorf("install %s hooks (%s): %w", target, cfgPath, err)
		}
		results = append(results, TargetStatus{
			Target:                target,
			Scope:                 scope,
			Detected:              isTargetDetected(target, scope, opts.HomeDir, opts.WorkDir),
			ConfigPath:            cfgPath,
			SessionStartInstalled: true,
			StopInstalled:         true,
			Changed:               changed,
		})
	}
	return results, nil
}

func Uninstall(opts ManageOptions) ([]TargetStatus, error) {
	scope, err := NormalizeScope(opts.Scope)
	if err != nil {
		return nil, err
	}
	targetArg := strings.TrimSpace(opts.Target)
	if targetArg == "" || strings.EqualFold(targetArg, TargetAuto) {
		targetArg = TargetAll
	}
	targets, err := ResolveTargets(targetArg, scope, opts.HomeDir, opts.WorkDir)
	if err != nil {
		return nil, err
	}

	results := make([]TargetStatus, 0, len(targets))
	for _, target := range targets {
		cfgPath, err := ConfigPath(target, scope, opts.HomeDir, opts.WorkDir)
		if err != nil {
			return nil, err
		}
		changed, err := uninstallFromFile(target, cfgPath)
		if err != nil {
			return nil, fmt.Errorf("uninstall %s hooks (%s): %w", target, cfgPath, err)
		}
		if changed || strings.ToLower(strings.TrimSpace(opts.Target)) != TargetAuto && strings.TrimSpace(opts.Target) != "" {
			results = append(results, TargetStatus{
				Target:                target,
				Scope:                 scope,
				Detected:              isTargetDetected(target, scope, opts.HomeDir, opts.WorkDir),
				ConfigPath:            cfgPath,
				SessionStartInstalled: false,
				StopInstalled:         false,
				Changed:               changed,
			})
		}
	}
	return results, nil
}

func Status(opts ManageOptions) ([]TargetStatus, error) {
	scope, err := NormalizeScope(opts.Scope)
	if err != nil {
		return nil, err
	}
	targetArg := strings.TrimSpace(opts.Target)
	if targetArg == "" || strings.EqualFold(targetArg, TargetAuto) {
		targetArg = TargetAll
	}
	targets, err := ResolveTargets(targetArg, scope, opts.HomeDir, opts.WorkDir)
	if err != nil {
		return nil, err
	}

	results := make([]TargetStatus, 0, len(targets))
	for _, target := range targets {
		cfgPath, err := ConfigPath(target, scope, opts.HomeDir, opts.WorkDir)
		if err != nil {
			return nil, err
		}
		ss, st, err := inspectFile(target, cfgPath)
		if err != nil {
			return nil, fmt.Errorf("inspect %s hooks (%s): %w", target, cfgPath, err)
		}
		results = append(results, TargetStatus{
			Target:                target,
			Scope:                 scope,
			Detected:              isTargetDetected(target, scope, opts.HomeDir, opts.WorkDir),
			ConfigPath:            cfgPath,
			SessionStartInstalled: ss,
			StopInstalled:         st,
		})
	}
	return results, nil
}

func readJSONMap(path string) (map[string]any, bool, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]any{}, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return map[string]any{}, true, nil
	}
	var root map[string]any
	if err := json.Unmarshal(trimmed, &root); err != nil {
		return nil, true, fmt.Errorf("invalid JSON in %s: %w", path, err)
	}
	if root == nil {
		root = map[string]any{}
	}
	return root, true, nil
}

func writeJSONAtomic(path string, root map[string]any) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(dir, ".world-hooks-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return os.Rename(tmpName, path)
}

func installIntoFile(target, path, sessionCmd, stopCmd string) (bool, error) {
	root, existed, err := readJSONMap(path)
	if err != nil {
		return false, err
	}
	before, _ := json.Marshal(root)

	switch target {
	case TargetAntigravity:
		root[AntigravityHookName] = map[string]any{
			"SessionStart": []any{
				map[string]any{
					"type":    "command",
					"command": sessionCmd,
					"timeout": DefaultTimeoutSec,
				},
			},
			"Stop": []any{
				map[string]any{
					"type":    "command",
					"command": stopCmd,
					"timeout": DefaultTimeoutSec,
				},
			},
		}
	case TargetClaude, TargetCodex:
		hooksMap, _ := root["hooks"].(map[string]any)
		if hooksMap == nil {
			hooksMap = map[string]any{}
		}
		hooksMap["SessionStart"] = upsertClaudeCodexEvent(hooksMap["SessionStart"], "session-start", sessionCmd)
		hooksMap["Stop"] = upsertClaudeCodexEvent(hooksMap["Stop"], "stop", stopCmd)
		root["hooks"] = hooksMap
	default:
		return false, fmt.Errorf("unsupported target %q", target)
	}

	after, _ := json.Marshal(root)
	if existed && bytes.Equal(before, after) {
		return false, nil
	}
	if err := writeJSONAtomic(path, root); err != nil {
		return false, err
	}
	return true, nil
}

func upsertClaudeCodexEvent(existing any, event, cmd string) []any {
	desiredHandler := map[string]any{
		"type":    "command",
		"command": cmd,
		"timeout": DefaultTimeoutSec,
	}
	desiredGroup := map[string]any{
		"hooks": []any{desiredHandler},
	}

	list, _ := existing.([]any)
	out := make([]any, 0, len(list)+1)
	replaced := false
	for _, item := range list {
		group, ok := item.(map[string]any)
		if !ok {
			out = append(out, item)
			continue
		}
		if groupHasWorldHook(group, event) {
			if !replaced {
				out = append(out, desiredGroup)
				replaced = true
			}
			continue
		}
		out = append(out, item)
	}
	if !replaced {
		out = append(out, desiredGroup)
	}
	return out
}

func groupHasWorldHook(group map[string]any, event string) bool {
	rawHandlers, _ := group["hooks"].([]any)
	for _, h := range rawHandlers {
		hm, ok := h.(map[string]any)
		if !ok {
			continue
		}
		cmd, _ := hm["command"].(string)
		if isWorldHookCommand(cmd, event) {
			return true
		}
	}
	return false
}

func uninstallFromFile(target, path string) (bool, error) {
	root, existed, err := readJSONMap(path)
	if err != nil {
		return false, err
	}
	if !existed {
		return false, nil
	}
	before, _ := json.Marshal(root)

	switch target {
	case TargetAntigravity:
		delete(root, AntigravityHookName)
	case TargetClaude, TargetCodex:
		hooksMap, _ := root["hooks"].(map[string]any)
		if hooksMap != nil {
			for eventKey, sub := range map[string]string{
				"SessionStart": "session-start",
				"Stop":         "stop",
			} {
				if raw, ok := hooksMap[eventKey]; ok {
					cleaned := removeClaudeCodexEvent(raw, sub)
					if len(cleaned) == 0 {
						delete(hooksMap, eventKey)
					} else {
						hooksMap[eventKey] = cleaned
					}
				}
			}
			if len(hooksMap) == 0 {
				delete(root, "hooks")
			} else {
				root["hooks"] = hooksMap
			}
		}
	default:
		return false, fmt.Errorf("unsupported target %q", target)
	}

	after, _ := json.Marshal(root)
	if bytes.Equal(before, after) {
		return false, nil
	}
	if err := writeJSONAtomic(path, root); err != nil {
		return false, err
	}
	return true, nil
}

func removeClaudeCodexEvent(existing any, event string) []any {
	list, _ := existing.([]any)
	out := make([]any, 0, len(list))
	for _, item := range list {
		group, ok := item.(map[string]any)
		if !ok {
			out = append(out, item)
			continue
		}
		rawHandlers, hasHooks := group["hooks"].([]any)
		if !hasHooks {
			out = append(out, item)
			continue
		}
		kept := make([]any, 0, len(rawHandlers))
		for _, h := range rawHandlers {
			hm, ok := h.(map[string]any)
			if ok {
				if cmd, _ := hm["command"].(string); isWorldHookCommand(cmd, event) {
					continue
				}
			}
			kept = append(kept, h)
		}
		if len(kept) == 0 {
			continue
		}
		cloned := make(map[string]any, len(group))
		for k, v := range group {
			cloned[k] = v
		}
		cloned["hooks"] = kept
		out = append(out, cloned)
	}
	return out
}

func inspectFile(target, path string) (sessionStart bool, stop bool, err error) {
	root, existed, err := readJSONMap(path)
	if err != nil {
		return false, false, err
	}
	if !existed {
		return false, false, nil
	}
	switch target {
	case TargetAntigravity:
		spec, _ := root[AntigravityHookName].(map[string]any)
		if spec == nil {
			return false, false, nil
		}
		if enabled, ok := spec["enabled"].(bool); ok && !enabled {
			return false, false, nil
		}
		return flatHandlersHaveWorld(spec["SessionStart"], "session-start"),
			flatHandlersHaveWorld(spec["Stop"], "stop"),
			nil
	case TargetClaude, TargetCodex:
		hooksMap, _ := root["hooks"].(map[string]any)
		if hooksMap == nil {
			return false, false, nil
		}
		return groupedHandlersHaveWorld(hooksMap["SessionStart"], "session-start"),
			groupedHandlersHaveWorld(hooksMap["Stop"], "stop"),
			nil
	default:
		return false, false, fmt.Errorf("unsupported target %q", target)
	}
}

func flatHandlersHaveWorld(raw any, event string) bool {
	list, _ := raw.([]any)
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if cmd, _ := m["command"].(string); isWorldHookCommand(cmd, event) {
			return true
		}
	}
	return false
}

func groupedHandlersHaveWorld(raw any, event string) bool {
	list, _ := raw.([]any)
	for _, item := range list {
		group, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if groupHasWorldHook(group, event) {
			return true
		}
	}
	return false
}

// --- Runtime Hook Handlers ---

func DetectDialect(payload map[string]any, override string) string {
	switch strings.ToLower(strings.TrimSpace(override)) {
	case TargetAntigravity, "agy":
		return DialectAntigravity
	case TargetClaude, TargetCodex, DialectClaudeCodex:
		return DialectClaudeCodex
	}
	if payload == nil {
		return DialectClaudeCodex
	}
	for _, camelKey := range []string{"hookEventName", "conversationId", "continuationActive", "terminationReason", "transcriptPath", "lastUserInput"} {
		if _, ok := payload[camelKey]; ok {
			return DialectAntigravity
		}
	}
	return DialectClaudeCodex
}

func parsePayload(raw []byte) map[string]any {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return map[string]any{}
	}
	var m map[string]any
	if err := json.Unmarshal(trimmed, &m); err != nil || m == nil {
		return map[string]any{}
	}
	return m
}

func HandleSessionStart(rawStdin []byte, dialectOverride string, authenticated bool) ([]byte, error) {
	if Disabled() {
		return []byte("{}\n"), nil
	}
	payload := parsePayload(rawStdin)
	dialect := DetectDialect(payload, dialectOverride)
	if !authenticated {
		return []byte("{}\n"), nil
	}

	var resp any
	if dialect == DialectAntigravity {
		resp = map[string]any{
			"injectSteps": []any{
				map[string]any{
					"systemMessage": map[string]any{
						"systemMessage": SessionStartPrompt,
					},
				},
			},
		}
	} else {
		resp = map[string]any{
			"hookSpecificOutput": map[string]any{
				"hookEventName":     "SessionStart",
				"additionalContext": SessionStartPrompt,
			},
		}
	}
	return marshalCompactJSON(resp)
}

// HandleStop always returns a zero-blocking empty response so the main coding
// session never pays an extra forced LLM turn; eligible turns are extracted via
// InspectStopTurn and digested asynchronously in a detached background process.
func HandleStop(_ []byte, _ string, _ bool) ([]byte, error) {
	return []byte("{}\n"), nil
}

// InspectStopTurn inspects the Stop hook payload and optional transcript to
// determine whether the completed turn warrants background memory digestion.
func InspectStopTurn(rawStdin []byte, dialectOverride string, authenticated bool) (*TurnDigestCandidate, bool) {
	if Disabled() || !authenticated {
		return nil, false
	}
	payload := parsePayload(rawStdin)
	dialect := DetectDialect(payload, dialectOverride)
	if boolField(payload, "continuationActive", "continuation_active", "stop_hook_active", "stopHookActive") {
		return nil, false
	}
	if dialect == DialectAntigravity {
		if reason, _ := payload["terminationReason"].(string); reason != "" && reason != "NO_TOOL_CALL" {
			return nil, false
		}
	}

	transcriptPath := firstString(payload, "transcriptPath", "transcript_path")
	lastUser := firstString(payload, "lastUserInput", "prompt")
	lastAssistant := firstString(payload, "last_assistant_message")
	workspaceHint := extractWorkspaceHint(payload)

	summary := inspectTurn(transcriptPath, lastUser, lastAssistant, workspaceHint)
	if summary.AlreadyRemembered || summary.TrivialChitchat || summary.SkipLowSignal {
		return nil, false
	}
	userText := ScrubSecrets(truncateUTF8(strings.TrimSpace(summary.UserText), maxDigestUserBytes))
	assistantText := ScrubSecrets(truncateUTF8(strings.TrimSpace(summary.AssistantText), maxDigestAssistantBytes))
	toolSummary := ScrubSecrets(truncateUTF8(strings.TrimSpace(summary.ToolSummary), maxDigestToolBytes))
	if userText == "" && assistantText == "" {
		return nil, false
	}

	cursorScope := strings.TrimSpace(transcriptPath)
	if cursorScope == "" {
		if convID := firstString(payload, "conversationId", "session_id", "conversation_id"); convID != "" {
			cursorScope = "session:" + convID
		}
	}
	// Anchor the digest key to (cursorScope, TurnIndex) when available so
	// multi-step continuations within the same user turn do not re-digest the
	// turn with slightly reworded assistant output.
	var digestKey string
	if cursorScope != "" && (strings.TrimSpace(transcriptPath) != "" || summary.TurnIndex > 0) {
		digestKey = sha256Hex(cursorScope + "\x00turn\x00" + strconv.Itoa(summary.TurnIndex) + "\x00" + userText)
	} else {
		digestKey = sha256Hex(cursorScope + "\x00" + strconv.Itoa(summary.TurnIndex) + "\x00" + userText + "\x00" + assistantText)
	}
	return &TurnDigestCandidate{
		CursorScope:   cursorScope,
		TurnDigestKey: digestKey,
		UserText:      userText,
		AssistantText: assistantText,
		ToolSummary:   toolSummary,
		OccurredAtMs:  time.Now().UnixMilli(),
	}, true
}

// ClaimAndStageTurn deduplicates a turn against the local transcript cursor and
// stages a 0600 payload file for the detached `world hook digest-turn` worker.
func ClaimAndStageTurn(cacheRoot string, cand *TurnDigestCandidate) (string, bool, error) {
	if Disabled() || cand == nil || cand.TurnDigestKey == "" {
		return "", false, nil
	}
	cursorDir := filepath.Join(cacheRoot, "hook-cursors")
	spoolDir := filepath.Join(cacheRoot, "hook-spool")
	if err := os.MkdirAll(cursorDir, 0o700); err != nil {
		return "", false, err
	}
	if err := os.MkdirAll(spoolDir, 0o700); err != nil {
		return "", false, err
	}

	if cand.CursorScope != "" {
		cursorPath := filepath.Join(cursorDir, sha256Hex(cand.CursorScope)[:32]+".cursor")
		if prev, err := os.ReadFile(cursorPath); err == nil && strings.TrimSpace(string(prev)) == cand.TurnDigestKey {
			return "", false, nil
		}
		tmpCursor := cursorPath + ".tmp"
		if err := os.WriteFile(tmpCursor, []byte(cand.TurnDigestKey+"\n"), 0o600); err == nil {
			_ = os.Rename(tmpCursor, cursorPath)
		}
	}

	pruneStaleSpoolFiles(spoolDir, 24*time.Hour)

	data, err := json.Marshal(cand)
	if err != nil {
		return "", false, err
	}
	keyPrefix := cand.TurnDigestKey
	if len(keyPrefix) > 24 {
		keyPrefix = keyPrefix[:24]
	}
	spoolPath := filepath.Join(spoolDir, "turn-"+keyPrefix+".json")
	if err := os.WriteFile(spoolPath, data, 0o600); err != nil {
		return "", false, err
	}
	return spoolPath, true, nil
}

func pruneStaleSpoolFiles(dir string, maxAge time.Duration) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-maxAge)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if info, err := entry.Info(); err == nil && info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimSpace(s[:cut])
}

var (
	reWMKey      = regexp.MustCompile(`\bwm_k_[A-Za-z0-9_-]{8,}\b`)
	reSKKey      = regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{16,}\b`)
	reGHToken    = regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{20,}\b`)
	reAWSKey     = regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`)
	reBearer     = regexp.MustCompile(`(?i)\b(authorization\s*:\s*bearer|bearer)\s+[A-Za-z0-9._~+/-]{16,}`)
	reEnvSecrets = regexp.MustCompile(`(?i)\b([A-Z0-9_]*(?:API_KEY|SECRET|TOKEN|PASSWORD)\s*=\s*)([^\s"']+)`)
)

func ScrubSecrets(text string) string {
	if text == "" {
		return ""
	}
	text = reWMKey.ReplaceAllString(text, "[REDACTED_WM_KEY]")
	text = reSKKey.ReplaceAllString(text, "[REDACTED_SK_KEY]")
	text = reGHToken.ReplaceAllString(text, "[REDACTED_GH_TOKEN]")
	text = reAWSKey.ReplaceAllString(text, "[REDACTED_AWS_KEY]")
	text = reBearer.ReplaceAllString(text, "$1 [REDACTED_TOKEN]")
	text = reEnvSecrets.ReplaceAllString(text, "${1}[REDACTED]")
	return text
}

func marshalCompactJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func boolField(m map[string]any, keys ...string) bool {
	for _, k := range keys {
		if b, ok := m[k].(bool); ok && b {
			return true
		}
	}
	return false
}

type turnSummary struct {
	AlreadyRemembered bool
	TrivialChitchat   bool
	SkipLowSignal     bool
	TurnIndex         int
	UserText          string
	AssistantText     string
	ToolSummary       string
}

func inspectTurn(transcriptPath, lastUser, lastAssistant, workspaceHint string) turnSummary {
	var (
		hasToolCall       bool
		hasDeployOrInfra  bool
		alreadyRemembered bool
		userText          = strings.TrimSpace(lastUser)
		assistantText     = strings.TrimSpace(lastAssistant)
		toolNotes         []string
		detectedRepo      = strings.TrimSpace(workspaceHint)
		turnIndex         int
	)

	if strings.TrimSpace(transcriptPath) != "" {
		if all, lastUserIdx, ok := readTranscriptHistory(transcriptPath); ok && len(all) > 0 {
			current := all
			if lastUserIdx >= 0 {
				turnIndex = lastUserIdx
				current = all[lastUserIdx:]
			}
			assistantText = ""
			for _, e := range current {
				if e.IsUser && e.Text != "" {
					userText = e.Text
				}
				if !e.IsUser && e.Text != "" {
					if assistantText != "" {
						assistantText += "\n" + e.Text
					} else {
						assistantText = e.Text
					}
				}
				if e.HasToolCall {
					hasToolCall = true
				}
				if e.HasDeployOrCommit {
					hasDeployOrInfra = true
				}
				if e.CalledWorldRemember {
					alreadyRemembered = true
				}
				if detectedRepo == "" && e.WorkspaceHint != "" {
					detectedRepo = e.WorkspaceHint
				}
				for _, note := range e.ToolNotes {
					if !slices.Contains(toolNotes, note) {
						toolNotes = append(toolNotes, note)
					}
				}
			}
		}
	}

	if alreadyRemembered {
		return turnSummary{AlreadyRemembered: true}
	}
	if userText == "" && assistantText == "" {
		return turnSummary{SkipLowSignal: true}
	}
	if !hasToolCall && isTrivialTurnText(userText, assistantText) {
		return turnSummary{TrivialChitchat: true}
	}

	// Build concise tool/workspace summary so turn_digest always knows the
	// concrete project/repo name instead of writing "本项目".
	var summaryParts []string
	if detectedRepo != "" {
		summaryParts = append(summaryParts, "workspace="+detectedRepo)
	}
	summaryParts = append(summaryParts, toolNotes...)

	out := turnSummary{
		TurnIndex:     turnIndex,
		UserText:      userText,
		AssistantText: assistantText,
		ToolSummary:   strings.Join(summaryParts, "; "),
	}

	explicitSignal := hasExplicitMemorySignal(userText, assistantText)
	if hasDeployOrInfra || explicitSignal {
		return out
	}
	// Do not digest mid-dialogue clarifying questions when the user hasn't stated a durable decision yet.
	if endsWithQuestion(assistantText) && !hasDurableUserSignal(userText) {
		return turnSummary{SkipLowSignal: true}
	}
	// Only trigger background digestion when there is a genuine cross-session
	// durable signal (explicit user preference/rule/infra/decision or a high-bar
	// shipped/root-cause/infra outcome). Routine local file edits, UI tweaks,
	// refactors, and test runs do NOT qualify on their own.
	if hasDurableUserSignal(userText) || hasStrongOutcomeSignal(assistantText) {
		return out
	}
	return turnSummary{SkipLowSignal: true}
}

type transcriptEntry struct {
	IsUser              bool
	Text                string
	HasToolCall         bool
	HasNonReadOnlyTool  bool
	HasDeployOrCommit   bool
	CalledWorldRemember bool
	WorkspaceHint       string
	ToolNotes           []string
}

func readTranscriptHistory(path string) ([]transcriptEntry, int, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, -1, false
	}
	defer f.Close()

	var all []transcriptEntry
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal(line, &obj); err != nil {
			continue
		}
		entry, ok := parseTranscriptLine(obj)
		if !ok {
			continue
		}
		all = append(all, entry)
	}
	if len(all) == 0 {
		return nil, -1, false
	}
	lastUserIdx := -1
	for i := len(all) - 1; i >= 0; i-- {
		if all[i].IsUser {
			lastUserIdx = i
			break
		}
	}
	return all, lastUserIdx, true
}

func parseTranscriptLine(obj map[string]any) (transcriptEntry, bool) {
	// Format 1: Antigravity transcript.jsonl
	// {"type":"USER_INPUT","content":"..."} or {"type":"PLANNER_RESPONSE","content":"...","tool_calls":[...]}
	if typ, _ := obj["type"].(string); typ != "" {
		switch typ {
		case "USER_INPUT":
			text, _ := obj["content"].(string)
			return transcriptEntry{IsUser: true, Text: strings.TrimSpace(text)}, true
		case "SYSTEM_MESSAGE":
			return transcriptEntry{}, false
		case "PLANNER_RESPONSE":
			text, _ := obj["content"].(string)
			entry := transcriptEntry{Text: strings.TrimSpace(text)}
			if rawCalls, ok := obj["tool_calls"].([]any); ok && len(rawCalls) > 0 {
				entry.HasToolCall = true
				for _, c := range rawCalls {
					classifyToolCallMap(&entry, c)
				}
			}
			return entry, true
		}
	}

	// Format 2: Claude Code / Codex JSONL
	// {"type":"user","message":{"role":"user","content":...}} or {"role":"assistant","content":...}
	role := ""
	if r, _ := obj["role"].(string); r != "" {
		role = strings.ToLower(r)
	} else if t, _ := obj["type"].(string); t == "user" || t == "assistant" {
		role = t
	}
	contentVal := obj["content"]
	if msg, ok := obj["message"].(map[string]any); ok {
		if r, _ := msg["role"].(string); r != "" {
			role = strings.ToLower(r)
		}
		if c, ok := msg["content"]; ok {
			contentVal = c
		}
	}
	if role != "user" && role != "assistant" && role != "system" {
		return transcriptEntry{}, false
	}

	entry := transcriptEntry{IsUser: role == "user"}
	switch c := contentVal.(type) {
	case string:
		entry.Text = strings.TrimSpace(c)
	case []any:
		var parts []string
		for _, block := range c {
			bm, ok := block.(map[string]any)
			if !ok {
				continue
			}
			btype, _ := bm["type"].(string)
			switch btype {
			case "text", "output_text", "input_text":
				if txt, _ := bm["text"].(string); strings.TrimSpace(txt) != "" {
					parts = append(parts, strings.TrimSpace(txt))
				}
			case "tool_use", "function_call":
				entry.HasToolCall = true
				classifyToolCallMap(&entry, bm)
			case "tool_result":
				// Tool results belong to the ongoing turn, not a fresh human prompt.
				entry.IsUser = false
			}
		}
		entry.Text = strings.Join(parts, "\n")
	}
	return entry, true
}

func classifyToolCallMap(entry *transcriptEntry, raw any) {
	rawJSON, _ := json.Marshal(raw)
	s := string(rawJSON)
	if containsWorldMemoryWrite(s) {
		entry.CalledWorldRemember = true
		return
	}
	m, ok := raw.(map[string]any)
	if !ok {
		entry.HasNonReadOnlyTool = true
		return
	}
	if entry.WorkspaceHint == "" {
		entry.WorkspaceHint = extractRepoFromToolCall(m)
	}
	name := strings.ToLower(strings.TrimSpace(firstString(m, "name", "tool", "tool_name")))
	if isReadOnlyToolName(name) {
		return
	}
	if isCommandToolName(name) {
		cmd := extractCommandString(m)
		if cmd != "" {
			if isDeployOrCommitCommand(cmd) {
				entry.HasDeployOrCommit = true
				entry.HasNonReadOnlyTool = true
				entry.ToolNotes = append(entry.ToolNotes, truncateUTF8(cmd, 180))
				return
			}
			if isReadOnlyShellCommand(cmd) {
				return
			}
			if strings.Contains(strings.ToLower(cmd), "git commit") {
				entry.ToolNotes = append(entry.ToolNotes, truncateUTF8(cmd, 180))
			}
		}
	}
	entry.HasNonReadOnlyTool = true
}

func isReadOnlyToolName(name string) bool {
	switch name {
	case "read_file", "view_file", "view_file_outline", "view_code_item",
		"grep_search", "find_by_name", "list_dir", "list_resources", "read_resource",
		"glob", "grep", "read", "ls", "search_web", "web_search", "web_fetch",
		"read_url_content", "update_focus", "update_steps", "task_boundary",
		"manage_task", "manage_subagents", "list_plugin_accounts", "search_marketplace",
		"todo_write", "todowrite", "think":
		return true
	default:
		return false
	}
}

func isCommandToolName(name string) bool {
	switch name {
	case "run_command", "bash", "shell", "execute_command", "exec_command", "command":
		return true
	default:
		return false
	}
}

func extractCommandString(m map[string]any) string {
	for _, key := range []string{"args", "input", "arguments", "parameters"} {
		switch v := m[key].(type) {
		case map[string]any:
			if cmd := firstString(v, "CommandLine", "command", "cmd", "script"); cmd != "" {
				return cmd
			}
		case string:
			var parsed map[string]any
			if json.Unmarshal([]byte(v), &parsed) == nil {
				if cmd := firstString(parsed, "CommandLine", "command", "cmd", "script"); cmd != "" {
					return cmd
				}
			}
		}
	}
	return firstString(m, "CommandLine", "command", "cmd")
}

func isDeployOrCommitCommand(cmd string) bool {
	lower := strings.ToLower(cmd)
	for _, cue := range []string{
		"git push", "git tag ", "docker compose", "docker-compose",
		"kubectl apply", "kubectl rollout", "helm upgrade", "terraform apply",
		"systemctl restart", "systemctl reload", "systemctl enable", "gh pr merge", "gh release create",
	} {
		if strings.Contains(lower, cue) {
			return true
		}
	}
	return false
}

func extractWorkspaceHint(payload map[string]any) string {
	for _, key := range []string{"cwd", "workspacePath", "workspace_path", "workingDirectory", "projectDir"} {
		if p := firstString(payload, key); p != "" {
			if repo := repoNameFromPath(p); repo != "" {
				return repo
			}
		}
	}
	return ""
}

func extractRepoFromToolCall(m map[string]any) string {
	for _, key := range []string{"args", "input", "arguments", "parameters"} {
		switch v := m[key].(type) {
		case map[string]any:
			for _, pk := range []string{"Path", "path", "TargetFile", "file_path", "DirectoryPath", "Cwd", "cwd"} {
				if p := firstString(v, pk); p != "" {
					p = strings.Trim(p, `"`)
					if repo := repoNameFromPath(p); repo != "" {
						return repo
					}
				}
			}
		}
	}
	return ""
}

func repoNameFromPath(p string) string {
	cleaned := filepath.Clean(strings.TrimSpace(p))
	if cleaned == "" || cleaned == "." || cleaned == "/" {
		return ""
	}
	parts := strings.Split(filepath.ToSlash(cleaned), "/")
	for i := 0; i < len(parts); i++ {
		if parts[i] == "code" || parts[i] == "repos" || parts[i] == "projects" || parts[i] == "workspace" {
			// Handle /Users/.../code/<org>/<repo> or /Users/.../code/<repo>
			if i+2 < len(parts) && !strings.HasPrefix(parts[i+2], ".") && parts[i+2] != "internal" && parts[i+2] != "cmd" && parts[i+2] != "apps" && parts[i+2] != "src" && parts[i+2] != "docs" && parts[i+2] != "web" {
				return parts[i+2]
			}
			if i+1 < len(parts) && !strings.HasPrefix(parts[i+1], ".") {
				return parts[i+1]
			}
		}
	}
	return ""
}

var readOnlyCommandPrefixes = []string{
	"world recall", "world entity get", "world auth status", "world config get", "world config list", "world hook status", "world version",
	"git status", "git diff", "git log", "git show", "git branch", "git rev-parse", "git remote",
	"ls", "find ", "fd ", "rg ", "grep ", "cat ", "head ", "tail ", "wc ", "stat ", "file ", "which ", "pwd", "echo ", "true",
	"dig ", "ping ", "ps ", "lsof ", "tailscale status", "uname", "whoami", "date", "env",
	"go test", "go vet", "go list", "gofmt -l", "buf lint", "buf format --diff",
	"make test", "make verify", "make vet", "npm test", "pnpm test", "yarn test", "pytest", "cargo test", "cargo check",
}

func isReadOnlyShellCommand(cmd string) bool {
	lower := strings.ToLower(strings.TrimSpace(cmd))
	if lower == "" {
		return true
	}
	if isDeployOrCommitCommand(lower) || strings.Contains(lower, "rm ") || strings.Contains(lower, "mv ") ||
		strings.Contains(lower, "cp ") || strings.Contains(lower, " >") || strings.Contains(lower, "tee ") {
		return false
	}
	// Split chained commands on &&, ;, ||, | and verify every segment is read-only.
	segments := strings.FieldsFunc(lower, func(r rune) bool {
		return r == ';' || r == '|' || r == '\n'
	})
	checked := 0
	for _, seg := range segments {
		for _, part := range strings.Split(seg, "&&") {
			p := strings.TrimSpace(part)
			p = strings.TrimLeft(p, "()")
			p = strings.TrimSpace(p)
			if p == "" || p == "true" {
				continue
			}
			checked++
			matched := false
			for _, prefix := range readOnlyCommandPrefixes {
				if p == strings.TrimSpace(prefix) || strings.HasPrefix(p, prefix) {
					matched = true
					break
				}
			}
			if !matched {
				return false
			}
		}
	}
	return checked > 0
}

func containsWorldMemoryWrite(s string) bool {
	lower := strings.ToLower(s)
	for _, verb := range []string{"remember", "forget", "retract", "fix", "supersede", "entity merge"} {
		if strings.Contains(lower, "world "+verb) ||
			strings.Contains(lower, "world\" "+verb) ||
			strings.Contains(lower, "world.exe "+verb) ||
			strings.Contains(lower, "world.exe\" "+verb) {
			return true
		}
	}
	return false
}

var explicitMemoryCues = []string{
	"记住", "记一下", "帮我记", "我的偏好", "我喜欢", "我不喜欢", "以后都用", "以后不要",
	"我们决定", "今天敲定", "已经敲定", "正式定案", "最终定为", "已部署上线", "已完成上线",
	"禁止使用", "禁止将其", "不要用于", "统一使用",
	"remember this", "remember that", "my preference is", "i prefer ", "we decided", "deployed to production",
}

// durableUserCues are high-signal cues spoken by the USER that indicate
// standing preferences, external infrastructure, settled decisions, or
// explicit cross-session commitments.
var durableUserCues = []string{
	"敲定", "定案", "选型", "决定先", "决定用", "决定把", "以后", "偏好", "排期", "截止时间",
	"迁移到", "新开了", "服务器", "安全组", "域名", "我的机器", "个人机器", "不是公司",
	"decided", "settled on", "agreed to", "deadline", "prefer ", "always use", "never use", "migrate to",
}

// strongOutcomeCues are high-signal cross-session outcomes confirmed by the
// assistant (shipped deployments, verified root causes, infra changes),
// deliberately excluding common coding verbs like "改为"/"调整为"/"采用".
var strongOutcomeCues = []string{
	"已部署上线", "已上线", "部署成功", "发版成功", "推送并触发", "迁移完成", "全链路验收通过",
	"根因已定位", "根本原因是", "根因是", "已配置免密", "已签发", "已写入 authorized_keys",
	"deployed to production", "root cause is", "root cause:", "migration completed", "released v",
}

var reIPv4Cue = regexp.MustCompile(`\b(?:[1-9]\d{0,2}\.){3}\d{1,3}\b`)

func hasExplicitMemorySignal(userText, assistantText string) bool {
	combined := strings.ToLower(userText + "\n" + assistantText)
	for _, cue := range explicitMemoryCues {
		if strings.Contains(combined, cue) {
			return true
		}
	}
	return false
}

func hasDurableUserSignal(userText string) bool {
	lower := strings.ToLower(userText)
	for _, cue := range durableUserCues {
		if strings.Contains(lower, cue) {
			return true
		}
	}
	return reIPv4Cue.MatchString(userText)
}

func hasStrongOutcomeSignal(assistantText string) bool {
	lower := strings.ToLower(assistantText)
	for _, cue := range strongOutcomeCues {
		if strings.Contains(lower, cue) {
			return true
		}
	}
	return false
}

func endsWithQuestion(text string) bool {
	trimmed := strings.TrimRight(strings.TrimSpace(text), " \t\n\r\"'`*)】]")
	return strings.HasSuffix(trimmed, "?") || strings.HasSuffix(trimmed, "？")
}

var trivialPhrases = map[string]bool{
	"hi": true, "hello": true, "hey": true, "ok": true, "okay": true,
	"thanks": true, "thank you": true, "thx": true, "ty": true, "got it": true,
	"cool": true, "great": true, "nice": true, "sure": true, "yes": true, "no": true,
	"bye": true, "goodbye": true,
	"你好": true, "您好": true, "嗨": true, "在吗": true,
	"好的": true, "好": true, "行": true, "收到": true, "明白": true, "了解": true,
	"谢谢": true, "多谢": true, "感谢": true, "辛苦了": true, "拜拜": true, "再见": true,
}

func isTrivialTurnText(userText, assistantText string) bool {
	normUser := strings.ToLower(strings.Trim(strings.TrimSpace(userText), " \t\n\r.!?,。！？，~～"))
	userRunes := utf8.RuneCountInString(normUser)
	assistantRunes := utf8.RuneCountInString(strings.TrimSpace(assistantText))
	if normUser != "" && trivialPhrases[normUser] && assistantRunes < 120 {
		return true
	}
	return userRunes > 0 && userRunes < 6 && assistantRunes < 25
}
