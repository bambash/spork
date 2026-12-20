package vllm

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/engine"
)

// recordedTable reads the help text that was recorded from a build of the
// port.
func recordedTable(t *testing.T) HelpTable {
	t.Helper()
	data, err := os.ReadFile("testdata/serve-help-all.txt")
	if err != nil {
		t.Fatal(err)
	}
	return ParseHelp(string(data))
}

// TestEveryRecordedOptionIsSorted fails when an option of the recorded help
// text is in no group of sorting. When a new build is recorded, the failure
// names the options to sort: put each one in the group of its class, with
// the reason that the group states. An option that is left out stays closed.
func TestEveryRecordedOptionIsSorted(t *testing.T) {
	c := newClasses()
	var unsorted []string
	for _, o := range recordedTable(t).Options {
		if _, ok := c.classOf(o); !ok {
			unsorted = append(unsorted, o.Name())
		}
	}
	if len(unsorted) > 0 {
		t.Fatalf("%d options of the recorded help text are in no class of sorting(): %s", len(unsorted), strings.Join(unsorted, " "))
	}
}

// TestSortedNamesExist fails for a name of sorting that the recorded help
// text does not print, which is a typo or an option that a build dropped.
func TestSortedNamesExist(t *testing.T) {
	table := recordedTable(t)
	c := newClasses()
	for _, name := range c.all() {
		if _, ok := table.Lookup(name); !ok {
			t.Errorf("sorting() names %q, which the recorded help text does not print", name)
		}
	}
}

func TestSortedNamesAreSortedOnce(t *testing.T) {
	seen := map[string]bool{}
	for _, g := range sorting() {
		for _, name := range g.names {
			if seen[name] {
				t.Errorf("%q is in two groups of sorting()", name)
			}
			seen[name] = true
		}
	}
}

// TestSchemaMatchesSorting: the settings of the schema and the group of class
// schema name the same options.
func TestSchemaMatchesSorting(t *testing.T) {
	got := slices.Sorted(slices.Values(schemaKeys()))
	want := newClasses().names(classSchema)
	if !slices.Equal(got, want) {
		t.Fatalf("schema keys %v differ from the group of class schema %v", got, want)
	}
}

// TestSpellingsOfManagedAndRefusedOptions: the lists hold every spelling of
// an option of the class, as the table prints them: the long names, the
// negated forms and the short forms.
func TestSpellingsOfManagedAndRefusedOptions(t *testing.T) {
	a := New(Options{})
	table := recordedTable(t)
	c := newClasses()
	for _, o := range table.Options {
		cl, _ := c.classOf(o)
		var list []string
		switch cl {
		case classManaged:
			list = a.ManagedKeys()
		case classRefused:
			list = a.RefusedKeys()
		default:
			// An option that a recipe may reach has no alias that is
			// refused. The aliases of the others stay closed.
			continue
		}
		spellings := slices.Concat(o.Long, o.Short)
		for _, s := range spellings {
			if engine.CheckKey(s) != nil {
				// "-O" style spellings cannot be a recipe key at all.
				continue
			}
			if !slices.Contains(list, s) {
				t.Errorf("the spelling %q of the %s option %q is not in the list", s, cl, o.Name())
			}
		}
	}
}

// TestOnlyOnePrintedSpellingIsOffered: an alias of an open option is closed,
// so a recipe cannot set one option under two names.
func TestOnlyOnePrintedSpellingIsOffered(t *testing.T) {
	a := New(Options{})
	s := a.survey(recordedTable(t), false)
	if s.Capabilities.HasOption("device-memory-utilization") {
		t.Fatal("the alias device-memory-utilization is offered")
	}
	if !s.Capabilities.HasOption("gpu-memory-utilization") {
		t.Fatal("gpu-memory-utilization is not offered")
	}
}

// TestRecordedSummary pins the counts of the recorded text, which the pull
// request reports.
func TestRecordedSummary(t *testing.T) {
	table := recordedTable(t)
	c := newClasses()
	counts := map[class]int{}
	for _, o := range table.Options {
		cl, _ := c.classOf(o)
		counts[cl]++
	}
	t.Logf("printed %d: schema %d, free %d, managed %d, refused %d, closed %d",
		len(table.Options), counts[classSchema], counts[classFree], counts[classManaged], counts[classRefused], counts[classClosed])
	if total := counts[classSchema] + counts[classFree] + counts[classManaged] + counts[classRefused] + counts[classClosed]; total != len(table.Options) {
		t.Fatalf("the classes add up to %d, want %d", total, len(table.Options))
	}
}
