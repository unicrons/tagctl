package azure

import (
	"fmt"
	"maps"
	"strings"
	"testing"
)

func TestValidateTags(t *testing.T) {
	if err := validateTags(map[string]string{"owner": "platform@company.com", "cost center": "CC 10"}); err != nil {
		t.Errorf("validateTags() = %v, want e-mails and spaces accepted", err)
	}
	for name, tags := range map[string]map[string]string{
		"empty name":     {"": "x"},
		"slash in name":  {"team/owner": "x"},
		"percent":        {"100%": "x"},
		"long name":      {strings.Repeat("n", maxTagName+1): "x"},
		"long value":     {"owner": strings.Repeat("v", maxTagValue+1)},
		"angle brackets": {"<owner>": "x"},
	} {
		if err := validateTags(tags); err == nil {
			t.Errorf("%s: validateTags() = nil, want an error", name)
		}
	}
}

func TestPlanSet(t *testing.T) {
	current := map[string]string{"owner": "web", "env": "prod"}
	tests := []struct {
		name        string
		set         map[string]string
		wantNil     bool
		wantMerge   map[string]string
		wantReplace map[string]string
	}{
		{"nothing changes", map[string]string{"owner": "web"}, true, nil, nil},
		{"add and update send only the difference", map[string]string{"owner": "data", "env": "prod", "team": "x"}, false,
			map[string]string{"owner": "data", "team": "x"}, nil},
		{"a new spelling replaces the whole set", map[string]string{"Owner": "web"}, false, nil,
			map[string]string{"Owner": "web", "env": "prod"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			change, err := planSet(current, tt.set)
			if err != nil {
				t.Fatal(err)
			}
			if tt.wantNil {
				if change != nil {
					t.Errorf("change = %+v, want none", change)
				}
				return
			}
			if !maps.Equal(change.merge, tt.wantMerge) || !maps.Equal(change.replace, tt.wantReplace) {
				t.Errorf("change = %+v, want merge %v replace %v", change, tt.wantMerge, tt.wantReplace)
			}
		})
	}
}

func TestPlanSet_TooManyTags(t *testing.T) {
	current := map[string]string{}
	for i := range maxTags {
		current[fmt.Sprintf("t%d", i)] = "v"
	}
	if _, err := planSet(current, map[string]string{"one-more": "v"}); err == nil || !strings.Contains(err.Error(), "51 tags") {
		t.Errorf("planSet() error = %v", err)
	}
	if change, err := planSet(current, map[string]string{"t1": "w"}); err != nil || change == nil {
		t.Errorf("updating at the limit = %+v, %v, want allowed", change, err)
	}
}

func TestPlanRemove(t *testing.T) {
	current := map[string]string{"Owner": "web", "env": "prod"}
	got := planRemove(current, []string{"owner", "env", "missing"})
	if !maps.Equal(got, map[string]string{"env": "prod"}) {
		t.Errorf("planRemove() = %v, want only the exact name, with its value", got)
	}
}
