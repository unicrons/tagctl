package cli

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/unicrons/tagctl/internal/engine"
	"github.com/unicrons/tagctl/internal/equivalence"
	"github.com/unicrons/tagctl/internal/types"
)

var diffCmd = &cobra.Command{
	Use:   "diff [baseline.json] [current.json]",
	Short: "Compare two scans and report compliance drift",
	Long: `Diff compares a baseline scan against a newer one and reports what moved:
findings that regressed, findings that were resolved, resources that appeared or
disappeared, and the change in compliance per tag and per account.

With no arguments it compares the two most recent scans in the output directory
(--output-dir). Scan files given as arguments are used as they are.

A compliance percentage on its own says little. Drift is what teams act on, and
what a pipeline can be gated on with --fail-on-regression.

Examples:
  # Compare the two most recent scans
  tagctl diff

  # Compare two specific scans
  tagctl diff output/scan-20260101-120000.json output/scan-20260201-120000.json

  # Compare the two most recent scans written by 'tagctl scan --output-dir reports'
  tagctl diff --output-dir reports

  # Fail the build if anything regressed
  tagctl diff --fail-on-regression

  # Machine-readable output
  tagctl diff -o json

  # One row per change, for a spreadsheet
  tagctl diff -o csv > drift.csv`,
	Args: cobra.MaximumNArgs(2),
	RunE: runDiff,
}

func init() {
	diffCmd.Flags().Bool("fail-on-regression", false, "exit 1 if any finding regressed")
	addOutputDirFlag(diffCmd, "directory to look for the most recent scans in")
}

func runDiff(cmd *cobra.Command, args []string) error {
	failOnRegression, _ := cmd.Flags().GetBool("fail-on-regression")

	format, err := outputFormatFor(cmd, formatTable, formatJSON, formatCSV)
	if err != nil {
		return err
	}

	outputDir, err := outputDirFor(cmd)
	if err != nil {
		return err
	}

	baselinePath, currentPath, err := resolveDiffInputs(outputDir, args)
	if err != nil {
		return err
	}

	baseline, err := LoadScanFile(baselinePath)
	if err != nil {
		return err
	}

	current, err := LoadScanFile(currentPath)
	if err != nil {
		return err
	}

	const diffConsequence = "new, removed and resolved counts may be wrong"
	warnPartialScan(os.Stderr, baselinePath, baseline, diffConsequence)
	warnPartialScan(os.Stderr, currentPath, current, diffConsequence)
	warnNoInventory(os.Stderr, baselinePath, baseline)
	warnNoInventory(os.Stderr, currentPath, current)

	result := engine.Diff(baseline, current)

	switch format {
	case formatJSON:
		if err := printJSON(result); err != nil {
			return err
		}
	case formatCSV:
		if err := writeDiffCSV(os.Stdout, result); err != nil {
			return err
		}
	default:
		printDiffTable(result, baselinePath, currentPath)
	}

	if failOnRegression && result.HasRegressions() {
		return gateFailed(fmt.Errorf("%d finding(s) regressed since the baseline", len(result.Regressions)))
	}

	return nil
}

// resolveDiffInputs works out which two scan files to compare. With no
// arguments it picks the two most recent scans in dir; with one, it treats it
// as the baseline and compares it against the most recent scan in dir.
func resolveDiffInputs(dir string, args []string) (baseline, current string, err error) {
	switch len(args) {
	case 2:
		return args[0], args[1], nil // #nosec G602 -- guarded by the switch on len(args)
	case 1:
		latest, findErr := findLatestScanIn(dir)
		if findErr != nil {
			return "", "", findErr
		}
		return args[0], latest, nil
	default:
		scans, findErr := findRecentScans(dir, 2)
		if findErr != nil {
			return "", "", findErr
		}
		if len(scans) < 2 {
			return "", "", fmt.Errorf("need two scans to compare, found %d in %s. Run 'tagctl scan' again to create a second one", len(scans), dir)
		}
		// findRecentScans returns newest first.
		return scans[1], scans[0], nil
	}
}

