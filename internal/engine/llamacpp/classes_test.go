package llamacpp

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/engine"
)

// TestEveryRecordedOptionIsSorted fails when a long spelling of a recorded
// help text is in no class. When a new build is recorded and this test fails,
// sort each spelling that it names in classes.go: as a setting or free only
// if it is harmless in a shared recipe, as refused if it opens a listener,
// downloads, runs tools, names a file, puts a secret on the command line,
// writes prompts, or prints and ends, and as closed if the adapter has no use
// for it. An option that is not sure to be harmless is never free.
func TestEveryRecordedOptionIsSorted(t *testing.T) {
	sorting := NewSorting()
	for _, dir := range recordedBuilds() {
		table := ParseHelp(recordedHelp(t, dir))
		var missing []string
		for _, name := range table.LongNames() {
			if _, ok := sorting.Of(name); !ok {
				missing = append(missing, "--"+name)
			}
		}
		if len(missing) > 0 {
			t.Errorf("%s: %d long spellings are in no class: %s", dir, len(missing), strings.Join(missing, " "))
		}
	}
}

// TestOneOptionHasOneClass checks that the spellings of one option do not
// disagree in a way that would open it: an option holds no refused or managed
// spelling next to an offered one, and an option has at most the classes that
// the table gives it on purpose.
func TestOneOptionHasOneClass(t *testing.T) {
	sorting := NewSorting()
	for _, dir := range recordedBuilds() {
		for _, o := range ParseHelp(recordedHelp(t, dir)).Options {
			long := o.Long()
			var classes []Class
			for _, name := range long {
				c, _ := sorting.Of(name)
				if !slices.Contains(classes, c) {
					classes = append(classes, c)
				}
			}
			offered, stricter := false, false
			for _, c := range classes {
				switch c {
				case ClassSchema, ClassFree:
					offered = true
				case ClassManaged, ClassRefused, ClassClosed:
					stricter = true
				}
			}
			if offered && stricter {
				t.Errorf("%s: the option %v has spellings in the classes %v: an option is offered whole or not at all", dir, long, classes)
			}
		}
	}
}

func TestNoSpellingIsInTwoGroups(t *testing.T) {
	seen := make(map[string]string)
	for _, g := range NewSorting().Groups() {
		if g.Class == ClassRefused || g.Class == ClassClosed || g.Class == ClassManaged || g.Class == ClassAlias {
			if strings.TrimSpace(g.Reason) == "" {
				t.Errorf("a group of the class %s has no reason: %v", g.Class, g.Names[:1])
			}
		}
		if len(g.Names) == 0 {
			t.Errorf("a group of the class %s is empty", g.Class)
		}
		for _, name := range g.Names {
			if prev, dup := seen[name]; dup {
				t.Errorf("--%s is in the class %s and in the class %s", name, prev, g.Class)
			}
			seen[name] = string(g.Class)
			if strings.HasPrefix(name, "-") || name != strings.ToLower(name) {
				t.Errorf("--%s is not written as a long spelling without dashes in lower case", name)
			}
		}
	}
}

// TestEverySortedNameIsPrinted catches a spelling in the table that no
// recorded build prints, which is a typo or a name left from an older build.
func TestEverySortedNameIsPrinted(t *testing.T) {
	printed := make(map[string]bool)
	for _, dir := range recordedBuilds() {
		for _, name := range ParseHelp(recordedHelp(t, dir)).LongNames() {
			printed[name] = true
		}
	}
	for _, g := range NewSorting().Groups() {
		for _, name := range g.Names {
			if !printed[name] {
				t.Errorf("--%s is sorted as %s and no recorded build prints it", name, g.Class)
			}
		}
	}
}

