package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/provider"
)

var authCmd = &cobra.Command{
	Use:   "auth",
	Short: "Check the identities and permissions tagctl would use",
	Long: `Auth resolves the credentials of every configured AWS account, GCP project,
Azure subscription and Kubernetes cluster exactly as scan does, without
listing any resource.

  tagctl auth whoami   the identity of each account and cluster
  tagctl auth check    the identity, then the permissions scan (and with
                       --apply, apply) needs, with what a denial would cost`,
	Args: cobra.NoArgs,
}

var authCheckCmd = &cobra.Command{
	Use:   "check",
	Short: "Check credentials and permissions before a scan or apply",
	Long: `Check connects to every configured AWS account, GCP project, Azure
subscription and Kubernetes cluster, then evaluates the permissions tagctl
needs without calling them:

  AWS          every action of the shipped TagctlScan policy (plus TagctlApply
               with --apply), simulated with iam:SimulatePrincipalPolicy against
               the role or user in use. The identity needs that action on
               itself; without it only the identity is checked.
  GCP          projects.testIamPermissions with the permissions of the
               shipped custom roles.
  Azure        the actions the identity's role assignments grant on the
               subscription (Microsoft.Authorization/permissions), against
               the shipped custom roles; deny assignments are not seen.
  Kubernetes   one SelfSubjectAccessReview per resource type and namespace:
               list (get for configured namespaces), and patch with --apply.

The simulation does not see resource-based policies, conditions or
organization SCPs, so an action it allows can still be denied.

Exit codes: 0 everything allowed (or not checkable), 1 something denied,
2 an account or cluster could not be reached.

Examples:
  tagctl auth check
  tagctl auth check --apply
  tagctl auth check -p prod --role arn:aws:iam::123456789012:role/TagctlScan
  tagctl auth check --context prod -o json
  tagctl auth check --subscription-id 00000000-0000-0000-0000-000000000000 --apply`,
	Args: cobra.NoArgs,
	RunE: runAuthCheck,
}

var authWhoamiCmd = &cobra.Command{
	Use:   "whoami",
	Short: "Show the identity of every configured account and cluster",
	Long: `Whoami connects to every configured AWS account, GCP project, Azure
subscription and Kubernetes cluster and prints the same table scan prints
before discovery, on stdout.

Examples:
  tagctl auth whoami
  tagctl auth whoami -p prod -o json`,
	Args: cobra.NoArgs,
	RunE: runAuthWhoami,
}

func init() {
	authCheckCmd.Flags().Bool("apply", false, "also check the permissions apply needs")
	for _, cmd := range []*cobra.Command{authCheckCmd, authWhoamiCmd} {
		addAWSAuthFlags(cmd)
		addOrganizationFlags(cmd)
		addGCPFlags(cmd)
		addGCPDiscoveryFlags(cmd)
		addAzureFlags(cmd)
		addKubernetesFlags(cmd)
	}
	authCmd.AddCommand(authCheckCmd, authWhoamiCmd)
}

// connection is one configured account or cluster and what connecting to it gave.
type connection struct {
	label        string
	providerName string
	account      string
	provider     provider.Provider
	err          error
}

// connectEach connects to every configured account and cluster, keeping going
// after a failure so each one is reported.
func connectEach(ctx context.Context, cfg *config.Config) []connection {
	conns := make([]connection, 0, len(cfg.Clouds.AWS)+len(cfg.Clouds.Kubernetes))
	for _, account := range cfg.Clouds.AWS {
		p, err := newAWSProvider(ctx, account)
		conns = append(conns, connection{label: awsLabel(account), provider: p, err: err})
	}
	members, err := organizationMembers(ctx, cfg, nil)
	if err != nil {
		conns = append(conns, connection{label: providerAWS + " organization", err: err})
	}
	conns = append(conns, connectMembers(ctx, members)...)
	for _, project := range cfg.Clouds.GCP {
		label := providerGCP + " (default project)"
		if project.Project != "" {
			label = providerGCP + " " + project.Project
		}
		p, gcpErr := newGCPProvider(ctx, project)
		conns = append(conns, connection{label: label, provider: p, err: gcpErr})
	}
	projects, err := gcpMembers(ctx, cfg)
	if err != nil {
		conns = append(conns, connection{label: providerGCP + " organization", err: err})
	}
	conns = append(conns, connectGCPMembers(ctx, projects)...)
	named, _ := azureEntries(cfg)
	for _, account := range named {
		p, azureErr := newAzureProvider(ctx, account)
		conns = append(conns, connection{label: azureLabel(account), provider: p, err: azureErr})
	}
	subscriptions, err := azureMembers(ctx, cfg)
	if err != nil {
		conns = append(conns, connection{label: azureLabel(config.AzureAccount{}), err: err})
	}
	conns = append(conns, connectAzureMembers(ctx, subscriptions)...)
	for _, cluster := range cfg.Clouds.Kubernetes {
		p, err := newKubernetesProvider(ctx, cluster)
		conns = append(conns, connection{label: providerKubernetes + " " + cluster.Name, provider: p, err: err})
	}
	return conns
}