// findRecentScans returns up to limit scan files from dir, most recent first.
func findRecentScans(dir string, limit int) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("output directory %s not found. Run 'tagctl scan' first", dir)
		}
		return nil, fmt.Errorf("failed to read output directory: %w", err)
	}

	type scanFile struct {
		name    string
		modTime int64
	}

	files := make([]scanFile, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !isScanFileName(entry.Name()) {
			continue
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			continue
		}
		files = append(files, scanFile{name: entry.Name(), modTime: info.ModTime().UnixNano()})
	}

	sort.Slice(files, func(i, j int) bool { return files[i].modTime > files[j].modTime })

	paths := make([]string, 0, limit)
	for i := 0; i < len(files) && i < limit; i++ {
		paths = append(paths, filepath.Join(dir, files[i].name))
	}

	return paths, nil
}

// isScanFileName reports whether a file name looks like a scan result.
func isScanFileName(name string) bool {
	return strings.HasPrefix(name, "scan-") && strings.HasSuffix(name, ".json")
}

// LoadScanFile reads and parses a scan result from disk.
func LoadScanFile(path string) (*types.ScanResult, error) {
	// #nosec G304 -- the scan path is supplied by the user running the CLI.
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return nil, fmt.Errorf("failed to read scan file %s: %w", path, err)
	}

	var result types.ScanResult
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("failed to parse scan file %s: %w", path, err)
	}

	return &result, nil
}

