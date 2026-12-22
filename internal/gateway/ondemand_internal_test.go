package gateway

import "testing"

func TestJoinNames(t *testing.T) {
	tests := []struct {
		in   []string
		want string
	}{
		{nil, ""},
		{[]string{"Basalt"}, "Basalt"},
		{[]string{"Basalt", "vLLM"}, "Basalt and vLLM"},
		{[]string{"Basalt", "llama.cpp", "vLLM"}, "Basalt, llama.cpp and vLLM"},
	}
	for _, tt := range tests {
		if got := joinNames(tt.in); got != tt.want {
			t.Errorf("joinNames(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
