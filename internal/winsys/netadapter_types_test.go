package winsys

import (
	"strings"
	"testing"
)

func TestCutDescription(t *testing.T) {
	long := strings.Repeat("é", MaxAdapterDescription+5)
	tests := []struct {
		name, in, want string
	}{
		{"short", "Example Wireless Adapter", "Example Wireless Adapter"},
		{"spaces around", "  Example Ethernet Adapter  ", "Example Ethernet Adapter"},
		{"exactly the bound", strings.Repeat("a", MaxAdapterDescription), strings.Repeat("a", MaxAdapterDescription)},
		{"longer than the bound, in characters", long, strings.Repeat("é", MaxAdapterDescription)},
		{"empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cutDescription(tt.in); got != tt.want {
				t.Errorf("cutDescription = %q, want %q", got, tt.want)
			}
		})
	}
}
