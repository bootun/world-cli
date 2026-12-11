package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bootun/world-cli/internal/client"
	"github.com/bootun/world-cli/internal/hooks"
)

func (a *App) runHook(ctx context.Context, args []string, defaults commonFlags) int {
	if len(args) == 0 || isHelp(args[0]) {
		a.printHookUsage(a.stdout)
		if len(args) == 0 {
			return exitUsage
		}
		return exitOK
	}

	switch args[0] {
	case "install":
		return a.runHookInstall(args[1:], defaults)
	case "uninstall":
		return a.runHookUninstall(args[1:], defaults)
	case "status":
		return a.runHookStatus(args[1:], defaults)
	case "session-start":
		return a.runHookEvent("session-start", args[1:], defaults)
	case "stop":
		return a.runHookEvent("stop", args[1:], defaults)
	case "digest-turn":
		return a.runHookDigestTurn(ctx, args[1:], defaults)
	default:
		fmt.Fprintf(a.stderr, "unknown hook subcommand %q\n\n", args[0])
		a.printHookUsage(a.stderr)
		return exitUsage
	}
}

func (a *App) resolveHookDirs() (string, string, error) {
	home, err := a.homeDir()
	if err != nil {
		return "", "", fmt.Errorf("resolve home directory: %w", err)
	}
	work, err := a.workDir()
	if err != nil {
		return "", "", fmt.Errorf("resolve working directory: %w", err)
	}
	return home, work, nil
}

func (a *App) hookCacheDir() string {
	if home, err := a.homeDir(); err == nil && strings.TrimSpace(home) != "" {
		return filepath.Join(home, ".cache", "world")
	}
	if dir, err := os.UserCacheDir(); err == nil && strings.TrimSpace(dir) != "" {
		return filepath.Join(dir, "world")
	}
	return filepath.Join(os.TempDir(), "world-cache")
}

func (a *App) runHookInstall(args []string, defaults commonFlags) int {
	fs := newFlagSet("hook install", a.stderr)
	var common commonFlags
	registerCommonFlags(fs, &common, defaults)
	var target, scope, commandBin string
	fs.StringVar(&target, "target", hooks.TargetAuto, "target harness: auto, all, antigravity, claude, codex (comma-separated)")
	fs.StringVar(&scope, "scope", hooks.ScopeUser, "install scope: user or project")
	fs.StringVar(&commandBin, "command", "", "world binary path or command to register (defaults to absolute path of current world binary)")

	valueFlags := commonValueFlags()
	valueFlags["target"] = true
	valueFlags["scope"] = true
	valueFlags["command"] = true
	if err := fs.Parse(reorderArgs(args, valueFlags)); err != nil {
		return exitUsage
	}
	if fs.NArg() > 0 {
		return a.usageFail(fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " ")))
	}

	home, work, err := a.resolveHookDirs()
	if err != nil {
		return a.fail(err)
	}
	resolvedBin := hooks.ResolveCommandBin(commandBin, a.execPath, a.lookPath)
	results, err := hooks.Install(hooks.ManageOptions{
		Target:     target,
		Scope:      scope,
		CommandBin: resolvedBin,
		HomeDir:    home,
		WorkDir:    work,
	})
	if err != nil {
		return a.fail(err)
	}

	if common.jsonOut {
		if results == nil {
			results = []hooks.TargetStatus{}
		}
		if err := writeJSONMode(a.stdout, map[string]any{"installed": results}, common.pretty); err != nil {
			return a.fail(err)
		}
		return exitOK
	}

	if len(results) == 0 {
		fmt.Fprintln(a.stdout, "No supported AI harness directories detected automatically.")
		fmt.Fprintln(a.stdout, "Specify one explicitly, e.g.: world hook install --target claude|codex|antigravity|all")
		return exitOK
	}

	hasCodex := false
	for _, r := range results {
		state := "installed"
		if !r.Changed {
			state = "already up to date"
		}
		fmt.Fprintf(a.stdout, "✓ %-11s (%s): %s -> %s\n", r.Target, r.Scope, state, r.ConfigPath)
		if r.Target == hooks.TargetCodex {
			hasCodex = true
		}
	}
	if hasCodex {
		fmt.Fprintln(a.stdout, "Note: Codex may ask you to trust newly added hooks via /hooks.")
	}
	return exitOK
}

