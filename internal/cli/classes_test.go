package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/unicrons/tagctl/internal/equivalence"
)

func TestClasses_Summary(t *testing.T) {
	run := execute(t, "classes")
	if run.err != nil {
		t.Fatal(run.err)
	}
	for _, want := range []string{"CLASS", "object_storage", "relational_database", "Object storage buckets and accounts"} {
		if !strings.Contains(run.stdout, want) {
			t.Errorf("summary misses %q:\n%s", want, run.stdout)
		}
	}
	if lines := strings.Count(run.stdout, "\n"); lines < len(equivalence.Classes())+1 {
		t.Errorf("summary has %d lines for %d classes", lines, len(equivalence.Classes()))
	}
}

func TestClasses_Types(t *testing.T) {
	run := execute(t, "classes", "object_storage", "class:kubernetes_cluster")
	if run.err != nil {
		t.Fatal(run.err)
	}
	want := "class:object_storage: Object storage buckets and accounts\n" +
		"  AWS    aws_s3_bucket\n" +
		"  GCP    google_storage_bucket\n" +
		"  Azure  azurerm_storage_account\n" +
		"\n" +
		"class:kubernetes_cluster: Managed Kubernetes clusters\n" +
		"  AWS    aws_eks_cluster\n" +
		"  GCP    google_container_cluster\n" +
		"  Azure  azurerm_kubernetes_cluster\n"
	if run.stdout != want {
		t.Errorf("stdout =\n%s\nwant\n%s", run.stdout, want)
	}
}

func TestClasses_GlobAndType(t *testing.T) {
	run := execute(t, "classes", "*_database")
	if run.err != nil || !strings.Contains(run.stdout, "class:relational_database") || !strings.Contains(run.stdout, "class:graph_database") || strings.Contains(run.stdout, "object_storage") {
		t.Errorf("glob: %v\n%s", run.err, run.stdout)
	}
	run = execute(t, "classes", "--type", "google_compute_global_forwarding_rule")
	if run.err != nil || !strings.Contains(run.stdout, "class:load_balancer") || strings.Contains(run.stdout, "class:global_traffic") {
		t.Errorf("--type: %v\n%s", run.err, run.stdout)
	}
}

func TestClasses_JSON(t *testing.T) {
	run := execute(t, "classes", "-o", "json", "private_ca")
	if run.err != nil {
		t.Fatal(run.err)
	}
	var got []classJSON
	if err := json.Unmarshal([]byte(run.stdout), &got); err != nil {
		t.Fatalf("%v:\n%s", err, run.stdout)
	}
	if len(got) != 1 || got[0].Pattern != "class:private_ca" || got[0].Azure == nil || len(got[0].Azure) != 0 ||
		strings.Join(got[0].GCP, ",") != "google_privateca_ca_pool,google_privateca_certificate_authority" {
		t.Errorf("json = %+v", got)
	}
}

func TestClasses_Errors(t *testing.T) {
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"classes", "objet_storage"}, "did you mean object_storage?"},
		{[]string{"classes", "--type", "k8s_pod"}, "belongs to no resource class"},
		{[]string{"classes", "--type", "aws_s3_bucket", "object_storage"}, "cannot be combined"},
		{[]string{"classes", "-o", "csv"}, "unsupported output format"},
	} {
		run := execute(t, tt.args...)
		if run.err == nil || !strings.Contains(run.err.Error(), tt.want) {
			t.Errorf("%v: error = %v, want %q", tt.args, run.err, tt.want)
		}
	}
}
