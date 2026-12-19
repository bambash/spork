package winsys

import "testing"

func TestPowerModeFromOverlay(t *testing.T) {
	tests := []struct {
		name    string
		overlay string
		want    PowerMode
	}{
		{"best efficiency", "961cc777-2547-4f9d-8174-7d86181b8a7a", PowerModeBestEfficiency},
		{"balanced has the GUID of zeros", "00000000-0000-0000-0000-000000000000", PowerModeBalanced},
		{"better performance", "3af9b8d9-7c97-431d-ad78-34a8bfea439f", PowerModeBetterPerformance},
		{"best performance", "ded574b5-45a0-4f42-8737-46345c09c238", PowerModeBestPerformance},
		{"invented GUID", "a1b2c3d4-0001-4002-8003-0123456789ab", PowerModeOther},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			overlay, err := parseGUID(tt.overlay)
			if err != nil {
				t.Fatalf("parseGUID(%q): %v", tt.overlay, err)
			}
			if got := powerModeFromOverlay(overlay); got != tt.want {
				t.Errorf("powerModeFromOverlay(%s) = %v, want %v", tt.overlay, got, tt.want)
			}
		})
	}
	if got := powerModeFromOverlay(guid{}); got != PowerModeBalanced {
		t.Errorf("powerModeFromOverlay(guid{}) = %v, want %v", got, PowerModeBalanced)
	}
}

func TestPowerModeString(t *testing.T) {
	tests := map[PowerMode]string{
		PowerModeBestEfficiency:    "Best power efficiency",
		PowerModeBalanced:          "Balanced",
		PowerModeBetterPerformance: "Better performance",
		PowerModeBestPerformance:   "Best performance",
		PowerModeOther:             "another mode",
		PowerMode(99):              "another mode",
	}
	for mode, want := range tests {
		if got := mode.String(); got != want {
			t.Errorf("PowerMode(%d).String() = %q, want %q", int(mode), got, want)
		}
	}
}
