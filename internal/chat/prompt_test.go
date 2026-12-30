package chat

import (
	"strings"
	"testing"
)

func TestProjectRules(t *testing.T) {
	all := map[string]string{"a": "stay in F minor", "b": "keep it at 90"}
	for _, c := range []struct{ open, began, has, not string }{
		{"a", "a", "F minor", "cannot see"},
		{"b", "a", "at 90", "F minor"}, // another project was opened
		{"c", "a", "", "F minor"},
		{"", "a", "cannot see", "F minor"}, // FL Studio shows no name
		{"", "", "", "instructions"},
	} {
		got := projectRules(all, c.open, c.began)
		if !strings.Contains(got, c.has) || strings.Contains(got, c.not) || (c.has == "" && got != "") {
			t.Errorf("open %q, began %q: %q", c.open, c.began, got)
		}
	}
}
