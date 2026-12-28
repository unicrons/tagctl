package gcp

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	bigquery "google.golang.org/api/bigquery/v2"
	"google.golang.org/api/option"

	"github.com/unicrons/tagctl/internal/config"
	"github.com/unicrons/tagctl/internal/types"
)

type fakeBilling struct {
	rows   map[string][][]string
	err    error
	sql    string
	params []map[string]string
}

func (f *fakeBilling) Query(_ context.Context, sql string, params map[string]string) ([][]string, error) {
	f.sql = sql
	f.params = append(f.params, params)
	return f.rows[params["tag"]], f.err
}

const table = "billing-prj.billing.gcp_billing_export_v1_X"

func TestCostReport(t *testing.T) {
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 2)
	f := &fakeBilling{rows: map[string][][]string{
		"owner": {{"2026-11-01", "team-a", "30.5", "EUR"}, {"2026-11-01", "", "10", "EUR"}, {"2026-11-02", "", "9.5", "EUR"}, {"2026-11-02", "x", "bad", "EUR"}},
		"env":   {{"2026-11-01", "prod", "50", "EUR"}},
	}}
	report, err := NewCostReaderWithClient(f, table).CostReport(context.Background(), []string{"owner", "env"}, start, end, types.CostDaily)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.sql, "FROM `"+table+"`") {
		t.Errorf("query %s does not read %s", f.sql, table)
	}
	if p := f.params[0]; p["tag"] != "owner" || p["start"] != "2026-11-01" || p["end"] != "2026-11-03" {
		t.Errorf("params = %v", p)
	}
	owner := report.Tags["owner"]
	if report.Currency != "EUR" || report.Total != 50 || owner.Attributed != 30.5 || owner.Unattributed != 19.5 {
		t.Errorf("report = %+v, owner = %+v", report, owner)
	}
	if owner.Trend == nil || len(owner.Trend.Periods) != 2 || owner.Trend.Periods[1].Unattributed != 9.5 {
		t.Errorf("trend = %+v", owner.Trend)
	}
	if report.Tags["env"].CoveragePct() != 100 {
		t.Errorf("env = %+v", report.Tags["env"])
	}
}

func TestCostReport_Errors(t *testing.T) {
	day := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	reader := NewCostReaderWithClient(&fakeBilling{err: errors.New("access denied")}, table)
	if _, err := reader.CostReport(context.Background(), []string{"owner"}, day, day.AddDate(0, 0, 1), ""); err == nil || !strings.Contains(err.Error(), "access denied") {
		t.Errorf("err = %v", err)
	}
	if _, err := reader.CostReport(context.Background(), nil, day, day, ""); err == nil {
		t.Error("no tags must be an error")
	}
	bad := NewCostReaderWithClient(&fakeBilling{rows: map[string][][]string{"owner": {{"yesterday", "", "1", "EUR"}}}}, table)
	if _, err := bad.CostReport(context.Background(), []string{"owner"}, day, day.AddDate(0, 0, 1), ""); err == nil {
		t.Error("an unparsable day must be an error")
	}
	if _, err := NewCostReader(context.Background(), config.GCPAccount{}, "ds.table"); err == nil {
		t.Error("a table without a project must be refused")
	}
}

func TestRestBilling_Pages(t *testing.T) {
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path+" "+r.URL.Query().Get("pageToken"))
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/projects/p1/queries"):
			body, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(body), `"useLegacySql":false`) || !strings.Contains(string(body), `"name":"tag"`) ||
				!strings.Contains(string(body), `"maximumBytesBilled":"1099511627776"`) {
				t.Errorf("request %s", body)
			}
			_, _ = io.WriteString(w, `{"jobComplete":false,"jobReference":{"jobId":"j1","location":"EU"}}`)
		case strings.HasSuffix(r.URL.Path, "/projects/p1/queries/j1") && r.URL.Query().Get("pageToken") == "":
			if r.URL.Query().Get("location") != "EU" {
				t.Errorf("location = %q", r.URL.Query().Get("location"))
			}
			_, _ = io.WriteString(w, `{"jobComplete":true,"rows":[{"f":[{"v":"2026-11-01"},{"v":""},{"v":"1"},{"v":"EUR"}]}],"pageToken":"t2"}`)
		case strings.HasSuffix(r.URL.Path, "/projects/p1/queries/j1"):
			_, _ = io.WriteString(w, `{"jobComplete":true,"rows":[{"f":[{"v":"2026-11-02"},{"v":null},{"v":"2"},{"v":"EUR"}]}]}`)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()
	svc, err := bigquery.NewService(context.Background(), option.WithEndpoint(srv.URL+"/bigquery/v2/"), option.WithHTTPClient(srv.Client()))
	if err != nil {
		t.Fatal(err)
	}
	rows, err := restBilling{svc: svc, project: "p1"}.Query(context.Background(), "SELECT 1", map[string]string{"tag": "owner"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[1][0] != "2026-11-02" || rows[1][1] != "" || len(calls) != 3 {
		t.Errorf("rows = %v, calls = %v", rows, calls)
	}
}
