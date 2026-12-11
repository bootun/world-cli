package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/bootun/world-cli/internal/client"
)

func writeJSON(w io.Writer, v any) error {
	return writeJSONMode(w, v, false)
}

func writeJSONMode(w io.Writer, v any, pretty bool) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if pretty {
		enc.SetIndent("", "  ")
	}
	if err := enc.Encode(v); err != nil {
		return err
	}
	_, err := w.Write(buf.Bytes())
	return err
}

// compactRecallForAgent strips constant default component fields during compact
// recall output so responses fit comfortably inside AI IDE tool windows without
// losing non-default grades, historical end times, or payloads.
func compactRecallForAgent(res client.RecallResponse) client.RecallResponse {
	if len(res.Entities) == 0 {
		return res
	}
	entities := make([]client.EntityView, len(res.Entities))
	for i, e := range res.Entities {
		copied := e
		if len(e.Components) > 0 {
			comps := make(map[string]client.ComponentView, len(e.Components))
			for k, c := range e.Components {
				if k == "Summary" && e.Summary != "" {
					continue
				}
				if c.SchemaVersion == "wm.r1" || c.SchemaVersion == "v2" {
					c.SchemaVersion = ""
				}
				if c.EpistemicStatus == "stated_claim" {
					c.EpistemicStatus = ""
				}
				if c.Confidence != nil && *c.Confidence == 1 {
					c.Confidence = nil
				}
				if c.ComponentType != "" && (k == c.ComponentType || strings.HasPrefix(k, c.ComponentType+"/") || strings.HasPrefix(k, c.ComponentType+":")) {
					c.ComponentType = ""
				}
				comps[k] = c
			}
			copied.Components = comps
		}
		entities[i] = copied
	}
	res.Entities = entities
	return res
}

func formatMs(ms int64, tz string) string {
	if ms == 0 {
		return "-"
	}
	loc := time.UTC
	if tz != "" {
		if loaded, err := time.LoadLocation(tz); err == nil {
			loc = loaded
		}
	}
	return time.UnixMilli(ms).In(loc).Format("2006-01-02 15:04:05 MST")
}

