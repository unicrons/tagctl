package equivalence

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestClasses_Consistent(t *testing.T) {
	defined := map[string]bool{}
	snake := regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)
	inClass := map[string]string{}
	for _, d := range classDefs {
		for _, aws := range d.aws {
			if inClass[aws] != "" {
				t.Errorf("%s is in classes %s and %s", aws, inClass[aws], d.name)
			}
			inClass[aws] = d.name
		}
		if defined[d.name] {
			t.Errorf("class %s is defined twice", d.name)
		}
		defined[d.name] = true
		if !snake.MatchString(d.name) || d.description == "" {
			t.Errorf("class %q: want a snake_case name and a description", d.name)
		}
	}
	awsTypes := map[string]bool{}
	for _, e := range Entries {
		awsTypes[e.AWS] = true
	}
	for aws := range inClass {
		if !awsTypes[aws] {
			t.Errorf("a class lists %s, which is not an entry", aws)
		}
	}
	for _, c := range Classes() {
		clouds := 0
		for _, types := range [][]string{c.AWS, c.GCP, c.Azure} {
			if len(types) > 0 {
				clouds++
			}
		}
		if len(c.AWS) == 0 || clouds < 2 {
			t.Errorf("class %s spans %d cloud(s) (AWS %v, GCP %v, Azure %v): a class needs an AWS type and a counterpart", c.Name, clouds, c.AWS, c.GCP, c.Azure)
		}
	}
}

// TestClasses_EveryTaggedCounterpartHasAClass keeps new entries from being
// left out of the classes: an AWS type with a counterpart tagctl tags, of
// the same kind, belongs to a class.
func TestClasses_EveryTaggedCounterpartHasAClass(t *testing.T) {
	for _, e := range Entries {
		for _, s := range slices.Concat(e.GCP, e.Azure) {
			if s.Type != "" && !s.Outside && ClassOf(e.AWS) == "" {
				t.Errorf("%s has the counterpart %s but no class in classDefs", e.AWS, s.Type)
				break
			}
		}
	}
}

func TestClasses_OutsideServicesAreLeftOut(t *testing.T) {
	files, _ := ClassNamed("file_storage")
	if slices.Contains(files.Azure, "azurerm_storage_account") {
		t.Error("file_storage holds every storage account: Azure Files is a related service, outside the class")
	}
	if !slices.Contains(files.Azure, "azurerm_netapp_volume") || !slices.Contains(files.GCP, "google_filestore_instance") {
		t.Errorf("file_storage = %+v", files)
	}
	endpoints, _ := ClassNamed("private_endpoint")
	if len(endpoints.GCP) != 0 {
		t.Errorf("private_endpoint holds %v: a PSC endpoint shares the forwarding rule type with load balancers", endpoints.GCP)
	}
}

func TestMatchPattern(t *testing.T) {
	tests := []struct {
		pattern, resourceType string
		want                  bool
	}{
		{"class:object_storage", "aws_s3_bucket", true},
		{"class:object_storage", "google_storage_bucket", true},
		{"class:object_storage", "azurerm_storage_account", true},
		{"class:object_storage", "aws_ebs_volume", false},
		{"class:*_database", "google_sql_database_instance", true},
		{"class:*_database", "azurerm_cosmosdb_account", true},
		{"class:*_database", "aws_s3_bucket", false},
		{"class:relational_database", "aws_rds_cluster", true},
		{"class:kubernetes_cluster", "k8s_deployment", false},
		{"class:*", "google_vertex_ai_endpoint", true},
		{"class:nope", "aws_s3_bucket", false},
		{"class:[", "aws_s3_bucket", false},
		{"aws_s3_*", "aws_s3_bucket", true},
		{"aws_s3_*", "google_storage_bucket", false},
		{"*", "class:object_storage", true},
		{"[", "aws_s3_bucket", false},
	}
	for _, tt := range tests {
		if got := MatchPattern(tt.pattern, tt.resourceType); got != tt.want {
			t.Errorf("MatchPattern(%q, %q) = %v, want %v", tt.pattern, tt.resourceType, got, tt.want)
		}
	}
}

func TestValidatePattern(t *testing.T) {
	for _, ok := range []string{"*", "aws_*", "class:object_storage", "class:*_database", "class:*"} {
		if err := ValidatePattern(ok); err != nil {
			t.Errorf("ValidatePattern(%q) = %v", ok, err)
		}
	}
	for pattern, want := range map[string]string{
		"[":                   "invalid glob",
		"class:[":             "invalid glob",
		"class:":              "names no resource class",
		"class:objet_storage": "did you mean object_storage?",
		"class:zzz_*":         `unknown resource class "zzz_*"`,
		"class:storage":       "tagctl classes lists them",
	} {
		if err := ValidatePattern(pattern); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ValidatePattern(%q) = %v, want %q", pattern, err, want)
		}
	}
}

func TestClassNamed(t *testing.T) {
	c, ok := ClassNamed("kubernetes_cluster")
	if !ok || !slices.Equal(c.Types(), []string{"aws_eks_cluster", "google_container_cluster", "azurerm_kubernetes_cluster"}) {
		t.Errorf("ClassNamed(kubernetes_cluster) = %+v, %v", c, ok)
	}
	if _, ok = ClassNamed("nope"); ok {
		t.Error("an unknown class was found")
	}
}

func TestClassesOfType(t *testing.T) {
	cases := []struct {
		resType string
		want    []Membership
	}{
		{"aws_s3_bucket", []Membership{{Class: "object_storage", Cloud: CloudAWS}}},
		{"google_storage_bucket", []Membership{{Class: "object_storage", Cloud: CloudGCP}}},
		{"azurerm_storage_account", []Membership{{Class: "object_storage", Cloud: CloudAzure}}},
		{"k8s_deployment", nil},
	}
	for _, tc := range cases {
		if got := ClassesOfType(tc.resType); !slices.Equal(got, tc.want) {
			t.Errorf("ClassesOfType(%s) = %v, want %v", tc.resType, got, tc.want)
		}
	}
}

func TestClassesOfType_CoversEveryTypeOfEveryClass(t *testing.T) {
	for _, c := range Classes() {
		for cloud, list := range map[string][]string{CloudAWS: c.AWS, CloudGCP: c.GCP, CloudAzure: c.Azure} {
			for _, resType := range list {
				if !slices.Contains(ClassesOfType(resType), (Membership{Class: c.Name, Cloud: cloud})) {
					t.Errorf("ClassesOfType(%s) lacks %s on %s", resType, c.Name, cloud)
				}
			}
		}
	}
}

func TestCloudName(t *testing.T) {
	for cloud, want := range map[string]string{CloudAWS: "AWS", CloudGCP: "GCP", CloudAzure: "Azure", "k8s": "k8s"} {
		if got := CloudName(cloud); got != want {
			t.Errorf("CloudName(%s) = %s, want %s", cloud, got, want)
		}
	}
}
