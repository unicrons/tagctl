package azure

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/streaming"

	"github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/log"
	"github.com/unicrons/tagctl/internal/provider"
	"github.com/unicrons/tagctl/internal/types"
)

// costAPIVersion is the Microsoft.CostManagement API that answers queries.
const costAPIVersion = "2023-11-01"

// costQuery is a Cost Management query body.
type costQuery struct {
	Type       string         `json:"type"`
	Timeframe  string         `json:"timeframe"`
	TimePeriod costTimePeriod `json:"timePeriod"`
	Dataset    costDataset    `json:"dataset"`
}

type costTimePeriod struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type costDataset struct {
	Granularity string                     `json:"granularity"`
	Aggregation map[string]costAggregation `json:"aggregation"`
	Grouping    []costGrouping             `json:"grouping"`
}

type costAggregation struct {
	Name     string `json:"name"`
	Function string `json:"function"`
}

type costGrouping struct {
	Type string `json:"type"`
	Name string `json:"name"`
}

// costResult is one page of a query's result: rows of values in the order
// of columns.
type costResult struct {
	Properties struct {
		NextLink string `json:"nextLink"`
		Columns  []struct {
			Name string `json:"name"`
		} `json:"columns"`
		Rows [][]any `json:"rows"`
	} `json:"properties"`
}

// costAPI runs a Cost Management query at a scope and returns every page.
type costAPI interface {
	Query(ctx context.Context, scope string, query costQuery) ([]costResult, error)
}

// restCost calls Microsoft.CostManagement/query.
type restCost struct {
	client *arm.Client
}

func (r restCost) Query(ctx context.Context, scope string, query costQuery) ([]costResult, error) {
	body, err := json.Marshal(query)
	if err != nil {
		return nil, err
	}
	next := strings.TrimSuffix(r.client.Endpoint(), "/") + scope + "/providers/Microsoft.CostManagement/query?api-version=" + url.QueryEscape(costAPIVersion)
	links, err := newPager(r.client.Endpoint())
	if err != nil {
		return nil, err
	}
	var pages []costResult
	for next != "" {
		page, err := r.page(ctx, next, body)
		if err != nil {
			return nil, err
		}
		pages = append(pages, page)
		next = page.Properties.NextLink
		if err = links.next(next); err != nil {
			return nil, err
		}
	}
	return pages, nil
}

func (r restCost) page(ctx context.Context, link string, body []byte) (costResult, error) {
	var page costResult
	req, err := runtime.NewRequest(ctx, http.MethodPost, link)
	if err != nil {
		return page, err
	}
	if err = req.SetBody(streaming.NopCloser(bytes.NewReader(body)), "application/json"); err != nil {
		return page, err
	}
	resp, err := r.client.Pipeline().Do(req)
	if err != nil {
		return page, err
	}
	defer func() { _ = resp.Body.Close() }()
	if !runtime.HasStatusCode(resp, http.StatusOK) {
		return page, runtime.NewResponseError(resp)
	}
	err = runtime.UnmarshalAsJSON(resp, &page)
	return page, err
}

// CostReader reads spend from Cost Management at one scope.
type CostReader struct {
	api   costAPI
	scope string
}

// NewCostReader queries scope with the credentials of the account; an empty
// scope is the account's subscription. The identity needs Cost Management
// Reader (or Reader) there.
func NewCostReader(ctx context.Context, account config.AzureAccount, scope string) (*CostReader, error) {
	if scope == "" {
		subscription, err := resolveSubscription(account.Subscription)
		if err != nil {
			return nil, provider.NewProviderError(providerName, "resolve_subscription", "", err)
		}
		scope = "/subscriptions/" + subscription
	}
	if !config.ValidAzureCostScope(scope) {
		return nil, provider.NewProviderError(providerName, "cost_report", "",
			fmt.Errorf("scope %q is not a subscription, resource group, management group or billing account", scope))
	}
	creds, err := findCredentials(ctx, account)
	if err != nil {
		return nil, provider.NewProviderError(providerName, "authenticate", scope, err)
	}
	api, err := newRestCost(creds.cred, clientOptions())
	if err != nil {
		return nil, provider.NewProviderError(providerName, "create_client", scope, err)
	}
	log.Info("Azure: Reading spend at %s as %s (%s)", scope, creds.identity, creds.via)
	return NewCostReaderWithClient(api, scope), nil
}

