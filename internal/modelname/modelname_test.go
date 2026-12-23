package modelname

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// The entries of the tests. Two ordinary models share the served name
// "same", and one of them has the short name "coder".
var (
	alpha   = Entry{ID: "lib/alpha-7b", Served: "alpha-7b"}
	coder   = Entry{ID: "lib/tern-9b", Served: "tern-9b", Alias: "coder"}
	twinA   = Entry{ID: "lib/same-a", Served: "same"}
	twinB   = Entry{ID: "lib/same-b", Served: "same", Alias: "other"}
	colon   = Entry{ID: "org/x:7b", Served: "x-7b"}
	slash   = Entry{ID: "org/y/z", Served: "y-z"}
	draftA  = Entry{ID: "lib/draft-1b", Served: "draft-1b", Draft: true}
	draftB  = Entry{ID: "lib/draft-2b", Served: "draft-2b", Draft: true}
	shadow  = Entry{ID: "lib/shadow", Served: "shadow", Alias: "alpha-7b"}
	ownSame = Entry{ID: "lib/own", Served: "own", Alias: "own"}
)

func TestResolve(t *testing.T) {
	tests := []struct {
		name    string
		entries []Entry
		text    string
		want    []int
	}{
		{"one served name", []Entry{alpha, coder}, "alpha-7b", []int{0}},
		{"one alias", []Entry{alpha, coder}, "coder", []int{1}},
		{"the served name of a model with an alias", []Entry{alpha, coder}, "tern-9b", []int{1}},
		{"an ID", []Entry{alpha, coder}, "lib/tern-9b", []int{1}},
		{"an ID with a colon", []Entry{colon, alpha}, "org/x:7b", []int{0}},
		{"an ID with a slash", []Entry{slash, alpha}, "org/y/z", []int{0}},
		{"a served name shared by two models", []Entry{twinA, twinB}, "same", []int{0, 1}},
		{"a served name and an alias", []Entry{twinA, twinB, coder}, "other", []int{1}},
		{"a short name that two models share", []Entry{shadow, alpha}, "alpha-7b", []int{0, 1}},
		{"an alias that is the own served name", []Entry{ownSame}, "own", []int{0}},
		{"one draft by its served name", []Entry{alpha, draftA}, "draft-1b", []int{1}},
		{"two drafts by one served name", []Entry{draftA, {ID: "lib/d2", Served: "draft-1b", Draft: true}}, "draft-1b", nil},
		{"an ordinary model wins over a draft", []Entry{draftA, {ID: "lib/o", Served: "draft-1b"}}, "draft-1b", []int{1}},
		{"other case", []Entry{coder}, "Coder", nil},
		{"unknown", []Entry{coder}, "nope", nil},
		{"empty", []Entry{coder, alpha}, "", nil},
		{"two drafts that are not the name", []Entry{draftA, draftB}, "draft-2b", []int{1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Resolve(tt.entries, tt.text); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Resolve(%q) = %v, want %v", tt.text, got, tt.want)
			}
		})
	}
}

func TestPublicRoundTrips(t *testing.T) {
	entries := []Entry{alpha, coder, twinA, twinB, colon, slash, draftA, shadow, ownSame, {ID: "lib/o", Served: "draft-1b"}}
	names := Public(entries)
	if len(names) != len(entries) {
		t.Fatalf("Public gave %d names for %d entries", len(names), len(entries))
	}
	for i, name := range names {
		got := Resolve(entries, name)
		if !reflect.DeepEqual(got, []int{i}) {
			t.Errorf("entry %d: Public gave %q, and Resolve gives %v", i, name, got)
		}
	}
}