// TestFlatListsHoldEverySpelling checks the lists that the contract reads:
// every long spelling that a recorded build prints for a managed or refused
// option is in ManagedKeys or RefusedKeys, or it is not a plain name, which
// no recipe can write.
func TestFlatListsHoldEverySpelling(t *testing.T) {
	a := New(Deps{})
	managed, refused := a.ManagedKeys(), a.RefusedKeys()
	for _, dir := range recordedBuilds() {
		for _, o := range ParseHelp(recordedHelp(t, dir)).Options {
			for _, name := range o.Long() {
				class, _ := a.sorting.Of(name)
				var list []string
				switch class {
				case ClassManaged:
					list = managed
				case ClassRefused:
					list = refused
				default:
					continue
				}
				if engine.CheckKey(name) != nil {
					continue
				}
				if !slices.Contains(list, name) {
					t.Errorf("%s: --%s is %s and is not in the flat list", dir, name, class)
				}
			}
		}
	}
	for _, list := range [][]string{managed, refused} {
		for _, name := range list {
			if err := engine.CheckKey(name); err != nil {
				t.Errorf("the flat list holds %q, which is not a plain name", name)
			}
		}
	}
}

// A spelling that is not a plain name is never reachable from a recipe.
func TestSpellingsThatAreNotPlainCannotBeSet(t *testing.T) {
	var found int
	for _, g := range NewSorting().Groups() {
		for _, name := range g.Names {
			if engine.CheckKey(name) == nil {
				continue
			}
			found++
			req := request(t, upstreamDir)
			req.Options = engine.Options{name: engine.Bool(true)}
			if _, err := New(Deps{}).Plan(context.Background(), req); !engine.HasCode(err, engine.CodeOptionKeyInvalid) {
				t.Errorf("--%s: error = %v, want %q", name, err, engine.CodeOptionKeyInvalid)
			}
		}
	}
	if found == 0 {
		t.Error("the table holds no spelling that is not a plain name; the test has nothing to check")
	}
}

// TestOfferedOptionsNameNoFile checks the placeholder that the build prints
// for the value of each option that a recipe may set. A placeholder that
// names a file, a folder, a path or an address means that the option reads or
// serves something of this machine, and it belongs in the refused class. The
// test reads the recorded builds, and it is the test to run again for each
// build that is recorded.
func TestOfferedOptionsNameNoFile(t *testing.T) {
	sorting := NewSorting()
	for _, dir := range recordedBuilds() {
		for _, o := range ParseHelp(recordedHelp(t, dir)).Options {
			offered := false
			for _, name := range o.Long() {
				if c, _ := sorting.Of(name); c.offered() {
					offered = true
				}
			}
			if !offered {
				continue
			}
			value := strings.ToUpper(o.Value)
			for _, word := range []string{"FNAME", "FILE", "PATH", "DIR", "URL", "REPO", "SOCK", "HOST", "ADDR"} {
				if strings.Contains(value, word) {
					t.Errorf("%s: the option %v may be set by a recipe and its value is %q", dir, o.Long(), o.Value)
				}
			}
		}
	}
}

// TestSwitchesAreNotGivenValues checks the other side: an offered option that
// the table prints without a value is a switch, and an option that takes a
// value is not one. The adapter writes a switch as a bare flag, so a value
// option that a recipe sets to true would take the next argument as its value.
// The test lists the offered options of each kind, so a change in a build that
// turns one into the other shows up as a difference.
func TestSwitchesAreNotGivenValues(t *testing.T) {
	for _, dir := range recordedBuilds() {
		table := ParseHelp(recordedHelp(t, dir))
		for _, st := range settings() {
			if st.Key == SettingExpertCacheReserve {
				continue
			}
			o, ok := table.Lookup(st.Key)
			if !ok {
				continue
			}
			isSwitch := st.Type == engine.TypeBool
			if isSwitch == o.TakesValue() {
				t.Errorf("%s: the setting %q has the type %s and the build prints the value %q", dir, st.Key, st.Type, o.Value)
			}
			if st.Off != "" {
				if off, ok := table.Lookup(st.Off); !ok || off.TakesValue() {
					t.Errorf("%s: %q does not turn %q off as a switch", dir, st.Off, st.Key)
				}
			}
		}
	}
}
