package app

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/bootun/world-cli/internal/client"
)

type kvList []string

func (k *kvList) String() string { return strings.Join(*k, ",") }
func (k *kvList) Set(v string) error {
	*k = append(*k, v)
	return nil
}

func (a *App) runRemember(ctx context.Context, args []string, defaults commonFlags) int {
	var common commonFlags
	var source string
	var tzFlag string
	var occurredAt string
	var idempotencyKey string
	var metaFlags kvList

	fs := newFlagSet("world remember", a.stderr)
	registerCommonFlags(fs, &common, defaults)
	fs.StringVar(&source, "source", "", "origin label (e.g. cli, agent, notes)")
	fs.StringVar(&tzFlag, "timezone", "", "IANA timezone (defaults to config or local timezone)")
	fs.StringVar(&occurredAt, "occurred-at", "", "occurrence time (RFC3339, YYYY-MM-DD[ HH:MM[:SS]], or unix ms)")
	fs.StringVar(&idempotencyKey, "idempotency-key", "", "explicit Idempotency-Key header")
	fs.Var(&metaFlags, "meta", "extra metadata as key=value (repeatable)")

	vflags := commonValueFlags()
	vflags["source"] = true
	vflags["timezone"] = true
	vflags["occurred-at"] = true
	vflags["idempotency-key"] = true
	vflags["meta"] = true

	if err := fs.Parse(reorderArgs(args, vflags)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}

	text, err := a.readTextArgOrStdin(fs.Args())
	if err != nil {
		return a.usageFail(err)
	}

	res, err := a.store.Resolve(common.profile, common.endpoint, common.apiKey)
	if err != nil {
		return a.fail(err)
	}
	if res.APIKey == "" {
		return a.unauthFail()
	}

	tz, err := ResolveTimezone(tzFlag, res.Timezone)
	if err != nil {
		return a.usageFail(err)
	}

	var occurredPtr *client.Int64
	if strings.TrimSpace(occurredAt) != "" {
		ms, err := ParseTimeMs(occurredAt, tz)
		if err != nil {
			return a.usageFail(err)
		}
		v := client.Int64(ms)
		occurredPtr = &v
	}

	metadata, err := parseMetadata(metaFlags)
	if err != nil {
		return a.usageFail(err)
	}

	if source == "" {
		source = firstNonEmpty(res.Source, "cli")
	}
	if idempotencyKey == "" {
		idempotencyKey = newUUIDv4()
	}

	c := a.newClient(res.Endpoint, res.APIKey)
	out, err := c.WriteMemory(ctx, client.WriteMemoryRequest{
		Text:           text,
		OccurredAtMs:   occurredPtr,
		Source:         source,
		Metadata:       metadata,
		Timezone:       tz,
		IdempotencyKey: idempotencyKey,
	})
	if err != nil {
		return a.fail(err)
	}

	if common.jsonOut || res.Output == "json" {
		_ = writeJSONMode(a.stdout, out, common.pretty)
		return exitOK
	}
	fmt.Fprint(a.stdout, "Recorded memory")
	if out.EventID != "" {
		fmt.Fprintf(a.stdout, " (%s)", out.EventID)
	}
	if out.Deduplicated {
		fmt.Fprint(a.stdout, " (deduplicated)")
	}
	fmt.Fprintln(a.stdout)
	return exitOK
}

