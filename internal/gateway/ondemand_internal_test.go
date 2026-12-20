package gateway

import (
	"reflect"
	"testing"
)

func TestPublicIDs(t *testing.T) {
	models := []Model{
		{ID: "lib/alpha", Name: "alpha"},
		{ID: "lib/same-a", Name: "same"},
		{ID: "lib/same-b", Name: "same"},
		{ID: "lib/nameless"},
	}
	want := map[string]string{
		"lib/alpha": "alpha", "lib/same-a": "lib/same-a", "lib/same-b": "lib/same-b", "lib/nameless": "lib/nameless",
	}
	if got := publicIDs(models); !reflect.DeepEqual(got, want) {
		t.Errorf("publicIDs = %v, want %v", got, want)
	}
}

func TestPickModel(t *testing.T) {
	models := []Model{{ID: "lib/alpha", Name: "alpha"}, {ID: "lib/same-a", Name: "same"}, {ID: "lib/same-b", Name: "same"}}
	tests := []struct {
		name, want string
	}{
		{"alpha", "lib/alpha"},
		{"lib/alpha", "lib/alpha"},
		{"lib/same-b", "lib/same-b"},
		{"same", ""},
		{"Alpha", ""},
		{"", ""},
	}
	for _, tt := range tests {
		m, ok := pickModel(models, tt.name)
		if ok != (tt.want != "") || m.ID != tt.want {
			t.Errorf("pickModel(%q) = %q, %v; want %q", tt.name, m.ID, ok, tt.want)
		}
	}
}

func TestWantsStream(t *testing.T) {
	tests := []struct {
		body string
		want bool
	}{
		{`{"stream":true}`, true},
		{`{"model":"a","stream": true }`, true},
		{`{"stream":false,"stream":true}`, true},
		{`{"stream":false}`, false},
		{`{"stream":"true"}`, false},
		{`{"Stream":true}`, false},
		{`{"a":{"stream":true}}`, false},
		{`{}`, false},
	}
	for _, tt := range tests {
		if got := wantsStream([]byte(tt.body)); got != tt.want {
			t.Errorf("wantsStream(%s) = %v, want %v", tt.body, got, tt.want)
		}
	}
}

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
