package azure

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/types"
)

type fakeCost struct {
	pages   map[string][]costResult
	err     error
	scope   string
	queries []costQuery
}

func (f *fakeCost) Query(_ context.Context, scope string, query costQuery) ([]costResult, error) {
	f.scope = scope
	f.queries = append(f.queries, query)
	return f.pages[query.Dataset.Grouping[0].Name], f.err
}

func costPage(t *testing.T, body string) costResult {
	t.Helper()
	var page costResult
	if err := json.Unmarshal([]byte(body), &page); err != nil {
		t.Fatal(err)
	}
	return page
}

const costColumns = `"columns":[{"name":"Cost"},{"name":"UsageDate"},{"name":"TagKey"},{"name":"TagValue"},{"name":"Currency"}]`

func TestCostReport(t *testing.T) {
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 2)
	f := &fakeCost{pages: map[string][]costResult{
		"owner": {
			costPage(t, `{"properties":{`+costColumns+`,"rows":[[30.5,20261101,"owner","team-a","EUR"],[10,20261101,"","","EUR"]]}}`),
			costPage(t, `{"properties":{`+costColumns+`,"rows":[[9.5,20261102,"","","EUR"],["x",20261102,"owner","b","EUR"]]}}`),
		},
	}}
	scope := "/subscriptions/" + sub
	report, err := NewCostReaderWithClient(f, scope).CostReport(context.Background(), []string{"owner"}, start, end, types.CostDaily)
	if err != nil {
		t.Fatal(err)
	}
	q := f.queries[0]
	if f.scope != scope || q.Type != "ActualCost" || q.TimePeriod.From != "2026-11-01T00:00:00Z" || q.TimePeriod.To != "2026-11-02T23:59:59Z" || q.Dataset.Grouping[0].Type != "TagKey" {
		t.Errorf("query = %+v at %s", q, f.scope)
	}
	owner := report.Tags["owner"]
	if report.Currency != "EUR" || report.Total != 50 || owner.Attributed != 30.5 || owner.Unattributed != 19.5 {
		t.Errorf("report = %+v, owner = %+v", report, owner)
	}
	if owner.Trend == nil || owner.Trend.Periods[1].Unattributed != 9.5 {
		t.Errorf("trend = %+v", owner.Trend)
	}
}

func TestCostReport_Errors(t *testing.T) {
	day := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	reader := NewCostReaderWithClient(&fakeCost{err: errors.New("RBACAccessDenied")}, "/subscriptions/"+sub)
	if _, err := reader.CostReport(context.Background(), []string{"owner"}, day, day.AddDate(0, 0, 1), ""); err == nil || !strings.Contains(err.Error(), "RBACAccessDenied") {
		t.Errorf("err = %v", err)
	}
	if _, err := reader.CostReport(context.Background(), nil, day, day, ""); err == nil {
		t.Error("no tags must be an error")
	}
	bad := NewCostReaderWithClient(&fakeCost{pages: map[string][]costResult{"owner": {costPage(t, `{"properties":{`+costColumns+`,"rows":[[1,"yesterday","","","EUR"]]}}`)}}}, "/subscriptions/"+sub)
	if _, err := bad.CostReport(context.Background(), []string{"owner"}, day, day.AddDate(0, 0, 1), ""); err == nil {
		t.Error("an unparsable day must be an error")
	}
	if _, err := NewCostReader(context.Background(), config.AzureAccount{Subscription: sub}, "subscriptions/x"); err == nil {
		t.Error("a malformed scope must be refused")
	}
}

func TestRestCost(t *testing.T) {
	var server *httptest.Server
	calls := 0
	server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		body, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodPost || r.URL.Path != "/providers/Microsoft.Management/managementGroups/mg/providers/Microsoft.CostManagement/query" || !strings.Contains(string(body), `"name":"owner"`) {
			t.Errorf("%s %s %s", r.Method, r.URL.Path, body)
		}
		if r.URL.Query().Get("page") == "" {
			if r.URL.Query().Get("api-version") != costAPIVersion {
				t.Errorf("api-version = %q", r.URL.Query().Get("api-version"))
			}
			_, _ = io.WriteString(w, `{"properties":{`+costColumns+`,"rows":[[1,20261101,"","","EUR"]],"nextLink":"`+server.URL+r.URL.Path+`?api-version=`+costAPIVersion+`&page=2"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"properties":{`+costColumns+`,"rows":[[2,20261102,"owner","a","EUR"]]}}`)
	}))
	t.Cleanup(server.Close)
	api, err := newRestCost(fakeCred{token: fakeToken(map[string]string{})}, localOptions(server))
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	pages, err := api.Query(context.Background(), "/providers/Microsoft.Management/managementGroups/mg", newCostQuery("owner", day, day.AddDate(0, 0, 2)))
	if err != nil || len(pages) != 2 || calls != 2 {
		t.Fatalf("Query() = %d pages, %v (%d calls)", len(pages), err, calls)
	}

	denied := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"error":{"code":"RBACAccessDenied"}}`)
	}))
	t.Cleanup(denied.Close)
	api, _ = newRestCost(fakeCred{token: fakeToken(map[string]string{})}, localOptions(denied))
	if _, err := api.Query(context.Background(), "/subscriptions/"+sub, newCostQuery("owner", day, day)); err == nil || !strings.Contains(err.Error(), "RBACAccessDenied") {
		t.Errorf("err = %v", err)
	}
}
