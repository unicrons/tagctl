package gcp

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	bigquery "google.golang.org/api/bigquery/v2"
	"google.golang.org/api/option"

	"github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/log"
	"github.com/unicrons/tagctl/internal/provider"
	"github.com/unicrons/tagctl/internal/types"
)

// costQuery sums the spend of one label per day and value, net of credits,
// from a Cloud Billing standard usage cost export. Spend on resources without
// the label has value "". The table is checked by config.ValidBillingTable
// before it is put in the query, which cannot take it as a parameter.
const costQuery = "SELECT FORMAT_DATE('%%F', DATE(usage_start_time)) AS day, " +
	"IFNULL((SELECT l.value FROM UNNEST(labels) AS l WHERE l.key = @tag LIMIT 1), '') AS value, " +
	"SUM(cost) + SUM(IFNULL((SELECT SUM(c.amount) FROM UNNEST(credits) AS c), 0)) AS amount, " +
	"ANY_VALUE(currency) AS currency " +
	"FROM `%s` " +
	"WHERE usage_start_time >= TIMESTAMP(@start) AND usage_start_time < TIMESTAMP(@end) " +
	"GROUP BY day, value"

// billingAPI runs a standard SQL query with string parameters and returns
// its rows as strings.
type billingAPI interface {
	Query(ctx context.Context, sql string, params map[string]string) ([][]string, error)
}

// restBilling runs queries with the BigQuery API, as jobs in project.
type restBilling struct {
	svc     *bigquery.Service
	project string
}

// queryWait is how long one call waits for the job before asking again.
const queryWait = 30 * time.Second

// maxBytesBilled caps what one query may bill: 1 TiB, far more than a
// billing export holds, so a wrong table fails instead of billing a scan of
// it. queryDeadline bounds the wait for a job that never completes.
const (
	maxBytesBilled = 1 << 40
	queryDeadline  = 15 * time.Minute
)

func (b restBilling) Query(ctx context.Context, sql string, params map[string]string) ([][]string, error) {
	legacy := false
	ctx, cancel := context.WithTimeout(ctx, queryDeadline)
	defer cancel()
	req := &bigquery.QueryRequest{Query: sql, UseLegacySql: &legacy, TimeoutMs: queryWait.Milliseconds(), MaximumBytesBilled: maxBytesBilled}
	for name, value := range params {
		req.QueryParameters = append(req.QueryParameters, &bigquery.QueryParameter{
			Name: name, ParameterType: &bigquery.QueryParameterType{Type: "STRING"},
			ParameterValue: &bigquery.QueryParameterValue{Value: value},
		})
	}
	resp, err := b.svc.Jobs.Query(b.project, req).Context(ctx).Do()
	if err != nil {
		return nil, err
	}
	rows := cells(resp.Rows)
	if resp.JobComplete && resp.PageToken == "" {
		return rows, nil
	}
	if resp.JobReference == nil {
		return nil, errors.New("the query returned no job to read results from")
	}
	job, token := resp.JobReference, resp.PageToken
	if !resp.JobComplete {
		rows = nil
	}
	for {
		page, err := b.svc.Jobs.GetQueryResults(b.project, job.JobId).Location(job.Location).
			PageToken(token).TimeoutMs(queryWait.Milliseconds()).Context(ctx).Do()
		if err != nil {
			return nil, err
		}
		if !page.JobComplete {
			continue
		}
		rows = append(rows, cells(page.Rows)...)
		if page.PageToken == "" {
			return rows, nil
		}
		token = page.PageToken
	}
}

// cells turns result rows into strings; a NULL is "".
func cells(rows []*bigquery.TableRow) [][]string {
	out := make([][]string, 0, len(rows))
	for _, row := range rows {
		values := make([]string, len(row.F))
		for i, cell := range row.F {
			if s, ok := cell.V.(string); ok {
				values[i] = s
			}
		}
		out = append(out, values)
	}
	return out
}