func (a *App) runForget(ctx context.Context, args []string, defaults commonFlags) int {
	var common commonFlags
	var reason string
	var redact bool
	var idempotencyKey string

	fs := newFlagSet("world forget", a.stderr)
	registerCommonFlags(fs, &common, defaults)
	fs.StringVar(&reason, "reason", "", "optional reason for retracting this memory")
	fs.BoolVar(&redact, "redact", false, "irreversibly scrub the original stored text")
	fs.StringVar(&idempotencyKey, "idempotency-key", "", "explicit Idempotency-Key header")

	vflags := commonValueFlags()
	vflags["reason"] = true
	vflags["idempotency-key"] = true

	if err := fs.Parse(reorderArgs(args, vflags)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	pos := fs.Args()
	if len(pos) != 1 || strings.TrimSpace(pos[0]) == "" {
		return a.usageFail(errors.New("usage: world forget <event_id> [--reason \"...\"] [--redact] [--json]"))
	}
	eventID := strings.TrimSpace(pos[0])

	res, err := a.store.Resolve(common.profile, common.endpoint, common.apiKey)
	if err != nil {
		return a.fail(err)
	}
	if res.APIKey == "" {
		return a.unauthFail()
	}
	if idempotencyKey == "" {
		idempotencyKey = newUUIDv4()
	}

	c := a.newClient(res.Endpoint, res.APIKey)
	out, err := c.RetractMemory(ctx, client.RetractMemoryRequest{
		EventID:        eventID,
		Reason:         strings.TrimSpace(reason),
		RedactText:     redact,
		IdempotencyKey: idempotencyKey,
	})
	if err != nil {
		return a.fail(err)
	}

	if common.jsonOut || res.Output == "json" {
		_ = writeJSONMode(a.stdout, out, common.pretty)
		return exitOK
	}
	fmt.Fprintf(a.stdout, "Retracted memory (%s)", out.EventID)
	if out.Deduplicated {
		fmt.Fprint(a.stdout, " (deduplicated)")
	}
	fmt.Fprintln(a.stdout)
	return exitOK
}

func (a *App) runFix(ctx context.Context, args []string, defaults commonFlags) int {
	var common commonFlags
	var tzFlag string
	var occurredAt string
	var reason string
	var redact bool
	var idempotencyKey string

	fs := newFlagSet("world fix", a.stderr)
	registerCommonFlags(fs, &common, defaults)
	fs.StringVar(&occurredAt, "occurred-at", "", "optional replacement occurrence time (defaults to original timestamp)")
	fs.StringVar(&tzFlag, "timezone", "", "optional replacement IANA timezone (defaults to original timezone)")
	fs.StringVar(&reason, "reason", "", "optional reason for correcting this memory")
	fs.BoolVar(&redact, "redact", false, "irreversibly scrub the original stored text")
	fs.StringVar(&idempotencyKey, "idempotency-key", "", "explicit Idempotency-Key header")

	vflags := commonValueFlags()
	vflags["occurred-at"] = true
	vflags["timezone"] = true
	vflags["reason"] = true
	vflags["idempotency-key"] = true

	if err := fs.Parse(reorderArgs(args, vflags)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	pos := fs.Args()
	if len(pos) == 0 || strings.TrimSpace(pos[0]) == "" {
		return a.usageFail(errors.New("usage: world fix <event_id> \"<corrected text>\" [flags]"))
	}
	eventID := strings.TrimSpace(pos[0])
	text, err := a.readTextArgOrStdin(pos[1:])
	if err != nil {
		return a.usageFail(errors.New("usage: world fix <event_id> \"<corrected text>\" [flags] (or pipe text via stdin)"))
	}

	res, err := a.store.Resolve(common.profile, common.endpoint, common.apiKey)
	if err != nil {
		return a.fail(err)
	}
	if res.APIKey == "" {
		return a.unauthFail()
	}

	var tz string
	if strings.TrimSpace(tzFlag) != "" {
		tz, err = ResolveTimezone(tzFlag, res.Timezone)
		if err != nil {
			return a.usageFail(err)
		}
	}
	var occurredPtr *client.Int64
	if strings.TrimSpace(occurredAt) != "" {
		parseTZ := tz
		if parseTZ == "" {
			parseTZ, err = ResolveTimezone("", res.Timezone)
			if err != nil {
				return a.usageFail(err)
			}
		}
		ms, err := ParseTimeMs(occurredAt, parseTZ)
		if err != nil {
			return a.usageFail(err)
		}
		v := client.Int64(ms)
		occurredPtr = &v
	}
	if idempotencyKey == "" {
		idempotencyKey = newUUIDv4()
	}

	c := a.newClient(res.Endpoint, res.APIKey)
	out, err := c.SupersedeMemory(ctx, client.SupersedeMemoryRequest{
		EventID:        eventID,
		Text:           text,
		OccurredAtMs:   occurredPtr,
		Timezone:       tz,
		Reason:         strings.TrimSpace(reason),
		RedactOldText:  redact,
		IdempotencyKey: idempotencyKey,
	})
	if err != nil {
		return a.fail(err)
	}

	if common.jsonOut || res.Output == "json" {
		_ = writeJSONMode(a.stdout, out, common.pretty)
		return exitOK
	}
	fmt.Fprintf(a.stdout, "Superseded memory %s -> %s", out.OldEventID, out.NewEventID)
	if out.Deduplicated {
		fmt.Fprint(a.stdout, " (deduplicated)")
	}
	fmt.Fprintln(a.stdout)
	return exitOK
}

func (a *App) runBriefing(ctx context.Context, args []string, defaults commonFlags) int {
	var common commonFlags
	var asOf string
	var since string
	var tzFlag string
	var ifNoneMatch string
	var maxEntities uint
	var maxOpenLoops uint
	var maxProfileFacts uint
	var entityTypes kvList

	fs := newFlagSet("world briefing", a.stderr)
	registerCommonFlags(fs, &common, defaults)
	fs.UintVar(&maxEntities, "max-entities", 0, "maximum number of entities to return (0 omits entities)")
	fs.UintVar(&maxOpenLoops, "max-open-loops", 0, "maximum number of open loops to return (0 omits open loops)")
	fs.UintVar(&maxProfileFacts, "max-profile-facts", 0, "maximum number of profile facts to return (0 omits profile facts)")
	fs.Var(&entityTypes, "type", "filter entities by canonical type (repeatable)")
	fs.StringVar(&since, "since", "", "only include items updated at or after this time")
	fs.StringVar(&asOf, "as-of", "", "snapshot valid at this time (RFC3339, YYYY-MM-DD, or unix ms)")
	fs.StringVar(&ifNoneMatch, "if-none-match", "", "conditional ETag for 304 Not Modified")
	fs.StringVar(&tzFlag, "timezone", "", "IANA timezone used for formatting/parsing dates")

	vflags := commonValueFlags()
	vflags["max-entities"] = true
	vflags["max-open-loops"] = true
	vflags["max-profile-facts"] = true
	vflags["type"] = true
	vflags["since"] = true
	vflags["as-of"] = true
	vflags["if-none-match"] = true
	vflags["timezone"] = true

	if err := fs.Parse(reorderArgs(args, vflags)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if fs.NArg() > 0 {
		return a.usageFail(fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " ")))
	}

	res, err := a.store.Resolve(common.profile, common.endpoint, common.apiKey)
	if err != nil {
		return a.fail(err)
	}
	if res.APIKey == "" {
		return a.unauthFail()
	}

	tz, err := ResolveTimezone(tzFlag, res.Timezone)
	if err != nil {
		return a.usageFail(err)
	}
	sinceMs, err := ParseTimeMs(since, tz)
	if err != nil {
		return a.usageFail(err)
	}
	asOfMs, err := ParseTimeMs(asOf, tz)
	if err != nil {
		return a.usageFail(err)
	}

	setFlags := map[string]bool{}
	fs.Visit(func(f *flag.Flag) {
		setFlags[f.Name] = true
	})

	req := client.BriefingRequest{
		EntityTypes:     entityTypes,
		SinceMs:         sinceMs,
		AsOfValidTimeMs: asOfMs,
		IfNoneMatch:     strings.TrimSpace(ifNoneMatch),
	}
	if setFlags["max-entities"] {
		req.MaxEntities = client.Uint32(uint32(maxEntities))
	}
	if setFlags["max-open-loops"] {
		req.MaxOpenLoops = client.Uint32(uint32(maxOpenLoops))
	}
	if setFlags["max-profile-facts"] {
		req.MaxProfileFacts = client.Uint32(uint32(maxProfileFacts))
	}

	c := a.newClient(res.Endpoint, res.APIKey)
	out, err := c.GetBriefing(ctx, req)
	if err != nil {
		return a.fail(err)
	}

	if common.jsonOut || res.Output == "json" {
		_ = writeJSONMode(a.stdout, out, common.pretty)
		return exitOK
	}
	printBriefing(a.stdout, out, tz)
	return exitOK
}

func (a *App) runRecall(ctx context.Context, args []string, defaults commonFlags) int {
	var common commonFlags
	var asOf string
	var tzFlag string
	var mode string
	var seeds kvList
	var maxEntities uint
	var maxEvents uint
	var maxComponents uint

	fs := newFlagSet("world recall", a.stderr)
	registerCommonFlags(fs, &common, defaults)
	fs.StringVar(&asOf, "as-of", "", "query world state valid at this time (RFC3339, YYYY-MM-DD, or unix ms)")
	fs.StringVar(&tzFlag, "timezone", "", "IANA timezone used for formatting/parsing dates")
	fs.StringVar(&mode, "mode", "", "retrieval mode: hybrid (default) or fast (lexical/index only)")
	fs.Var(&seeds, "seed", "entity ID to softly boost during ranking (repeatable)")
	fs.UintVar(&maxEntities, "max-entities", 0, "maximum number of entities to return (0 disables entity recall)")
	fs.UintVar(&maxEvents, "max-events", 0, "maximum number of raw memories to return (0 disables raw memory recall)")
	fs.UintVar(&maxComponents, "max-components", 0, "maximum number of components per entity (0 omits entity components)")

	vflags := commonValueFlags()
	vflags["as-of"] = true
	vflags["timezone"] = true
	vflags["mode"] = true
	vflags["seed"] = true
	vflags["max-entities"] = true
	vflags["max-events"] = true
	vflags["max-components"] = true

	if err := fs.Parse(reorderArgs(args, vflags)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	setFlags := map[string]bool{}
	fs.Visit(func(f *flag.Flag) {
		setFlags[f.Name] = true
	})

	query := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if query == "" {
		return a.usageFail(errors.New("usage: world recall \"<query>\" [flags]"))
	}

	res, err := a.store.Resolve(common.profile, common.endpoint, common.apiKey)
	if err != nil {
		return a.fail(err)
	}
	if res.APIKey == "" {
		return a.unauthFail()
	}

	tz, err := ResolveTimezone(tzFlag, res.Timezone)
	if err != nil {
		return a.usageFail(err)
	}

	asOfMs, err := ParseTimeMs(asOf, tz)
	if err != nil {
		return a.usageFail(err)
	}

	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode != "" && mode != "hybrid" && mode != "fast" {
		return a.usageFail(fmt.Errorf("invalid --mode %q (expected hybrid or fast)", mode))
	}

	req := client.RecallRequest{
		Query:           query,
		AsOfValidTimeMs: asOfMs,
		SeedEntityIDs:   seeds,
		Mode:            mode,
	}
	if setFlags["max-entities"] {
		req.MaxEntities = client.Uint32(uint32(maxEntities))
	}
	if setFlags["max-events"] {
		req.MaxEvents = client.Uint32(uint32(maxEvents))
	}
	if setFlags["max-components"] {
		req.MaxComponentsPerEntity = client.Uint32(uint32(maxComponents))
	}

	c := a.newClient(res.Endpoint, res.APIKey)
	out, err := c.Recall(ctx, req)
	if err != nil {
		return a.fail(err)
	}

	if common.jsonOut || res.Output == "json" {
		if common.pretty {
			_ = writeJSONMode(a.stdout, out, true)
		} else {
			_ = writeJSONMode(a.stdout, compactRecallForAgent(out), false)
		}
		return exitOK
	}
	printRecall(a.stdout, out, tz)
	return exitOK
}

func (a *App) readTextArgOrStdin(pos []string) (string, error) {
	if len(pos) > 0 {
		joined := strings.Join(pos, " ")
		if joined != "-" {
			trimmed := strings.TrimSpace(joined)
			if trimmed == "" {
				return "", errors.New("memory text cannot be empty")
			}
			return trimmed, nil
		}
	}
	if len(pos) == 0 && a.stdinIsTerminal() {
		return "", errors.New("usage: world remember \"<text>\" [flags] (or pipe text via stdin)")
	}
	raw, err := io.ReadAll(io.LimitReader(a.stdin, 1<<20))
	if err != nil {
		return "", err
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return "", errors.New("memory text cannot be empty")
	}
	return trimmed, nil
}

func (a *App) stdinIsTerminal() bool {
	f, ok := a.stdin.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return (info.Mode() & os.ModeCharDevice) != 0
}

func parseMetadata(items []string) (map[string]any, error) {
	if len(items) == 0 {
		return nil, nil
	}
	out := make(map[string]any, len(items))
	for _, item := range items {
		k, v, ok := strings.Cut(item, "=")
		k = strings.TrimSpace(k)
		if !ok || k == "" {
			return nil, fmt.Errorf("invalid --meta %q (expected key=value)", item)
		}
		out[k] = v
	}
	return out, nil
}

func newUUIDv4() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