// awsLabel names an account before its id is known.
func awsLabel(account config.AWSAccount) string {
	switch {
	case account.RoleARN != "":
		return providerAWS + " " + account.RoleARN
	case account.Profile != "":
		return providerAWS + " profile " + account.Profile
	default:
		return providerAWS + " (sdk chain)"
	}
}

// authResult is one account or cluster in the output of auth check and whoami.
type authResult struct {
	Provider  string   `json:"provider"`
	Account   string   `json:"account,omitempty"`
	Identity  string   `json:"identity,omitempty"`
	Via       string   `json:"via,omitempty"`
	Scope     []string `json:"scope,omitempty"`
	Error     string   `json:"error,omitempty"`
	Checked   int      `json:"checked,omitempty"`
	Denied    []string `json:"denied,omitempty"`
	Impact    []string `json:"impact,omitempty"`
	Unchecked string   `json:"unchecked,omitempty"`

	label string
}

func (r authResult) failed() bool { return r.Error != "" }

// prepareAuth loads the config with the command's flags and connects to
// every account and cluster.
func prepareAuth(cmd *cobra.Command) (context.Context, context.CancelFunc, []connection, string, error) {
	format, err := outputFormatFor(cmd, formatTable, formatJSON)
	if err != nil {
		return nil, nil, nil, "", err
	}
	cfg, err := loadConfigWithFlags(cmd)
	if err != nil {
		return nil, nil, nil, "", err
	}
	if !hasConfiguredProviders(cfg) {
		return nil, nil, nil, "", errors.New("no AWS account or Kubernetes cluster is configured; add one to tagctl.yaml or pass --profile or --context")
	}
	ctx, stop := signalContext()
	spinner := NewSpinner("Connecting to the configured accounts and clusters...")
	spinner.Start()
	conns := connectEach(ctx, cfg)
	spinner.Success(fmt.Sprintf("Connected to %d of %d", countConnected(conns), len(conns)))
	return ctx, stop, conns, format, nil
}

func countConnected(conns []connection) int {
	n := 0
	for _, c := range conns {
		if c.err == nil {
			n++
		}
	}
	return n
}

// identityResult describes one connection without checking permissions.
func identityResult(c connection) authResult {
	r := authResult{label: c.label}
	if c.err != nil {
		r.Provider, _, _ = strings.Cut(c.label, " ")
		r.Error = c.err.Error()
		return r
	}
	t := targetsOf([]provider.Provider{c.provider})[0]
	r.Provider, r.Account, r.Identity, r.Via, r.Scope = t.Provider, t.Account, t.Identity, t.Via, t.Scope
	return r
}

func runAuthWhoami(cmd *cobra.Command, _ []string) error {
	_, stop, conns, format, err := prepareAuth(cmd)
	if err != nil {
		return err
	}
	defer stop()

	results := make([]authResult, len(conns))
	for i, c := range conns {
		results[i] = identityResult(c)
	}
	if format == formatJSON {
		if err = printJSON(results); err != nil {
			return err
		}
	} else {
		var rows []targetRow
		for _, c := range conns {
			if c.err == nil {
				rows = append(rows, scanRows(targetsOf([]provider.Provider{c.provider}))...)
			}
		}
		printTargets(os.Stdout, rows)
		printAuthFailures(os.Stdout, results)
	}
	return authOutcome(results)
}