func printEntity(w io.Writer, e client.EntityView, tz string) {
	fmt.Fprintf(w, "Entity: %s (%s)\n", e.CanonicalName, e.EntityID)
	if e.EntityType != "" {
		fmt.Fprintf(w, "Type:   %s\n", e.EntityType)
	}
	if len(e.Aliases) > 0 {
		fmt.Fprintf(w, "Aliases: %s\n", strings.Join(e.Aliases, ", "))
	}
	if strings.TrimSpace(e.Summary) != "" {
		fmt.Fprintf(w, "Summary: %s\n", e.Summary)
	}
	if e.UpdatedAtMs != 0 {
		fmt.Fprintf(w, "Updated: %s\n", formatMs(int64(e.UpdatedAtMs), tz))
	}
	if len(e.Components) > 0 {
		keys := make([]string, 0, len(e.Components))
		for k := range e.Components {
			if k == "Summary" && strings.TrimSpace(e.Summary) != "" {
				continue
			}
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if len(keys) > 0 {
			if e.OmittedComponents > 0 {
				fmt.Fprintf(w, "Components (%d shown, %d omitted; run `world entity get %s` for all):\n", len(keys), e.OmittedComponents, e.EntityID)
			} else {
				fmt.Fprintln(w, "Components:")
			}
		}
		for _, k := range keys {
			c := e.Components[k]
			payloadRaw, _ := json.Marshal(c.Payload)
			label := c.ComponentType
			if strings.HasPrefix(k, "Fact:") {
				label = strings.TrimPrefix(k, "Fact:")
			} else if label == "" {
				label = k
			}
			fmt.Fprintf(w, "  - %s", label)
			if c.EpistemicStatus != "" && c.EpistemicStatus != "stated_claim" {
				fmt.Fprintf(w, " [%s]", c.EpistemicStatus)
			}
			if c.Confidence != nil && *c.Confidence != 1 {
				fmt.Fprintf(w, " (conf=%.2f)", *c.Confidence)
			}
			if val, ok := c.Payload["value"]; ok && strings.HasPrefix(k, "Fact:") {
				valRaw, _ := json.Marshal(val)
				fmt.Fprintf(w, ": %s", string(valRaw))
			} else {
				fmt.Fprintf(w, ": %s", string(payloadRaw))
			}
			if c.ValidFromMs != 0 || c.ValidToMs != 0 {
				if c.ValidToMs == 0 {
					fmt.Fprintf(w, " (updated %s)", formatMs(int64(c.ValidFromMs), tz))
				} else {
					fmt.Fprintf(w, " (valid %s .. %s)", formatMs(int64(c.ValidFromMs), tz), formatMs(int64(c.ValidToMs), tz))
				}
			}
			fmt.Fprintln(w)
		}
	} else if e.OmittedComponents > 0 {
		fmt.Fprintf(w, "Components: 0 shown (%d omitted; run `world entity get %s` for all)\n", e.OmittedComponents, e.EntityID)
	}
	if len(e.Relations) > 0 {
		fmt.Fprintln(w, "Relations:")
		for _, r := range e.Relations {
			arrow := "->"
			if r.Direction == "in" {
				arrow = "<-"
			}
			target := r.TargetName
			if target == "" {
				target = r.TargetEntityID
			}
			fmt.Fprintf(w, "  - %s %s %s", r.RelationType, arrow, target)
			if r.Note != "" {
				fmt.Fprintf(w, " (%s)", r.Note)
			}
			fmt.Fprintln(w)
		}
	}
	if len(e.OpenLoops) > 0 {
		fmt.Fprintln(w, "Open Loops:")
		for _, l := range e.OpenLoops {
			status := l.Status
			if status == "" {
				status = "open"
			}
			fmt.Fprintf(w, "  - [%s] %s", status, l.Title)
			if l.DueAtMs != 0 {
				fmt.Fprintf(w, " (due %s)", formatMs(int64(l.DueAtMs), tz))
			}
			fmt.Fprintln(w)
		}
	}
}

func printBriefing(w io.Writer, b client.BriefingResponse, tz string) {
	if b.NotModified {
		fmt.Fprintf(w, "Not modified (ETag: %s)\n", b.ETag)
		return
	}
	fmt.Fprintf(w, "Briefing v%s (generated %s)\n", b.Version, formatMs(int64(b.GeneratedAtMs), tz))
	if len(b.Profile) == 0 && len(b.Entities) == 0 && len(b.OpenLoops) == 0 {
		fmt.Fprintln(w, "No briefing items yet.")
		return
	}
	if len(b.Profile) > 0 {
		fmt.Fprintf(w, "\nProfile (%d):\n", len(b.Profile))
		for _, p := range b.Profile {
			valRaw, _ := json.Marshal(p.Value)
			fmt.Fprintf(w, "  - %s: %s (updated %s)\n", p.Key, string(valRaw), formatMs(int64(p.UpdatedAtMs), tz))
		}
	}
	if len(b.Entities) > 0 {
		fmt.Fprintf(w, "\nEntities (%d):\n", len(b.Entities))
		for _, e := range b.Entities {
			fmt.Fprintf(w, "  - %s [%s] (%s)", e.CanonicalName, e.EntityType, e.EntityID)
			if len(e.Aliases) > 0 {
				fmt.Fprintf(w, " aliases=%s", strings.Join(e.Aliases, ","))
			}
			if e.OpenLoopCount > 0 {
				fmt.Fprintf(w, " open_loops=%d", e.OpenLoopCount)
			}
			if e.UpdatedAtMs != 0 {
				fmt.Fprintf(w, " updated=%s", formatMs(int64(e.UpdatedAtMs), tz))
			}
			fmt.Fprintln(w)
			if strings.TrimSpace(e.Summary) != "" {
				fmt.Fprintf(w, "    %s\n", e.Summary)
			}
		}
	}
	if len(b.OpenLoops) > 0 {
		fmt.Fprintf(w, "\nOpen Loops (%d):\n", len(b.OpenLoops))
		for _, l := range b.OpenLoops {
			fmt.Fprintf(w, "  - ")
			if l.EntityName != "" {
				fmt.Fprintf(w, "[%s] ", l.EntityName)
			}
			fmt.Fprint(w, l.Title)
			if l.DueAtMs != 0 {
				fmt.Fprintf(w, " (due %s)", formatMs(int64(l.DueAtMs), tz))
			}
			fmt.Fprintf(w, " (updated %s)\n", formatMs(int64(l.UpdatedAtMs), tz))
		}
	}
	if bud := b.Budget; bud != nil && (bud.OmittedEntities > 0 || bud.OmittedOpenLoops > 0 || bud.OmittedProfileFacts > 0) {
		fmt.Fprintf(w, "\n[Omitted: profile=%d, entities=%d, open_loops=%d]\n", bud.OmittedProfileFacts, bud.OmittedEntities, bud.OmittedOpenLoops)
	}
}

func printRecall(w io.Writer, res client.RecallResponse, tz string) {
	if len(res.Entities) == 0 && len(res.Memories) == 0 {
		fmt.Fprintln(w, "No matching entities or memories.")
		return
	}
	if len(res.Entities) > 0 {
		fmt.Fprintf(w, "Entities (%d):\n", len(res.Entities))
		for i, e := range res.Entities {
			if i > 0 {
				fmt.Fprintln(w)
			}
			printEntity(w, e, tz)
		}
	}
	if len(res.Memories) > 0 {
		if len(res.Entities) > 0 {
			fmt.Fprintln(w)
		}
		fmt.Fprintf(w, "Memories (%d):\n", len(res.Memories))
		for _, m := range res.Memories {
			fmt.Fprintf(w, "  - [%s] %s", formatMs(int64(m.OccurredAtMs), tz), m.Summary)
			if m.EventID != "" {
				fmt.Fprintf(w, " (id: %s)", m.EventID)
			}
			if len(m.AffectedEntityIds) > 0 {
				fmt.Fprintf(w, " [entities: %s]", strings.Join(m.AffectedEntityIds, ", "))
			}
			fmt.Fprintln(w)
		}
	}
	if b := res.Budget; b != nil && (b.OmittedEntities > 0 || b.OmittedComponents > 0 || b.OmittedMemories > 0) {
		fmt.Fprintf(w, "\n[Budget omitted: entities=%d, components=%d, memories=%d]\n", b.OmittedEntities, b.OmittedComponents, b.OmittedMemories)
	}
	if len(res.Degraded) > 0 {
		fmt.Fprintf(w, "[Degraded lanes: %s]\n", strings.Join(res.Degraded, ", "))
	}
}
