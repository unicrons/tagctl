package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/demo"
	"github.com/unicrons/tagctl/internal/engine"
	"github.com/unicrons/tagctl/internal/provider"
	"github.com/unicrons/tagctl/internal/types"
)

var applyCmd = &cobra.Command{
	Use:   "apply",
	Short: "Apply planned tag changes",
	Long: `Apply executes the changes from a previously generated plan.

Tags are only removed with --allow-removals. Without it the additions and
updates are applied and every removal in the plan is skipped: a rename then
adds the new key and keeps the old one.

Before applying, it will:
  • Load the plan file and reject any change it cannot perform
  • Connect to the configured providers
  • Show a summary of changes and the accounts and clusters it writes to,
    with the identity used and the number of changes for each
  • Ask for confirmation (unless --auto-approve is set), or about each
    resource with --interactive

Examples:
  # Apply the latest plan
  tagctl apply

  # Apply a specific plan file
  tagctl apply --plan output/plan-20240201-143052.json

  # Apply the latest plan of another directory
  tagctl apply --output-dir reports

  # Also perform the removals of the plan (renamed and forbidden tags)
  tagctl apply --allow-removals

  # Apply without confirmation
  tagctl apply --auto-approve

  # Decide resource by resource
  tagctl apply --interactive

  # Only the changes of one provider, with its flags
  tagctl apply aws --profile production
  tagctl apply aws --role arn:aws:iam::123456789012:role/TagWriter
  tagctl apply k8s --context prod`,
	RunE: runApply,
}

// applyAWSCmd applies the plan changes of AWS resources only.
var applyAWSCmd = newProviderCommand(providerAWS, "aws", nil, "Apply the planned changes to AWS resources only", `  tagctl apply aws
  tagctl apply aws --role arn:aws:iam::123456789012:role/TagctlApply --mfa`,
	runApply, addApplyFlags, func(cmd *cobra.Command) {
		addAWSAuthFlags(cmd)
		addOrganizationFlags(cmd)
	})

// applyKubernetesCmd applies the plan changes of Kubernetes resources only.
var applyKubernetesCmd = newProviderCommand(providerKubernetes, "k8s", []string{providerKubernetes}, "Apply the planned changes to Kubernetes resources only", `  tagctl apply k8s
  tagctl apply k8s --context prod`,
	runApply, addApplyFlags, addKubernetesFlags)

// applyGCPCmd applies the plan changes of Google Cloud resources only.
var applyGCPCmd = newProviderCommand(providerGCP, "gcp", []string{"google"}, "Apply the planned changes to Google Cloud resources only", `  tagctl apply gcp
  tagctl apply gcp --impersonate-service-account tagctl-apply@my-project.iam.gserviceaccount.com`,
	runApply, addApplyFlags, func(cmd *cobra.Command) {
		addGCPFlags(cmd)
		addGCPDiscoveryFlags(cmd)
	})

// applyAzureCmd applies the plan changes of Azure resources only.
var applyAzureCmd = newProviderCommand(providerAzure, "azure", []string{"az"}, "Apply the planned changes to Azure resources only", `  tagctl apply azure
  tagctl apply azure --subscription-id 00000000-0000-0000-0000-000000000000
  tagctl apply azure --sp-env-auth`,
	runApply, addApplyFlags, addAzureFlags)

func init() {
	applyCmd.Args = cobra.NoArgs
	addApplyFlags(applyCmd)
	deprecateProviderFlags(applyCmd, addAWSAuthFlags, "aws")
	deprecateProviderFlags(applyCmd, addKubernetesFlags, "k8s")
	applyCmd.AddCommand(applyAWSCmd, applyAzureCmd, applyGCPCmd, applyKubernetesCmd)
}

