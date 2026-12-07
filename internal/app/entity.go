package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"strings"

	"github.com/bootun/world-cli/internal/client"
)

func (a *App) runEntity(ctx context.Context, args []string, defaults commonFlags) int {
	if len(args) == 0 || isHelp(args[0]) {
		a.printEntityUsage(a.stdout)
		if len(args) == 0 {
			return exitUsage
		}
		return exitOK
	}
	switch args[0] {
	case "get":
		return a.runEntityGet(ctx, args[1:], defaults)
	case "merge":
		return a.runEntityMerge(ctx, args[1:], defaults)
	default:
		fmt.Fprintf(a.stderr, "unknown entity subcommand %q\n", args[0])
		a.printEntityUsage(a.stderr)
		return exitUsage
	}
}

func (a *App) runEntityGet(ctx context.Context, args []string, defaults commonFlags) int {
	var common commonFlags
	var asOf string
	var tzFlag string

	fs := newFlagSet("world entity get", a.stderr)
	registerCommonFlags(fs, &common, defaults)
	fs.StringVar(&asOf, "as-of", "", "query entity valid at this time (RFC3339, YYYY-MM-DD, or unix ms)")
	fs.StringVar(&tzFlag, "timezone", "", "IANA timezone used for formatting/parsing dates")

	vflags := commonValueFlags()
	vflags["as-of"] = true
	vflags["timezone"] = true

	if err := fs.Parse(reorderArgs(args, vflags)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(a.stderr, "usage: world entity get <entity_id> [flags]")
		return exitUsage
	}
	entityID := fs.Arg(0)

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

	c := a.newClient(res.Endpoint, res.APIKey)
	out, err := c.GetEntity(ctx, entityID, asOfMs)
	if err != nil {
		return a.fail(err)
	}

	if common.jsonOut || res.Output == "json" {
		_ = writeJSONMode(a.stdout, out, common.pretty)
		return exitOK
	}
	if out.Entity == nil {
		fmt.Fprintln(a.stdout, "Entity not found.")
		return exitNotFound
	}
	printEntity(a.stdout, *out.Entity, tz)
	return exitOK
}

func (a *App) runEntityMerge(ctx context.Context, args []string, defaults commonFlags) int {
	var common commonFlags
	var reason string
	var idemKey string

	fs := newFlagSet("world entity merge", a.stderr)
	registerCommonFlags(fs, &common, defaults)
	fs.StringVar(&reason, "reason", "", "optional merge reason")
	fs.StringVar(&idemKey, "idempotency-key", "", "explicit Idempotency-Key header")

	vflags := commonValueFlags()
	vflags["reason"] = true
	vflags["idempotency-key"] = true

	if err := fs.Parse(reorderArgs(args, vflags)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if fs.NArg() != 2 {
		fmt.Fprintln(a.stderr, "usage: world entity merge <source_entity_id> <target_entity_id> [--reason <text>] [--json]")
		return exitUsage
	}
	sourceID := strings.TrimSpace(fs.Arg(0))
	targetID := strings.TrimSpace(fs.Arg(1))
	if sourceID == "" || targetID == "" || sourceID == targetID {
		return a.usageFail(errors.New("source_entity_id and target_entity_id must be non-empty and distinct"))
	}

	res, err := a.store.Resolve(common.profile, common.endpoint, common.apiKey)
	if err != nil {
		return a.fail(err)
	}
	if res.APIKey == "" {
		return a.unauthFail()
	}

	if strings.TrimSpace(idemKey) == "" {
		sum := sha256.Sum256([]byte("merge\x00" + sourceID + "\x00" + targetID + "\x00" + strings.TrimSpace(reason)))
		idemKey = "cli-mrg-" + hex.EncodeToString(sum[:16])
	}

	c := a.newClient(res.Endpoint, res.APIKey)
	out, err := c.MergeEntities(ctx, client.MergeEntitiesRequest{
		TargetEntityID: targetID,
		SourceEntityID: sourceID,
		Reason:         strings.TrimSpace(reason),
		IdempotencyKey: strings.TrimSpace(idemKey),
	})
	if err != nil {
		return a.fail(err)
	}

	if common.jsonOut || res.Output == "json" {
		_ = writeJSONMode(a.stdout, out, common.pretty)
		return exitOK
	}
	fmt.Fprintf(a.stdout, "Merged entity %s -> %s (tx %d)\n", out.SourceEntityID, out.TargetEntityID, out.MergeTxID)
	return exitOK
}
