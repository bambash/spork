package doctor

import (
	"testing"

	"github.com/bambash/spork/internal/machine"
)

func TestUnderWSL2(t *testing.T) {
	tests := []struct {
		name      string
		profile   machine.Profile
		wsl2, ok  bool
		wantValue string
	}{
		{"WSL2", machine.Profile{Linux: &machine.Linux{WSL2: true}}, true, true, "yes"},
		{"not WSL2", machine.Profile{Linux: &machine.Linux{}}, false, true, "no"},
		{"no Linux part", machine.Profile{}, false, false, "not read"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wsl2, known := underWSL2(tt.profile)
			if wsl2 != tt.wsl2 || known != tt.ok {
				t.Errorf("underWSL2 = %t, %t; want %t, %t", wsl2, known, tt.wsl2, tt.ok)
			}
			if got := wsl2Text(wsl2, known); got != tt.wantValue {
				t.Errorf("wsl2Text = %q, want %q", got, tt.wantValue)
			}
		})
	}
}