// addApplyFlags registers the flags apply shares with its provider subcommands.
func addApplyFlags(cmd *cobra.Command) {
	cmd.Flags().String("plan", "", "plan file to apply (default: latest in --output-dir)")
	addOutputDirFlag(cmd, "directory to look for the latest plan in")
	cmd.Flags().Bool("auto-approve", false, "skip confirmation prompt")
	cmd.Flags().BoolP("interactive", "i", false, "review the plan resource by resource and apply only the approved changes")
	cmd.Flags().Bool("mock", false, "use mock applier for demonstration")
	cmd.Flags().Bool(allowRemovalsFlag, false, "remove the tags the plan removes (skipped by default)")
	addQuietFlag(cmd)
}

func runApply(cmd *cobra.Command, args []string) error {
	planFile, _ := cmd.Flags().GetString("plan")
	autoApprove, _ := cmd.Flags().GetBool("auto-approve")
	useMock, _ := cmd.Flags().GetBool("mock")
	interactive, _ := cmd.Flags().GetBool("interactive")

	if _, err := outputFormatFor(cmd, formatTable); err != nil {
		return err
	}
	if err := checkInteractive(interactive, autoApprove); err != nil {
		return err
	}

	outputDir, err := outputDirFor(cmd)
	if err != nil {
		return err
	}

	ctx, stop := signalContext()
	defer stop()

	printBanner()

	// Find plan file
	if planFile == "" {
		planFile, err = FindLatestPlanInDir(outputDir)
		if err != nil {
			return err
		}
	}

	// Load plan with spinner
	spinner := NewSpinner("Loading plan...")
	spinner.Start()

	plan, err := loadPlan(planFile)
	if err != nil {
		spinner.Fail("Failed to load plan")
		return fmt.Errorf("failed to load plan: %w", err)
	}
	spinner.Success(fmt.Sprintf("Loaded plan with %d changes", len(plan.Changes)))

	if plan.IsEmpty() {
		fmt.Println("Plan has no changes to apply.")
		return nil
	}

	plan, otherProviders := onlyProviderChanges(plan, providerOf(cmd))
	printOtherProviderChanges(otherProviders, providerOf(cmd))

	allowRemovals, _ := cmd.Flags().GetBool(allowRemovalsFlag)
	plan, skippedRemovals := withoutRemovals(plan, allowRemovals)

	if plan.IsEmpty() {
		printPlanSummary(planFile, plan)
		printRemovalSummary(os.Stderr, planFile, plan, skippedRemovals)
		printSkippedRemovals(os.Stdout, skippedRemovals)
		return nil
	}

	cfg, err := loadConfigWithFlags(cmd)
	if err != nil {
		return err
	}

	limitOrganizationToPlan(cfg, plan)
	limitGCPOrganizationToPlan(cfg, plan)
	limitAzureToPlan(cfg, plan)

	// A mock apply is used when asked for, or when no provider is configured.
	simulated := useMock || !hasConfiguredProviders(cfg)

	// The providers are connected before the prompt, so the operator confirms
	// with the accounts and identities in front of them.
	providers, err := applyProviders(ctx, cfg, simulated)
	if err != nil {
		return err
	}

	printPlanSummary(planFile, plan)
	if !simulated && showTargets(cmd) {
		fmt.Fprintln(os.Stderr)
		printTargets(os.Stderr, applyRows(targetsOf(providers), plan))
	}
	printRemovalSummary(os.Stderr, planFile, plan, skippedRemovals)

	plan, skipped, err := approvePlan(ctx, plan, interactive, autoApprove)
	if err != nil || plan.IsEmpty() {
		return err
	}

	fmt.Fprint(os.Stderr, "\nApplying changes...\n\n")

	applier := buildApplier(providers, plan, simulated)

	result, err := applier.Apply(ctx, plan)
	if err != nil {
		return fmt.Errorf("apply failed: %w", err)
	}

	if simulated {
		printSimulatedProgress(plan)
	}

	printApplyResult(result, skipped)
	if result.ErrorCount > 0 {
		err = fmt.Errorf("%d of %d changes failed", result.ErrorCount, result.TotalChanges)
	}
	printSkippedRemovals(os.Stdout, skippedRemovals)
	return err
}

