package openclaw

import (
	"path/filepath"
	"testing"
)

func TestModelRef(t *testing.T) {
	if got := ModelRef("example-model-7b"); got != "spork/example-model-7b" {
		t.Errorf("ModelRef = %q, want spork/example-model-7b", got)
	}
}

func TestManual(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	other := t.TempDir()
	env := func(vars map[string]string) func(string) string {
		return func(name string) string { return vars[name] }
	}
	cases := []struct {
		name string
		vars map[string]string
		want bool
	}{
		{name: "no variables", vars: nil, want: false},
		{name: "HOME equal to the home folder", vars: map[string]string{"HOME": home}, want: false},
		{name: "HOME naming another folder", vars: map[string]string{"HOME": other}, want: true},
	}
	for _, name := range moveVars() {
		cases = append(cases, struct {
			name string
			vars map[string]string
			want bool
		}{name: name, vars: map[string]string{name: "example-value"}, want: true})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Manual(home, env(tc.vars))
			if (got != "") != tc.want {
				t.Errorf("Manual = %q, want a reason: %v", got, tc.want)
			}
		})
	}
}

func TestKeyRef(t *testing.T) {
	if KeyRef != "${SPORK_API_KEY}" {
		t.Errorf("KeyRef = %q, want ${SPORK_API_KEY}", KeyRef)
	}
}