func (a *App) runHookUninstall(args []string, defaults commonFlags) int {
	fs := newFlagSet("hook uninstall", a.stderr)
	var common commonFlags
	registerCommonFlags(fs, &common, defaults)
	var target, scope string
	fs.StringVar(&target, "target", hooks.TargetAuto, "target harness: auto, all, antigravity, claude, codex (comma-separated)")
	fs.StringVar(&scope, "scope", hooks.ScopeUser, "install scope: user or project")

	valueFlags := commonValueFlags()
	valueFlags["target"] = true
	valueFlags["scope"] = true
	if err := fs.Parse(reorderArgs(args, valueFlags)); err != nil {
		return exitUsage
	}
	if fs.NArg() > 0 {
		return a.usageFail(fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " ")))
	}

	home, work, err := a.resolveHookDirs()
	if err != nil {
		return a.fail(err)
	}
	results, err := hooks.Uninstall(hooks.ManageOptions{
		Target:  target,
		Scope:   scope,
		HomeDir: home,
		WorkDir: work,
	})
	if err != nil {
		return a.fail(err)
	}

	if common.jsonOut {
		if results == nil {
			results = []hooks.TargetStatus{}
		}
		if err := writeJSONMode(a.stdout, map[string]any{"uninstalled": results}, common.pretty); err != nil {
			return a.fail(err)
		}
		return exitOK
	}

	if len(results) == 0 {
		fmt.Fprintln(a.stdout, "No installed World Machine hooks found.")
		return exitOK
	}
	for _, r := range results {
		state := "removed"
		if !r.Changed {
			state = "not installed"
		}
		fmt.Fprintf(a.stdout, "✓ %-11s (%s): %s -> %s\n", r.Target, r.Scope, state, r.ConfigPath)
	}
	return exitOK
}

func (a *App) runHookStatus(args []string, defaults commonFlags) int {
	fs := newFlagSet("hook status", a.stderr)
	var common commonFlags
	registerCommonFlags(fs, &common, defaults)
	var target, scope string
	fs.StringVar(&target, "target", hooks.TargetAuto, "target harness: auto, all, antigravity, claude, codex (comma-separated)")
	fs.StringVar(&scope, "scope", hooks.ScopeUser, "install scope: user or project")

	valueFlags := commonValueFlags()
	valueFlags["target"] = true
	valueFlags["scope"] = true
	if err := fs.Parse(reorderArgs(args, valueFlags)); err != nil {
		return exitUsage
	}
	if fs.NArg() > 0 {
		return a.usageFail(fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " ")))
	}

	home, work, err := a.resolveHookDirs()
	if err != nil {
		return a.fail(err)
	}
	results, err := hooks.Status(hooks.ManageOptions{
		Target:  target,
		Scope:   scope,
		HomeDir: home,
		WorkDir: work,
	})
	if err != nil {
		return a.fail(err)
	}

	if common.jsonOut {
		if err := writeJSONMode(a.stdout, map[string]any{"targets": results}, common.pretty); err != nil {
			return a.fail(err)
		}
		return exitOK
	}

	for _, r := range results {
		status := "not installed"
		if r.SessionStartInstalled && r.StopInstalled {
			status = "installed (SessionStart, Stop)"
		} else if r.SessionStartInstalled || r.StopInstalled {
			status = fmt.Sprintf("partial (SessionStart=%t, Stop=%t)", r.SessionStartInstalled, r.StopInstalled)
		}
		det := ""
		if r.Detected {
			det = " [detected]"
		}
		fmt.Fprintf(a.stdout, "%-11s (%s)%s: %s\n  %s\n", r.Target, r.Scope, det, status, r.ConfigPath)
	}
	return exitOK
}

func (a *App) runHookEvent(event string, args []string, defaults commonFlags) int {
	if hooks.Disabled() {
		_, _ = a.stdout.Write([]byte("{}\n"))
		return exitOK
	}
	fs := newFlagSet("hook "+event, a.stderr)
	var common commonFlags
	registerCommonFlags(fs, &common, defaults)
	var dialect string
	fs.StringVar(&dialect, "dialect", hooks.DialectAuto, "hook payload dialect: auto, antigravity, claude, codex")

	valueFlags := commonValueFlags()
	valueFlags["dialect"] = true
	if err := fs.Parse(reorderArgs(args, valueFlags)); err != nil {
		return exitUsage
	}

	raw, _ := io.ReadAll(a.stdin)

	authenticated := false
	if resolved, err := a.store.Resolve(common.profile, common.endpoint, common.apiKey); err == nil {
		authenticated = strings.TrimSpace(resolved.APIKey) != ""
	}

	var (
		out []byte
		err error
	)
	switch event {
	case "session-start":
		out, err = hooks.HandleSessionStart(raw, dialect, authenticated)
	case "stop":
		if cand, ok := hooks.InspectStopTurn(raw, dialect, authenticated); ok {
			a.dispatchDetachedTurnDigest(cand, common)
		}
		out, err = hooks.HandleStop(raw, dialect, authenticated)
	default:
		out = []byte("{}\n")
	}
	if err != nil {
		_, _ = a.stdout.Write([]byte("{}\n"))
		return exitOK
	}
	_, _ = a.stdout.Write(out)
	return exitOK
}