// printJSON writes any value as indented JSON to stdout.
func printJSON(value any) error {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

func printDiffTable(result *types.DiffResult, baselinePath, currentPath string) {
	fmt.Printf("Baseline: %s (%s)\n", printable(baselinePath), result.BaselineScannedAt.Format("2006-01-02 15:04:05"))
	fmt.Printf("Current:  %s (%s)\n", printable(currentPath), result.CurrentScannedAt.Format("2006-01-02 15:04:05"))
	fmt.Println()

	delta := result.CompliancePctDelta()
	fmt.Printf("Compliance: %.1f%% → %.1f%% (%s)\n",
		result.CompliancePctBefore, result.CompliancePctAfter, signedPct(delta))
	fmt.Println()

	if result.IsClean() {
		fmt.Println("No drift: the two scans report the same findings.")
		return
	}

	fmt.Printf("Regressed: %d    Resolved: %d    Still failing: %d\n",
		len(result.Regressions), len(result.Resolved), result.Unchanged)
	if len(result.NewResources) > 0 || len(result.RemovedResources) > 0 {
		fmt.Printf("New resources: %d    Removed resources: %d\n",
			len(result.NewResources), len(result.RemovedResources))
	}
	fmt.Println()

	if len(result.Regressions) > 0 {
		fmt.Println("Regressions:")
		for _, f := range result.Regressions {
			fmt.Printf("  ✗ %s %s (%s) — %s\n",
				printable(f.Resource.Type), printable(f.Resource.ID), printable(f.Resource.Account), printable(f.Message()))
		}
		fmt.Println()
	}

	if len(result.Resolved) > 0 {
		fmt.Println("Resolved:")
		for _, f := range result.Resolved {
			fmt.Printf("  ✓ %s %s (%s) — tag '%s' is now compliant\n",
				printable(f.Resource.Type), printable(f.Resource.ID), printable(f.Resource.Account), printable(f.Tag))
		}
		fmt.Println()
	}

	printTagDeltas(result)
	printClassDeltas(result)
}

// printClassDeltas lists the resource classes whose compliance moved on a
// cloud, or that gained or lost resources there, worst first.
func printClassDeltas(result *types.DiffResult) {
	moved := make([]types.ClassDelta, 0, len(result.ByClass))
	for _, delta := range result.ByClass {
		if delta.Delta() != 0 || delta.TotalBefore != delta.TotalAfter {
			moved = append(moved, delta)
		}
	}
	if len(moved) == 0 {
		return
	}

	// Rows on both sides first, worst first; then classes new or gone on a cloud.
	both := func(d types.ClassDelta) bool { return d.TotalBefore > 0 && d.TotalAfter > 0 }
	sort.SliceStable(moved, func(i, j int) bool {
		if both(moved[i]) != both(moved[j]) {
			return both(moved[i])
		}
		return both(moved[i]) && moved[i].Delta() < moved[j].Delta()
	})

	fmt.Println("By class:")
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	for _, delta := range moved {
		fmt.Fprintf(w, "  %s\t%s\t%s → %s\t(%s)\n",
			delta.Class, equivalence.CloudName(delta.Cloud),
			classCell(delta.CompliancePctBefore, delta.TotalBefore),
			classCell(delta.CompliancePctAfter, delta.TotalAfter),
			classChange(delta))
	}
	_ = w.Flush()
	fmt.Println()
}

// classChange is the change column of a class row: the move in compliance,
// or whether the class is new or gone on that cloud.
func classChange(d types.ClassDelta) string {
	switch {
	case d.TotalBefore == 0:
		return "new"
	case d.TotalAfter == 0:
		return "gone"
	}
	return signedPct(d.Delta())
}

// classCell formats the compliance of a class on a cloud: its percentage and
// resource count, or a dash when the scan found none.
func classCell(pct float64, total int) string {
	if total == 0 {
		return "—"
	}
	return fmt.Sprintf("%.1f%% of %d", pct, total)
}

// printTagDeltas lists the tags whose compliance moved, worst first.
func printTagDeltas(result *types.DiffResult) {
	moved := make([]*types.TagDelta, 0, len(result.ByTag))
	for _, delta := range result.ByTag {
		if delta.Delta() != 0 {
			moved = append(moved, delta)
		}
	}
	if len(moved) == 0 {
		return
	}

	sort.Slice(moved, func(i, j int) bool {
		if moved[i].Delta() != moved[j].Delta() {
			return moved[i].Delta() < moved[j].Delta()
		}
		return moved[i].Tag < moved[j].Tag
	})

	fmt.Println("By tag:")
	for _, delta := range moved {
		fmt.Printf("  %-24s %5.1f%% → %5.1f%%  (%s)\n",
			printable(delta.Tag), delta.CompliancePctBefore, delta.CompliancePctAfter, signedPct(delta.Delta()))
	}
	fmt.Println()
}

// signedPct formats a percentage change with an explicit sign.
func signedPct(delta float64) string {
	switch {
	case delta > 0:
		return fmt.Sprintf("+%.1f%%", delta)
	case delta < 0:
		return fmt.Sprintf("%.1f%%", delta)
	default:
		return "no change"
	}
}

// Values of the change column of the diff CSV.
const (
	changeRegressed       = "regressed"
	changeResolved        = "resolved"
	changeNewResource     = "new_resource"
	changeRemovedResource = "removed_resource"
)

var diffCSVHeader = []string{"change", "resource_id", "resource_name", "resource_type", "provider", "account", "region", "tag", "reason", "value"}

// writeDiffCSV writes one row per regression, resolved finding, new resource
// and removed resource; the change column tells them apart. Resource rows
// leave tag, reason and value empty. Cells come from the cloud account, so
// they go through csvSafe like the scan CSV.
func writeDiffCSV(w io.Writer, result *types.DiffResult) error {
	cw := csv.NewWriter(w)
	if err := cw.Write(diffCSVHeader); err != nil {
		return err
	}
	write := func(change string, r types.Resource, tag, reason, value string) error {
		row := []string{change, r.ID, r.Name, r.Type, r.Provider, r.Account, r.Region, tag, reason, value}
		for i := range row {
			row[i] = csvSafe(row[i])
		}
		return cw.Write(row)
	}
	for _, f := range result.Regressions {
		if err := write(changeRegressed, f.Resource, f.Tag, string(f.Reason), f.Actual); err != nil {
			return err
		}
	}
	for _, f := range result.Resolved {
		if err := write(changeResolved, f.Resource, f.Tag, string(f.Reason), f.Actual); err != nil {
			return err
		}
	}
	for _, r := range result.NewResources {
		if err := write(changeNewResource, r, "", "", ""); err != nil {
			return err
		}
	}
	for _, r := range result.RemovedResources {
		if err := write(changeRemovedResource, r, "", "", ""); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}
