package cli

import (
	"cmp"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/unicrons/tagctl/internal/log"
	"github.com/unicrons/tagctl/internal/provider"
	"github.com/unicrons/tagctl/internal/types"
)

const (
	flagQuiet = "quiet"

	// maxTargetRows is how many rows the targets table lists before it
	// truncates, unless --log-level info or debug asks for every row.
	maxTargetRows = 20

	// maxListedScope is how many regions or namespaces a row names before it
	// only counts them.
	maxListedScope = 3

	// notConfigured is the VIA of an account a plan writes to that no
	// configured provider covers.
	notConfigured = "no provider configured"
)

// stderrIsTerminal reports whether stderr is a terminal; tests replace it.
var stderrIsTerminal = func() bool { return log.IsTerminal(os.Stderr) }

// addQuietFlag registers --quiet on a command that prints the targets table.
func addQuietFlag(cmd *cobra.Command) {
	cmd.Flags().BoolP(flagQuiet, "q", false, "do not print the accounts and clusters about to be used")
}

// showTargets reports whether cmd prints the targets table: on a terminal, or
// anywhere with --log-level info or debug, and never with --quiet.
func showTargets(cmd *cobra.Command) bool {
	if quiet, _ := cmd.Flags().GetBool(flagQuiet); quiet {
		return false
	}
	return stderrIsTerminal() || log.GetLevel() >= log.LevelInfo
}

// targetKey identifies an account of one provider.
type targetKey struct{ provider, account string }

// targetRow is one line of the targets table; changes is -1 when the table
// has no CHANGES column.
type targetRow struct {
	provider.Target
	changes int
}

// targetsOf describes every provider. One that cannot describe itself still
// gets a row, with its name and account.
func targetsOf(providers []provider.Provider) []provider.Target {
	targets := make([]provider.Target, 0, len(providers))
	for _, p := range providers {
		if d, ok := p.(provider.Describer); ok {
			targets = append(targets, d.Target())
			continue
		}
		t := provider.Target{Provider: p.Name(), Identity: "-", Via: "-"}
		if a, ok := p.(interface{ AccountID() string }); ok {
			t.Account = a.AccountID()
		}
		targets = append(targets, t)
	}
	return targets
}

// scanRows is one row per target, in provider order.
func scanRows(targets []provider.Target) []targetRow {
	rows := make([]targetRow, len(targets))
	for i, t := range targets {
		rows[i] = targetRow{Target: t, changes: -1}
	}
	return rows
}

// applyRows keeps the targets the plan writes to, with the number of changes
// for each, and adds a row for every account of the plan no target covers.
func applyRows(targets []provider.Target, plan *types.Plan) []targetRow {
	counts := make(map[targetKey]int)
	for _, change := range plan.Changes {
		counts[targetKey{change.Resource.Provider, change.Resource.Account}]++
	}

	var rows []targetRow
	for _, t := range targets {
		key := targetKey{t.Provider, t.Account}
		if n, ok := counts[key]; ok {
			rows = append(rows, targetRow{Target: t, changes: n})
			delete(counts, key)
		}
	}

	missing := make([]targetRow, 0, len(counts))
	for key, n := range counts {
		missing = append(missing, targetRow{
			Target:  provider.Target{Provider: key.provider, Account: key.account, Identity: "-", Via: notConfigured},
			changes: n,
		})
	}
	slices.SortFunc(missing, func(a, b targetRow) int {
		return cmp.Or(cmp.Compare(a.Provider, b.Provider), cmp.Compare(a.Account, b.Account))
	})
	return append(rows, missing...)
}

// printTargets writes the targets table. Past maxTargetRows it lists the first
// rows and counts the rest, unless the log level is info or debug.
func printTargets(w io.Writer, rows []targetRow) {
	if len(rows) == 0 {
		return
	}
	c := paletteFor(w)
	withChanges := rows[0].changes >= 0

	fmt.Fprintf(w, "%s%sTargets (%d)%s\n", c.bold, c.cyan, len(rows), c.reset)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	header := "  PROVIDER\tACCOUNT\tIDENTITY\tVIA\tSCOPE"
	rule := "  ────────\t───────\t────────\t───\t─────"
	if withChanges {
		header += "\tCHANGES"
		rule += "\t───────"
	}
	fmt.Fprintln(tw, header)
	fmt.Fprintln(tw, rule)

	shown := rows
	if len(rows) > maxTargetRows && log.GetLevel() < log.LevelInfo {
		shown = rows[:maxTargetRows]
	}
	for _, r := range shown {
		line := fmt.Sprintf("  %s\t%s\t%s\t%s\t%s",
			printable(r.Provider), printable(r.Account), printable(r.Identity), printable(r.Via), printable(formatScope(r.Target)))
		if withChanges {
			line += fmt.Sprintf("\t%d", r.changes)
		}
		fmt.Fprintln(tw, line)
	}
	_ = tw.Flush()

	if hidden := len(rows) - len(shown); hidden > 0 {
		fmt.Fprintf(w, "  %s… and %d more (--log-level info lists them all)%s\n", c.dim, hidden, c.reset)
	}
	fmt.Fprintln(w)
}

// formatScope names the regions or namespaces of a target, or counts them
// when there are more than maxListedScope.
func formatScope(t provider.Target) string {
	kind := cmp.Or(t.ScopeKind, provider.ScopeRegions)
	switch n := len(t.Scope); {
	case n == 0:
		return "all " + kind
	case n > maxListedScope:
		return fmt.Sprintf("%d %s", n, kind)
	case kind == provider.ScopeNamespaces:
		return "ns " + strings.Join(t.Scope, ", ")
	default:
		return strings.Join(t.Scope, ", ")
	}
}
