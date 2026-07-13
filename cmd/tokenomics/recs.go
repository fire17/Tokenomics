package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"tokenomics/internal/core/safeio"
	"tokenomics/internal/tui"
)

// runRecs is the headless recommendation-order control surface (Goal 3b: every
// TUI capability drivable from the CLI so agents never launch the interactive
// dashboard). It reads and writes the SAME rec_order.json the TUI reorder
// feature ('r' / mouse-drag) uses, so a CLI reorder and an interactive one are
// interchangeable:
//
//	tokenomics recs [list] [--json]     — list recs in effective display order
//	tokenomics recs order               — print the persisted rec-ID order (one per line)
//	tokenomics recs order <id,id,...>   — set the full display order
//	tokenomics recs move <id> <pos>     — move one rec to 1-based position <pos>
//	tokenomics recs set <id> <status>   — override a rec's status (see recs_override.go)
//	tokenomics recs status [--json]     — detected vs effective status + provenance
//	tokenomics recs status --ledger     — + P2c ledger state (idea-only / installed-untested / active-tested)
//	tokenomics recs add --title …       — author a new local rec (see recs_add.go)
//	tokenomics recs install <id> --dry-run  — print the dry-run install plan (see recs_install.go)
//	tokenomics recs reset               — clear the custom order (revert to Rank order)
//	tokenomics recs path                — print the rec_order.json path
//
// The order is PURELY PRESENTATIONAL — it changes display order only, never the
// effective active set or any tokenomics figure (that lives in the policy, via
// `tokenomics apply`). Provider defaults to native so it works offline.
func runRecs(args []string, stdout, stderr *os.File) int {
	sub := "list"
	rest := args
	if len(args) > 0 {
		sub = args[0]
		rest = args[1:]
	}

	switch sub {
	case "list", "ls":
		return recsList(rest, stdout, stderr)
	case "order":
		if len(rest) == 0 {
			for _, id := range tui.LoadRecOrder() {
				fmt.Fprintln(stdout, id)
			}
			return 0
		}
		// Accept either a single comma-joined arg or space-separated IDs.
		order := splitIDs(rest)
		if err := tui.SaveRecOrder(order); err != nil {
			fmt.Fprintf(stderr, "recs: write order: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "order set (%d recs)\n", len(order))
		return 0
	case "move":
		return recsMove(rest, stdout, stderr)
	case "set":
		return runRecsSet(rest, stdout, stderr)
	case "status":
		return runRecsStatus(rest, stdout, stderr)
	case "add":
		return runRecsAdd(rest, stdout, stderr)
	case "install":
		return runRecsInstall(rest, stdout, stderr)
	case "reset", "clear":
		if err := tui.SaveRecOrder(nil); err != nil {
			fmt.Fprintf(stderr, "recs: reset: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, "order reset to catalog default")
		return 0
	case "path":
		p, err := safeio.ConfigPath(tui.RecOrderFileName)
		if err != nil {
			fmt.Fprintf(stderr, "recs: path: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, p)
		return 0
	default:
		fmt.Fprintf(stderr, "unknown recs subcommand %q (list|order|move|set|status|add|reset|path)\n", sub)
		return 2
	}
}

// recsList prints the catalog in effective display order: "<n> <id>  ×<mult>  <title>".
// With --json it emits the ordered catalog entries as a JSON array.
func recsList(args []string, stdout, stderr *os.File) int {
	asJSON := false
	provider := "native"
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--json":
			asJSON = true
		case "--provider":
			if i+1 < len(args) {
				i++
				provider = args[i]
			}
		default:
			fmt.Fprintf(stderr, "recs list: unexpected argument %q\n", args[i])
			return 2
		}
	}
	snap, code, ok := assembleSnapshot(provider, stderr)
	if !ok {
		return code
	}
	ordered := tui.ApplyRecOrder(snap.Catalog, tui.LoadRecOrder())
	if asJSON {
		data, err := json.MarshalIndent(ordered, "", "  ")
		if err != nil {
			fmt.Fprintf(stderr, "recs list: encode: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, string(data))
		return 0
	}
	// Every separator aligns as a column across ALL lines: the title is padded to
	// the longest title in this listing so the trailing " · <scope>" dot sits in
	// one vertical line (fmt string width counts runes).
	maxTitle := 0
	for _, e := range ordered {
		if l := len([]rune(e.Title)); l > maxTitle {
			maxTitle = l
		}
	}
	for i, e := range ordered {
		// Columns: <n> <id> ×<mult> <NN%> <title> · <scope>. The savings % is the
		// programmatic figure (snapshot.SavingsPercent); scope trails the title as
		// its short "what it saves on" one-liner (omitted when empty).
		line := fmt.Sprintf("%2d  %-22s ×%-5s %3d%%  %-*s", i+1, e.ID,
			strconv.FormatFloat(e.EffectiveMultiplier, 'g', 3, 64), e.SavingsPercent(),
			maxTitle, e.Title)
		if sc := strings.TrimSpace(e.Scope); sc != "" {
			line += " · " + sc
		}
		fmt.Fprintln(stdout, strings.TrimRight(line, " "))
	}
	return 0
}

// recsMove moves a single rec to a 1-based display position, seeding the order
// from the current catalog when no custom order exists yet so a single move is
// well-defined against the full list.
func recsMove(args []string, stdout, stderr *os.File) int {
	if len(args) < 2 {
		fmt.Fprintln(stderr, "usage: tokenomics recs move <id> <pos>")
		return 2
	}
	id := args[0]
	pos, err := strconv.Atoi(args[1])
	if err != nil || pos < 1 {
		fmt.Fprintf(stderr, "recs move: position must be a positive integer, got %q\n", args[1])
		return 2
	}
	// Seed the working order from the persisted order, falling back to the
	// catalog's effective order so a first move covers every rec.
	order := tui.LoadRecOrder()
	if len(order) == 0 {
		snap, code, ok := assembleSnapshot("native", stderr)
		if !ok {
			return code
		}
		for _, e := range snap.Catalog {
			order = append(order, e.ID)
		}
	}
	// Remove id if present, then insert at the clamped target index.
	found := false
	next := order[:0:0]
	for _, x := range order {
		if x == id {
			found = true
			continue
		}
		next = append(next, x)
	}
	if !found {
		fmt.Fprintf(stderr, "recs move: unknown rec id %q (see `tokenomics recs list`)\n", id)
		return 2
	}
	idx := pos - 1
	if idx > len(next) {
		idx = len(next)
	}
	next = append(next[:idx], append([]string{id}, next[idx:]...)...)
	if err := tui.SaveRecOrder(next); err != nil {
		fmt.Fprintf(stderr, "recs move: write order: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "moved %s to position %d\n", id, idx+1)
	return 0
}

// splitIDs accepts a rec-id list as either one comma-joined token or several
// space-separated tokens (or a mix), trimming blanks.
func splitIDs(args []string) []string {
	var out []string
	for _, a := range args {
		for _, p := range strings.Split(a, ",") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}