// CostReader reads spend from a Cloud Billing export.
type CostReader struct {
	billing billingAPI
	table   string
}

// NewCostReader runs its queries as jobs in the project of the account, with
// its credentials. They need roles/bigquery.jobUser there and
// roles/bigquery.dataViewer on the export dataset.
func NewCostReader(ctx context.Context, account config.GCPAccount, table string) (*CostReader, error) {
	if !config.ValidBillingTable(table) {
		return nil, provider.NewProviderError(providerName, "cost_report", "",
			fmt.Errorf("billing table %q is not project.dataset.table", table))
	}
	creds, err := findCredentials(ctx, account)
	if err != nil {
		return nil, err
	}
	project := resolveProject(account.Project, creds.project)
	if project == "" {
		return nil, provider.NewProviderError(providerName, "resolve_project", "",
			errors.New("no project to run the billing query in: set project in clouds.gcp or pass --project-id"))
	}
	svc, err := bigquery.NewService(ctx, option.WithTokenSource(creds.tokens), option.WithUserAgent("tagctl"))
	if err != nil {
		return nil, provider.NewProviderError(providerName, "create_bigquery_client", project, err)
	}
	log.Info("GCP: Reading spend from %s, as %s (%s), with jobs in %s", table, creds.identity, creds.via, project)
	return NewCostReaderWithClient(billingAPI(restBilling{svc: svc, project: project}), table), nil
}

// NewCostReaderWithClient reads spend with the given client, for tests.
func NewCostReaderWithClient(billing billingAPI, table string) *CostReader {
	return &CostReader{billing: billing, table: table}
}

// CostReport returns how much of the billing account's spend each label
// accounts for over [start, end), one query per label. A non-empty trend
// also splits it into periods of that granularity.
func (c *CostReader) CostReport(ctx context.Context, tags []string, start, end time.Time, trend types.CostGranularity) (*types.CostReport, error) {
	if len(tags) == 0 {
		return nil, provider.NewProviderError(providerName, "cost_report", "",
			errors.New("no tags to report on: define required tags in your policy or pass --tag"))
	}
	report := &types.CostReport{Start: start, End: end, Tags: make(map[string]*types.TagCost, len(tags))}
	for _, tag := range tags {
		log.Debug("GCP Billing: Getting cost grouped by label %s", tag)
		rows, currency, err := c.rows(ctx, tag, start, end)
		if err != nil {
			return nil, provider.NewProviderError(providerName, "query_billing_export", tag, err)
		}
		tagCost := types.NewTagCost(tag, rows, start, end, trend)
		report.Tags[tag] = tagCost
		if report.Currency == "" {
			report.Currency = currency
		}
		if report.Total == 0 {
			report.Total = tagCost.Total()
		}
	}
	return report, nil
}

// rows queries the spend of one label and parses it.
func (c *CostReader) rows(ctx context.Context, tag string, start, end time.Time) ([]types.CostRow, string, error) {
	result, err := c.billing.Query(ctx, fmt.Sprintf(costQuery, c.table), map[string]string{
		"tag": tag, "start": start.Format(time.DateOnly), "end": end.Format(time.DateOnly),
	})
	if err != nil {
		return nil, "", err
	}
	rows := make([]types.CostRow, 0, len(result))
	currency := ""
	for _, cells := range result {
		if len(cells) != 4 {
			return nil, "", fmt.Errorf("unexpected row %v", cells)
		}
		day, err := time.Parse(time.DateOnly, cells[0])
		if err != nil {
			return nil, "", fmt.Errorf("unexpected day %q", cells[0])
		}
		amount, err := strconv.ParseFloat(cells[2], 64)
		if err != nil {
			log.Debug("GCP Billing: Skipping unparsable amount %q for %s", cells[2], tag)
			continue
		}
		if currency == "" {
			currency = cells[3]
		}
		rows = append(rows, types.CostRow{Day: day, Value: cells[1], Amount: amount})
	}
	return rows, currency, nil
}