// printSimulatedProgress prints every change as applied: the mock applier has
// no callback to report them one by one.
func printSimulatedProgress(plan *types.Plan) {
	for i, change := range plan.Changes {
		fmt.Printf("  [%d/%d] %s (%s) ✓\n", i+1, len(plan.Changes), changeTarget(change), describeChange(change))
	}
}

// changeTarget names the resource of a change in a progress or failure line.
// changeTarget names what a change writes to: the ARN when the resource has
// one, since that, not the ID, is what most AWS tagging calls address, and the
// provider, account and region otherwise. A plan edited to show a harmless ID
// next to another resource's ARN then shows the ARN.
func changeTarget(change types.TagChange) string {
	return printable(change.Resource.Type) + " " + printable(change.Resource.Identity())
}

func checkInteractive(interactive, autoApprove bool) error {
	if !interactive {
		return nil
	}
	if autoApprove {
		return errors.New("--interactive and --auto-approve cannot be used together")
	}
	if !stdinIsTerminal() {
		return errors.New("--interactive needs a terminal on stdin; use --auto-approve to apply without prompts")
	}
	return nil
}

// approvePlan returns the changes the operator approved: all of them with
// --auto-approve, those approved one by one with --interactive, otherwise all
// or none after one prompt. skipped counts the changes declined in a review.
func approvePlan(ctx context.Context, plan *types.Plan, interactive, autoApprove bool) (approved *types.Plan, skipped int, err error) {
	switch {
	case interactive:
		return approveInteractively(ctx, plan)
	case autoApprove:
		return plan, 0, nil
	default:
		approved, err = approveWhole(ctx, plan)
		return approved, 0, err
	}
}

// approveInteractively returns the plan reduced to the changes approved in the
// review, empty when there are none, and how many changes were skipped.
func approveInteractively(ctx context.Context, plan *types.Plan) (*types.Plan, int, error) {
	review, err := reviewChanges(ctx, os.Stderr, applyInput, plan)
	if err != nil {
		return nil, 0, err
	}
	printReviewSummary(os.Stderr, review)

	approved := review.approvedPlan(plan)
	if err = engine.ValidatePlan(approved); err != nil {
		return nil, 0, err
	}
	if approved.IsEmpty() {
		fmt.Fprintln(os.Stderr, "No changes approved, nothing applied.")
	}
	return approved, review.skippedChanges(), nil
}

// approveWhole returns the plan when the operator confirms it and an empty
// one otherwise.
func approveWhole(ctx context.Context, plan *types.Plan) (*types.Plan, error) {
	confirmed, err := confirmApply(ctx, applyInput)
	if err != nil {
		return nil, err
	}
	if !confirmed {
		fmt.Fprintln(os.Stderr, "Apply cancelled.")
		return &types.Plan{}, nil
	}
	return plan, nil
}

// printPlanSummary describes the plan about to be applied on stderr.
func printPlanSummary(planFile string, plan *types.Plan) {
	summary := plan.Summarize()
	fmt.Fprintf(os.Stderr, "Applying plan from %s\n", printable(planFile))
	fmt.Fprintf(os.Stderr, "Plan created at: %s\n", plan.CreatedAt.Format("2006-01-02 15:04:05"))
	fmt.Fprintf(os.Stderr, "Accounts written to: %s\n\n", printable(strings.Join(planAccounts(plan), ", ")))
	fmt.Fprintf(os.Stderr, "Changes to apply:\n")
	fmt.Fprintf(os.Stderr, "  • %d resources will be modified\n", summary.TotalResources)
	fmt.Fprintf(os.Stderr, "  • %d tags will be added\n", summary.TagsAdded)
	fmt.Fprintf(os.Stderr, "  • %d tags will be updated\n", summary.TagsUpdated)
}

