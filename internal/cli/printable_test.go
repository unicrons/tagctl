package cli

import "testing"

func TestPrintable_HidesFormatCharactersAndWorkflowCommands(t *testing.T) {
	for in, want := range map[string]string{
		"owner":                 "owner",
		"owner\u200b":           "owner?",
		"evil\u202etxt.exe":     "evil?txt.exe",
		"::error::compromised":  "?:error::compromised",
		"  ::warning title=x::": "  ?:warning title=x::",
		"line\nbreak":           "line?break",
		"a::b":                  "a::b",
	} {
		if got := printable(in); got != want {
			t.Errorf("printable(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTruncate_KeepsRunesWhole(t *testing.T) {
	for _, tc := range []struct {
		in   string
		max  int
		want string
	}{
		{"équipe-données", 6, "équip…"},
		{"日本語のタグ", 4, "日本語…"},
		{"short", 10, "short"},
		{"ab", 1, "a"},
	} {
		if got := truncate(tc.in, tc.max); got != tc.want {
			t.Errorf("truncate(%q, %d) = %q, want %q", tc.in, tc.max, got, tc.want)
		}
	}
}