func newRestCost(cred azcore.TokenCredential, opts *arm.ClientOptions) (restCost, error) {
	client, err := arm.NewClient("tagctl", "v1.0.0", cred, opts)
	return restCost{client: client}, err
}

// NewCostReaderWithClient reads spend with the given client, for tests.
func NewCostReaderWithClient(api costAPI, scope string) *CostReader {
	return &CostReader{api: api, scope: scope}
}

// CostReport returns how much of the scope's actual cost each tag accounts
// for over [start, end), one query per tag, grouped by day and tag value. A
// non-empty trend also splits it into periods of that granularity.
func (c *CostReader) CostReport(ctx context.Context, tags []string, start, end time.Time, trend types.CostGranularity) (*types.CostReport, error) {
	if len(tags) == 0 {
		return nil, provider.NewProviderError(providerName, "cost_report", "",
			errors.New("no tags to report on: define required tags in your policy or pass --tag"))
	}
	report := &types.CostReport{Start: start, End: end, Tags: make(map[string]*types.TagCost, len(tags))}
	for _, tag := range tags {
		log.Debug("Azure Cost Management: Getting cost grouped by tag %s", tag)
		pages, err := c.api.Query(ctx, c.scope, newCostQuery(tag, start, end))
		if err != nil {
			return nil, provider.NewProviderError(providerName, "query_cost", tag, err)
		}
		rows, currency, err := costRows(pages, tag)
		if err != nil {
			return nil, provider.NewProviderError(providerName, "query_cost", tag, err)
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

// newCostQuery asks for the daily actual cost of [start, end) grouped by one
// tag. Cost Management's period is inclusive, so it ends the day before end.
func newCostQuery(tag string, start, end time.Time) costQuery {
	return costQuery{
		Type:      "ActualCost",
		Timeframe: "Custom",
		TimePeriod: costTimePeriod{
			From: start.Format(time.DateOnly) + "T00:00:00Z",
			To:   end.AddDate(0, 0, -1).Format(time.DateOnly) + "T23:59:59Z",
		},
		Dataset: costDataset{
			Granularity: "Daily",
			Aggregation: map[string]costAggregation{"totalCost": {Name: "Cost", Function: "Sum"}},
			Grouping:    []costGrouping{{Type: "TagKey", Name: tag}},
		},
	}
}

// costRows reads the rows of every page. Spend on resources without the tag
// comes back with an empty tag value.
func costRows(pages []costResult, tag string) ([]types.CostRow, string, error) {
	var rows []types.CostRow
	currency := ""
	for _, page := range pages {
		col := map[string]int{}
		for i, c := range page.Properties.Columns {
			col[strings.ToLower(c.Name)] = i
		}
		costCol, okCost := col["cost"]
		dayCol, okDay := col["usagedate"]
		valueCol, okValue := col["tagvalue"]
		if len(page.Properties.Rows) > 0 && (!okCost || !okDay || !okValue) {
			return nil, "", fmt.Errorf("unexpected columns %v", page.Properties.Columns)
		}
		currencyCol, okCurrency := col["currency"]
		keyCol, okKey := col["tagkey"]
		for _, row := range page.Properties.Rows {
			if len(row) < len(page.Properties.Columns) {
				return nil, "", fmt.Errorf("unexpected row %v", row)
			}
			amount, ok := row[costCol].(float64)
			if !ok {
				log.Debug("Azure Cost Management: Skipping unparsable amount %v for %s", row[costCol], tag)
				continue
			}
			day, err := usageDay(row[dayCol])
			if err != nil {
				return nil, "", err
			}
			value, _ := row[valueCol].(string)
			// A row grouped under another key (Cost Management matches tag
			// keys ignoring case) is the same tag; an empty key is untagged.
			if okKey {
				if key, _ := row[keyCol].(string); key == "" {
					value = ""
				}
			}
			if okCurrency && currency == "" {
				currency, _ = row[currencyCol].(string)
			}
			rows = append(rows, types.CostRow{Day: day, Value: value, Amount: amount})
		}
	}
	return rows, currency, nil
}

// usageDay parses UsageDate, which Cost Management returns as the number
// 20261101.
func usageDay(v any) (time.Time, error) {
	n, ok := v.(float64)
	if !ok {
		return time.Time{}, fmt.Errorf("unexpected usage date %v", v)
	}
	day, err := time.Parse("20060102", strconv.FormatInt(int64(n), 10))
	if err != nil {
		return time.Time{}, fmt.Errorf("unexpected usage date %v", v)
	}
	return day, nil
}