func (a *App) dispatchDetachedTurnDigest(cand *hooks.TurnDigestCandidate, common commonFlags) {
	if cand == nil || a.spawnDetached == nil {
		return
	}
	spoolPath, claimed, err := hooks.ClaimAndStageTurn(a.hookCacheDir(), cand)
	if err != nil || !claimed || spoolPath == "" {
		return
	}
	bin := hooks.ResolveCommandBin("", a.execPath, a.lookPath)
	workerArgs := []string{"hook", "digest-turn", "--payload-file", spoolPath}
	if common.profile != "" {
		workerArgs = append(workerArgs, "--profile", common.profile)
	}
	if common.endpoint != "" {
		workerArgs = append(workerArgs, "--endpoint", common.endpoint)
	}
	if err := a.spawnDetached(bin, workerArgs); err != nil {
		_ = os.Remove(spoolPath)
	}
}

func (a *App) runHookDigestTurn(ctx context.Context, args []string, defaults commonFlags) int {
	if hooks.Disabled() {
		return exitOK
	}
	fs := newFlagSet("hook digest-turn", a.stderr)
	var common commonFlags
	registerCommonFlags(fs, &common, defaults)
	var payloadFile string
	fs.StringVar(&payloadFile, "payload-file", "", "path to staged turn digest JSON payload")

	valueFlags := commonValueFlags()
	valueFlags["payload-file"] = true
	if err := fs.Parse(reorderArgs(args, valueFlags)); err != nil {
		return exitOK
	}

	var raw []byte
	if strings.TrimSpace(payloadFile) != "" {
		data, err := os.ReadFile(payloadFile)
		_ = os.Remove(payloadFile)
		if err != nil {
			return exitOK
		}
		raw = data
	} else {
		raw, _ = io.ReadAll(a.stdin)
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return exitOK
	}

	var cand hooks.TurnDigestCandidate
	if err := json.Unmarshal(raw, &cand); err != nil {
		return exitOK
	}
	cand.UserText = hooks.ScrubSecrets(strings.TrimSpace(cand.UserText))
	cand.AssistantText = hooks.ScrubSecrets(strings.TrimSpace(cand.AssistantText))
	cand.ToolSummary = hooks.ScrubSecrets(strings.TrimSpace(cand.ToolSummary))
	if cand.UserText == "" && cand.AssistantText == "" {
		return exitOK
	}

	res, err := a.store.Resolve(common.profile, common.endpoint, common.apiKey)
	if err != nil || strings.TrimSpace(res.APIKey) == "" {
		return exitOK
	}
	tz, err := ResolveTimezone("", res.Timezone)
	if err != nil {
		tz = "UTC"
	}

	var occPtr *client.Int64
	if cand.OccurredAtMs > 0 {
		occ := client.Int64(cand.OccurredAtMs)
		occPtr = &occ
	}
	idemKey := ""
	if len(cand.TurnDigestKey) >= 32 {
		idemKey = "hook-" + cand.TurnDigestKey[:32]
	} else if cand.TurnDigestKey != "" {
		idemKey = "hook-" + cand.TurnDigestKey
	}

	reqCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	c := a.newClient(res.Endpoint, res.APIKey)
	out, err := c.DigestTurn(reqCtx, client.DigestTurnRequest{
		UserText:       cand.UserText,
		AssistantText:  cand.AssistantText,
		ToolSummary:    cand.ToolSummary,
		OccurredAtMs:   occPtr,
		Source:         "hook",
		Timezone:       tz,
		IdempotencyKey: idemKey,
	})
	if err == nil && common.jsonOut {
		_ = writeJSONMode(a.stdout, out, common.pretty)
	}
	return exitOK
}

func (a *App) printHookUsage(w io.Writer) {
	fmt.Fprint(w, `Usage:
  world hook <subcommand> [flags]

Subcommands:
  install        Install SessionStart and Stop hooks for AI harnesses (antigravity, claude, codex)
  uninstall      Remove World Machine hooks from AI harness configurations
  status         Show hook installation status across supported AI harnesses
  session-start  Handle SessionStart hook callback (invoked by AI harness via stdin/stdout)
  stop           Handle Stop hook callback (zero-blocking async turn memory digestion)
  digest-turn    Background worker invoked automatically by 'world hook stop'

Examples:
  world hook install
  world hook install --target claude,codex
  world hook install --target antigravity --scope project
  world hook status
  world hook uninstall
`)
}
