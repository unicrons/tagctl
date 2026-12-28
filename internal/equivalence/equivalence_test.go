package equivalence_test

import (
	"flag"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/unicrons/tagctl/internal/equivalence"
	"github.com/unicrons/tagctl/internal/provider/azure"
	"github.com/unicrons/tagctl/internal/provider/gcp"
)

var update = flag.Bool("update", false, "rewrite docs/providers/equivalence.mdx")

const (
	awsDoc         = "../../docs/providers/aws.mdx"
	equivalenceDoc = "../../docs/providers/equivalence.mdx"
	beginMarker    = "{/* BEGIN GENERATED: go test ./internal/equivalence -update */}\n"
	endMarker      = "{/* END GENERATED */}\n"
)

// awsTypes are the types of the Supported Resources tables of the AWS page.
func awsTypes(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(awsDoc)
	if err != nil {
		t.Fatal(err)
	}
	section, _, _ := strings.Cut(string(raw), "## How tags are read")
	var found []string
	for _, m := range regexp.MustCompile("(?m)^\\| [^|]+ \\| `(aws_[a-z0-9_]+)` \\|").FindAllStringSubmatch(section, -1) {
		found = append(found, m[1])
	}
	return found
}

func TestEntries_EveryAWSTypeOnce(t *testing.T) {
	documented := awsTypes(t)
	if len(documented) < 100 {
		t.Fatalf("read %d AWS types from %s; the table format changed", len(documented), awsDoc)
	}
	seen := map[string]int{}
	for _, e := range equivalence.Entries {
		seen[e.AWS]++
		if !slices.Contains(equivalence.Categories, e.Category) {
			t.Errorf("%s: unknown category %q", e.AWS, e.Category)
		}
	}
	for _, aws := range documented {
		if seen[aws] != 1 {
			t.Errorf("%s appears %d times in Entries, want once", aws, seen[aws])
		}
	}
	for aws := range seen {
		if !slices.Contains(documented, aws) {
			t.Errorf("%s is in Entries but not on the AWS provider page", aws)
		}
	}
}

func TestEntries_TypesAreScanned(t *testing.T) {
	gcpTypes, azureTypes := gcp.ResourceTypes(), azure.NamedTypes()
	for _, e := range equivalence.Entries {
		if len(e.GCP) == 0 || len(e.Azure) == 0 {
			t.Errorf("%s needs a GCP and an Azure counterpart, or one saying why there is none", e.AWS)
		}
		check := func(cloud string, services []equivalence.Service, known []string) {
			for _, s := range services {
				switch {
				case s.Name == "":
					t.Errorf("%s: a %s counterpart has no name", e.AWS, cloud)
				case s.Type == "" && s.Note == "":
					t.Errorf("%s: %s %q is not tagged and says not why", e.AWS, cloud, s.Name)
				case s.Type != "" && !slices.Contains(known, s.Type):
					t.Errorf("%s: %s type %s is not one tagctl scans and names", e.AWS, cloud, s.Type)
				}
			}
		}
		check("GCP", e.GCP, gcpTypes)
		check("Azure", e.Azure, azureTypes)
	}
}

func TestMarkdown_DocInSync(t *testing.T) {
	raw, err := os.ReadFile(equivalenceDoc)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)
	before, rest, ok := strings.Cut(doc, beginMarker)
	_, after, ok2 := strings.Cut(rest, endMarker)
	if !ok || !ok2 {
		t.Fatalf("%s has no generated section between %q and %q", equivalenceDoc, beginMarker, endMarker)
	}
	want := before + beginMarker + equivalence.Markdown() + endMarker + after
	if want == doc {
		return
	}
	if *update {
		if err := os.WriteFile(equivalenceDoc, []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Errorf("%s is out of date: run go test ./internal/equivalence -update", equivalenceDoc)
}