func runAuthCheck(cmd *cobra.Command, _ []string) error {
	ctx, stop, conns, format, err := prepareAuth(cmd)
	if err != nil {
		return err
	}
	defer stop()
	write, _ := cmd.Flags().GetBool("apply")

	results := make([]authResult, len(conns))
	for i, c := range conns {
		results[i] = identityResult(c)
		if c.err != nil {
			continue
		}
		checker, ok := c.provider.(provider.AccessChecker)
		if !ok {
			results[i].Unchecked = "this provider cannot check its permissions"
			continue
		}
		report, checkErr := checker.CheckAccess(ctx, write)
		if checkErr != nil {
			results[i].Error = checkErr.Error()
			continue
		}
		results[i].Checked, results[i].Denied, results[i].Impact, results[i].Unchecked =
			report.Checked, report.Denied, report.Impact, report.Unchecked
	}

	if format == formatJSON {
		if err = printJSON(results); err != nil {
			return err
		}
	} else {
		printAuthCheck(os.Stdout, results, write)
	}
	return authOutcome(results)
}

// authOutcome is exit 2 when an account or cluster failed, 1 when a
// permission is denied, 0 otherwise.
func authOutcome(results []authResult) error {
	failed, denied := 0, 0
	for _, r := range results {
		if r.failed() {
			failed++
		}
		if len(r.Denied) > 0 {
			denied++
		}
	}
	switch {
	case failed > 0:
		return fmt.Errorf("%d of %d account(s) and cluster(s) could not be checked", failed, len(results))
	case denied > 0:
		return gateFailed(fmt.Errorf("%d account(s) or cluster(s) lack permissions tagctl needs", denied))
	default:
		return nil
	}
}

// printAuthFailures lists the accounts and clusters that could not be reached.
func printAuthFailures(w io.Writer, results []authResult) {
	c := paletteFor(w)
	for _, r := range results {
		if r.failed() {
			fmt.Fprintf(w, "%s✗%s %s: %s\n", c.red, c.reset, printable(r.label), printable(r.Error))
		}
	}
}

// printAuthCheck writes one block per account or cluster.
func printAuthCheck(w io.Writer, results []authResult, write bool) {
	c := paletteFor(w)
	scope := "scan"
	if write {
		scope = "scan+apply"
	}
	for _, r := range results {
		title := r.label
		if r.Account != "" {
			title = r.Provider + " " + r.Account
		}
		fmt.Fprintf(w, "%s%s%s\n", c.bold, printable(title), c.reset)
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		switch {
		case r.Identity == "" && r.failed():
			fmt.Fprintf(tw, "  identity\t%s✗ %s%s\n", c.red, printable(r.Error), c.reset)
		default:
			fmt.Fprintf(tw, "  identity\t%s via %s\t%s✓%s\n", printable(r.Identity), printable(r.Via), c.green, c.reset)
			printAccessLines(tw, r, scope, c)
		}
		_ = tw.Flush()
		fmt.Fprintln(w)
	}
}

func printAccessLines(w io.Writer, r authResult, scope string, c palette) {
	switch {
	case r.failed():
		fmt.Fprintf(w, "  %s\t%s✗ %s%s\n", scope, c.red, printable(r.Error), c.reset)
	case r.Unchecked != "":
		fmt.Fprintf(w, "  %s\t%snot checked: %s%s\n", scope, c.yellow, printable(r.Unchecked), c.reset)
	case len(r.Denied) == 0:
		fmt.Fprintf(w, "  %s\t%d/%d allowed\t%s✓%s\n", scope, r.Checked, r.Checked, c.green, c.reset)
	default:
		fmt.Fprintf(w, "  %s\t%d/%d allowed\t%s✗%s\n", scope, r.Checked-len(r.Denied), r.Checked, c.red, c.reset)
		fmt.Fprintf(w, "  denied\t%s\n", printable(strings.Join(r.Denied, ", ")))
		for i, impact := range r.Impact {
			label := ""
			if i == 0 {
				label = "impact"
			}
			fmt.Fprintf(w, "  %s\t%s\n", label, printable(impact))
		}
	}
}