// planAccounts lists the provider and account of every change, so the
// operator sees where the plan writes before approving it.
func planAccounts(plan *types.Plan) []string {
	seen := map[string]bool{}
	var accounts []string
	for i := range plan.Changes {
		r := &plan.Changes[i].Resource
		name := r.Provider
		if r.Account != "" {
			name += "/" + r.Account
		}
		if !seen[name] {
			seen[name] = true
			accounts = append(accounts, name)
		}
	}
	sort.Strings(accounts)
	return accounts
}

// confirmApply asks the operator to confirm before any tag is written. Ctrl-C
// at the prompt cancels ctx, which returns at once instead of waiting for Enter.
func confirmApply(ctx context.Context, in io.Reader) (bool, error) {
	fmt.Fprint(os.Stderr, "Do you want to apply these changes? [y/N]: ")

	type answer struct {
		line string
		err  error
	}
	answers := make(chan answer, 1)
	go func() {
		line, err := bufio.NewReader(in).ReadString('\n')
		answers <- answer{line: line, err: err}
	}()

	select {
	case <-ctx.Done():
		return false, fmt.Errorf("apply cancelled: %w", ctx.Err())
	case got := <-answers:
		if got.err != nil {
			return false, fmt.Errorf("failed to read response: %w", got.err)
		}
		response := strings.TrimSpace(strings.ToLower(got.line))
		return response == "y" || response == "yes", nil
	}
}

// applyProviders connects to the configured providers, or to none when the
// apply is simulated.
func applyProviders(ctx context.Context, cfg *config.Config, simulated bool) ([]provider.Provider, error) {
	if simulated {
		return nil, nil
	}

	spinner := NewSpinner("Initializing cloud providers...")
	spinner.Start()

	providers, err := initProviders(ctx, cfg, nil)
	if err != nil {
		spinner.Fail("Failed to initialize providers")
		return nil, err
	}
	spinner.Success(fmt.Sprintf("Initialized %d provider(s)", len(providers)))
	return providers, nil
}

// buildApplier returns the applier to run the plan with: a mock one when
// simulating, otherwise a real applier wired to the providers.
func buildApplier(providers []provider.Provider, plan *types.Plan, simulated bool) engine.Applier {
	if simulated {
		return demo.Applier{}
	}

	applier := engine.NewApplier(providers)

	// Report each change as it is applied.
	changeIndex := 0
	applier.SetCallback(func(change types.TagChange, success bool, err error) {
		changeIndex++
		status := "✓"
		if !success {
			status = "✗"
		}
		fmt.Printf("  [%d/%d] %s (%s) %s\n", changeIndex, len(plan.Changes), changeTarget(change), describeChange(change), status)
		if err != nil {
			fmt.Printf("         Error: %s\n", printable(err.Error()))
		}
	})

	return applier
}

// printApplyResult prints the totals and any failures from an apply run.
// skipped counts the changes declined in an interactive review.
func printApplyResult(result *engine.ApplyResult, skipped int) {
	fmt.Println()
	fmt.Println("━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━")
	fmt.Printf("Applied successfully: %d changes\n", result.SuccessCount)
	if skipped > 0 {
		fmt.Printf("Skipped: %d changes\n", skipped)
	}
	fmt.Printf("Errors: %d\n", result.ErrorCount)
	fmt.Printf("Duration: %s\n", result.Duration.Round(time.Millisecond))

	if result.ErrorCount > 0 {
		fmt.Println()
		fmt.Println("Failed changes:")
		for _, e := range result.Errors {
			fmt.Printf("  • %s: %s - %s\n", changeTarget(e.Change), printable(e.Change.Tag), printable(e.Error))
		}
	}

	fmt.Println()
	fmt.Println("Run 'tagctl scan' to verify compliance.")
}

func loadPlan(path string) (*types.Plan, error) {
	// #nosec G304 -- the plan path is supplied by the user running the CLI.
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return nil, err
	}

	var plan types.Plan
	if err := json.Unmarshal(data, &plan); err != nil {
		return nil, err
	}
	if err := engine.ValidatePlan(&plan); err != nil {
		return nil, err
	}

	return &plan, nil
}