func TestPublicChoosesTheName(t *testing.T) {
	tests := []struct {
		name    string
		entries []Entry
		want    []string
	}{
		{"the alias when it is unique", []Entry{coder, alpha}, []string{"coder", "alpha-7b"}},
		{"the served name when the alias is shared", []Entry{coder, {ID: "lib/other", Served: "x", Alias: "coder"}}, []string{"tern-9b", "x"}},
		{"the ID when the served name is shared and there is no alias", []Entry{twinA, {ID: "lib/same-b", Served: "same"}}, []string{"lib/same-a", "lib/same-b"}},
		{"the alias when the served name is shared", []Entry{twinA, twinB}, []string{"lib/same-a", "other"}},
		{"a draft gets its ID", []Entry{draftA, alpha}, []string{"lib/draft-1b", "alpha-7b"}},
		{"the ID when there is no served name", []Entry{{ID: "lib/nameless"}}, []string{"lib/nameless"}},
		{"a served name of another model's ID is not unique", []Entry{{ID: "lib/a", Served: "lib/b"}, {ID: "lib/b", Served: "b"}}, []string{"lib/a", "b"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Public(tt.entries); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Public = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCheckAlias(t *testing.T) {
	long := strings.Repeat("a", MaxAlias)
	tests := []struct {
		alias string
		ok    bool
	}{
		{"coder", true},
		{"a", true},
		{"7b.chat-2", true},
		{long, true},
		{long + "a", false},
		{"", false},
		{"Coder", false},
		{"a:b", false},
		{"a/b", false},
		{"a b", false},
		{"-coder", false},
		{".coder", false},
		{"coder-", false},
		{"coder.", false},
		{"café", false},
	}
	for _, tt := range tests {
		err := CheckAlias(tt.alias)
		if (err == nil) != tt.ok {
			t.Errorf("CheckAlias(%q) = %v, want ok %v", tt.alias, err, tt.ok)
		}
	}
}

func TestCheckRecipe(t *testing.T) {
	long := strings.Repeat("a", MaxRecipe)
	tests := []struct {
		name string
		ok   bool
	}{
		{"long", true},
		{"ctx-32k", true},
		{"v1.5", true},
		{long, true},
		{"", false},
		{long + "a", false},
		{"Long", false},
		{"a:b", false},
		{"a/b", false},
		{`a\b`, false},
		{"..", false},
		{".a", false},
		{"a-", false},
		{"a=b", false},
		{"a b", false},
		{"café", false},
		{"a\x01b", false},
		{"a\nb", false},
	}
	for _, tt := range tests {
		err := CheckRecipe(tt.name)
		if (err == nil) != tt.ok {
			t.Errorf("CheckRecipe(%q) = %v, want ok %v", tt.name, err, tt.ok)
		}
		if err != nil && !errors.Is(err, ErrRecipe) {
			t.Errorf("CheckRecipe(%q) = %v, want ErrRecipe", tt.name, err)
		}
	}
}

func TestTaken(t *testing.T) {
	entries := []Entry{alpha, coder, draftA}
	tests := []struct {
		name  string
		id    string
		alias string
		want  int
	}{
		{"the ID of another model", "lib/x", "lib/alpha-7b", 0},
		{"the served name of another model", "lib/x", "alpha-7b", 0},
		{"the alias of another model", "lib/x", "coder", 1},
		{"the served name of a draft", "lib/x", "draft-1b", 2},
		{"the own served name", "lib/tern-9b", "tern-9b", -1},
		{"the own alias", "lib/tern-9b", "coder", -1},
		{"a free name", "lib/x", "fresh", -1},
		{"no alias", "lib/x", "", -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Taken(entries, tt.id, tt.alias); got != tt.want {
				t.Errorf("Taken(%q) = %d, want %d", tt.alias, got, tt.want)
			}
		})
	}
}

func TestSplit(t *testing.T) {
	tests := []struct {
		name, base, recipe string
		ok                 bool
	}{
		{"coder", "", "", false},
		{"coder:long", "coder", "long", true},
		{"org/x:7b:long", "org/x:7b", "long", true},
		{"a:b:c", "a:b", "c", true},
		{"coder:", "", "", false},
		{":long", "", "", false},
		{"provider/coder:long", "provider/coder", "long", true},
		{"coder:long/x", "coder", "long/x", true},
	}
	for _, tt := range tests {
		base, recipe, ok := Split(tt.name)
		if base != tt.base || recipe != tt.recipe || ok != tt.ok {
			t.Errorf("Split(%q) = %q, %q, %v; want %q, %q, %v", tt.name, base, recipe, ok, tt.base, tt.recipe, tt.ok)
		}
	}
}
