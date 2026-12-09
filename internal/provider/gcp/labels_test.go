package gcp

import (
	"fmt"
	"maps"
	"strings"
	"testing"
)

func TestValidateLabels(t *testing.T) {
	tooMany := map[string]string{}
	for i := range maxLabels + 1 {
		tooMany[fmt.Sprintf("k%d", i)] = "v"
	}
	tests := []struct {
		name    string
		labels  map[string]string
		wantErr string
	}{
		{"valid", map[string]string{"owner": "team-a", "cost_center": "1234", "empty": "", "café": "ñandú"}, ""},
		{"uppercase key", map[string]string{"Owner": "a"}, `label key "Owner" is not valid`},
		{"key starting with a digit", map[string]string{"1owner": "a"}, `label key "1owner"`},
		{"key too long", map[string]string{"a" + strings.Repeat("b", 63): "x"}, "is not valid"},
		{"uppercase value", map[string]string{"env": "Prod"}, `value "Prod" of label "env"`},
		{"email value", map[string]string{"owner": "me@example.com"}, `value "me@example.com"`},
		{"value too long", map[string]string{"env": strings.Repeat("a", 64)}, "is not a valid GCP label value"},
		{"too many labels", tooMany, "at most 64 per resource"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateLabels(tt.labels)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("validateLabels() = %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("validateLabels() = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestMergeLabels(t *testing.T) {
	current := map[string]string{"a": "1", "b": "2", "c": "3"}
	got := mergeLabels(current, map[string]string{"b": "20", "d": "4"}, []string{"c", "missing"})
	want := map[string]string{"a": "1", "b": "20", "d": "4"}
	if !maps.Equal(got, want) {
		t.Errorf("mergeLabels() = %v, want %v", got, want)
	}
	if current["b"] != "2" || current["c"] != "3" {
		t.Errorf("mergeLabels modified its input: %v", current)
	}
}
