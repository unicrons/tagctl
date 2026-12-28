package gcp

import "testing"

func TestUnlabelablePattern(t *testing.T) {
	cases := []struct {
		pattern string
		want    string
	}{
		{`^.+@.+$`, `'@'`},
		{`^[A-Z]{2,4}-\d{3,6}$`, `[A-Z]`},
		{`^Team-[a-z]+$`, `'T'`},
		{`^(?i)team-[a-z]+$`, ""},
		{`^[a-z0-9-]+$`, ""},
		{`^(dev|staging|prod)$`, ""},
		{`^(Dev|Prod)$`, `'D'`},
		{`^(Dev|prod)$`, ""},
		{`^x( y)?$`, ""},
		{`^cc [0-9]+$`, `' '`},
		{`^[A-Za-z]+$`, ""},
		{`^[^a-z]+$`, ""},
		{`^\S+\.\S+$`, `'.'`},
		{`[`, ""},
		{``, ""},
	}
	for _, tc := range cases {
		if got := UnlabelablePattern(tc.pattern); got != tc.want {
			t.Errorf("UnlabelablePattern(%q) = %q, want %q", tc.pattern, got, tc.want)
		}
	}
}

func TestValidLabelKeyAndValue(t *testing.T) {
	for key, want := range map[string]bool{"owner": true, "cost-center": true, "Owner": false, "1team": false, "": false, "data_class": true, "a b": false} {
		if got := ValidLabelKey(key); got != want {
			t.Errorf("ValidLabelKey(%q) = %v, want %v", key, got, want)
		}
	}
	for value, want := range map[string]bool{"prod": true, "": true, "Prod": false, "a@b.com": false, "équipe": true, "team a": false} {
		if got := ValidLabelValue(value); got != want {
			t.Errorf("ValidLabelValue(%q) = %v, want %v", value, got, want)
		}
	}
}
