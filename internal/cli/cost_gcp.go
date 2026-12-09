package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/unicrons/tagctl/internal/config"
	gcpprovider "github.com/unicrons/tagctl/internal/provider/gcp"
	"github.com/unicrons/tagctl/internal/types"
)

const flagBillingTable = "billing-table"

var costGCPCmd = &cobra.Command{
	Use:   "gcp",
	Short: "Report the spend your labels fail to account for, from the Cloud Billing export",
	Long: `Cost gcp reports, per required tag, the spend its label does and does not
account for, from the Cloud Billing standard usage cost export in BigQuery.
Amounts are net of credits and cover every project of the billing account.

The export must be enabled (Billing > Billing export > BigQuery export); it
only holds spend from the day it was turned on. Name its table with
--billing-table or cost.gcp.billing_table, as project.dataset.table. The query
runs as a job in the project of the first clouds.gcp entry (or --project-id),
which needs roles/bigquery.jobUser, and reads the dataset with
roles/bigquery.dataViewer. It scans the export table, which BigQuery bills.

Examples:
  tagctl cost gcp --billing-table billing-prj.billing.gcp_billing_export_v1_01ABCD_234EFG_56789H
  tagctl cost gcp --days 90 --trend
  tagctl cost gcp --project-id billing-prj --impersonate-service-account cost@billing-prj.iam.gserviceaccount.com`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error { return runCostFrom(cmd, gcpCost) },
}

func init() {
	addCostFlags(costGCPCmd)
	addGCPFlags(costGCPCmd)
	costGCPCmd.Flags().String(flagBillingTable, "", "Cloud Billing export table, as project.dataset.table (default: cost.gcp.billing_table)")
	costCmd.AddCommand(costGCPCmd)
}

// gcpCost reads spend from the Cloud Billing export.
var gcpCost = costSource{cloud: "GCP", changedFlag: changedGCPCostFlag, report: gcpCostReport}

// newGCPCostReader is a seam for tests.
var newGCPCostReader = func(ctx context.Context, account config.GCPAccount, table string) (costReporter, error) {
	return gcpprovider.NewCostReader(ctx, account, table)
}

// costReporter reads the spend of tags over a window.
type costReporter interface {
	CostReport(ctx context.Context, tags []string, start, end time.Time, trend types.CostGranularity) (*types.CostReport, error)
}

func gcpCostReport(ctx context.Context, cmd *cobra.Command, cfg *config.Config, tags []string, start, end time.Time, granularity types.CostGranularity) (*types.CostReport, error) {
	if err := applyGCPFlags(cfg, readGCPFlags(cmd)); err != nil {
		return nil, err
	}
	table, _ := cmd.Flags().GetString(flagBillingTable)
	if table == "" {
		table = cfg.Cost.GCP.BillingTable
	}
	if table == "" {
		return nil, fmt.Errorf("no billing export table: pass --%s project.dataset.table or set cost.gcp.billing_table", flagBillingTable)
	}
	var account config.GCPAccount
	if len(cfg.Clouds.GCP) > 0 {
		account = cfg.Clouds.GCP[0]
	}
	reader, err := newGCPCostReader(ctx, account, table)
	if err != nil {
		return nil, err
	}
	return reader.CostReport(ctx, tags, start, end, granularity)
}

// changedGCPCostFlag returns the first GCP flag set on the command, or "".
func changedGCPCostFlag(cmd *cobra.Command) string {
	for _, name := range []string{flagProjectID, flagCredentialsFile, flagImpersonateAccount, flagBillingTable} {
		if cmd.Flags().Changed(name) {
			return name
		}
	}
	return ""
}
