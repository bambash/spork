package advisor

import (
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

func TestAdviseRefusal(t *testing.T) {
	tests := []struct {
		name     string
		code     string
		key      string
		wantOK   bool
		wantCode Code
		wantKey  string
		wantStep string
	}{
		{
			name:     "a refused setting names the key that the start sent",
			code:     apitypes.CodeLaunchRefused,
			key:      "moe-cache-mib",
			wantOK:   true,
			wantCode: "setting_refused",
			wantKey:  "moe-cache-mib",
			wantStep: "Open the launch settings, set moe-cache-mib back to its default, and load again.",
		},
		{
			name:     "a refusal without a key gives the general step",
			code:     apitypes.CodeLaunchRefused,
			wantOK:   true,
			wantCode: "setting_refused",
			wantStep: "Open the launch settings, remove the settings that you added, and load again.",
		},
		{
			name:     "a key that is not a plain name is left out",
			code:     apitypes.CodeLaunchRefused,
			key:      "Bad Key With Spaces",
			wantOK:   true,
			wantCode: "setting_refused",
			wantStep: "Open the launch settings, remove the settings that you added, and load again.",
		},
		{
			name:     "no free port has its own step and no action",
			code:     apitypes.CodeNoFreePort,
			wantOK:   true,
			wantCode: "no_free_port",
			wantStep: noFreePortNextStep,
		},
		{
			name:   "a code that the plan does not list gets no advice",
			code:   apitypes.CodeBusy,
			wantOK: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := AdviseRefusal(tt.code, tt.key)
			if ok != tt.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tt.wantOK)
			}
			if !ok {
				return
			}
			if got.Code != tt.wantCode || got.NextStep != tt.wantStep {
				t.Errorf("advice = %+v, want code %q and step %q", got, tt.wantCode, tt.wantStep)
			}
			if got.Setting != tt.wantKey {
				t.Errorf("setting = %q, want %q", got.Setting, tt.wantKey)
			}
			if got.Harmless == nil {
				t.Error("harmless is nil, want an empty slice")
			}
			if got.Cause == "" || strings.Contains(got.Cause, "{setting}") || strings.Contains(got.NextStep, "{setting}") {
				t.Errorf("advice %+v has an empty cause or an unfilled placeholder", got)
			}
		})
	}
}

func TestNoFreePortHasNoAction(t *testing.T) {
	got, _ := AdviseRefusal(apitypes.CodeNoFreePort, "")
	if got.Action != ActionNone {
		t.Errorf("action = %q, want none", got.Action)
	}
	if slices.Contains(keysOf(Rules()), got.Code) {
		t.Errorf("code %q is a rule of the failures, want a refusal only", got.Code)
	}
}

func keysOf(rules []Rule) []Code {
	out := make([]Code, 0, len(rules))
	for _, r := range rules {
		out = append(out, r.Code)
	}
	return out
}
