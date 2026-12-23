package config

import (
	"reflect"
	"slices"
	"strconv"
	"testing"
)

func TestDescribeHasEveryKeyInOrder(t *testing.T) {
	infos := Describe()
	keys := Keys()
	if len(infos) != len(keys) {
		t.Fatalf("Describe() has %d entries and Keys() has %d", len(infos), len(keys))
	}
	def := Default()
	for i, info := range infos {
		if info.Key != keys[i] {
			t.Errorf("entry %d describes %q, want %q", i, info.Key, keys[i])
			continue
		}
		if !slices.Contains([]string{TypeBool, TypeInt, TypeString}, info.Type) {
			t.Errorf("%s has the type %q, want bool, int or string", info.Key, info.Type)
		}
		if info.List != IsList(info.Key) {
			t.Errorf("%s: List = %v, and IsList gives %v", info.Key, info.List, IsList(info.Key))
		}
		want, err := Get(def, info.Key)
		if err != nil {
			t.Fatalf("Get(%s): %v", info.Key, err)
		}
		if info.Default != want {
			t.Errorf("%s: Default = %q, and Get of the defaults gives %q", info.Key, info.Default, want)
		}
	}
}

// The description of a setting holds only the limits that its type can
// have. Validate reads the choices of a string or a list of strings, and the
// limits of a number; a limit anywhere else would be reported and never
// enforced.
func TestDescribeGivesEachTypeItsOwnLimits(t *testing.T) {
	for _, info := range Describe() {
		if len(info.Choices) > 0 && info.Type != TypeString {
			t.Errorf("%s has choices, and it is not a string or a list of strings", info.Key)
		}
		if (info.Min != nil || info.Max != nil) && info.Type != TypeInt {
			t.Errorf("%s has a least or a most, and it is not a number", info.Key)
		}
		if info.Min != nil && info.Max != nil && *info.Min > *info.Max {
			t.Errorf("%s: the least, %d, is above the most, %d", info.Key, *info.Min, *info.Max)
		}
		if slices.Contains(info.Choices, "") {
			t.Errorf("%s has an empty choice", info.Key)
		}
	}
}

func TestLimitsNameRealSettings(t *testing.T) {
	keys := Keys()
	for key := range limitsByKey() {
		if !slices.Contains(keys, key) {
			t.Errorf("there are limits for %q, which is not a setting", key)
		}
	}
}

// The description is part of the contract with the settings page. This table
// states it once more, so a change to a type, a choice or a limit is seen.
func TestDescribeGivesTheDocumentedLimits(t *testing.T) {
	type entry struct {
		Type    string
		List    bool
		Choices []string
		// Min and Max are -1 for a setting without that limit.
		Min, Max int
	}
	const none = -1
	want := map[string]entry{
		"control.host":                    {TypeString, false, nil, none, none},
		"control.port":                    {TypeInt, false, nil, 1, 65535},
		"control.lan":                     {TypeBool, false, nil, none, none},
		"gateway.host":                    {TypeString, false, nil, none, none},
		"gateway.port":                    {TypeInt, false, nil, 1, 65535},
		"gateway.lan":                     {TypeBool, false, nil, none, none},
		"gateway.load_on_demand":          {TypeBool, false, nil, none, none},
		"gateway.on_demand_engines":       {TypeString, true, []string{"basalt", "llamacpp", "vllm"}, none, none},
		"network.addresses":               {TypeString, true, nil, none, none},
		"models.dir":                      {TypeString, false, nil, none, none},
		"models.extra_dirs":               {TypeString, true, nil, none, none},
		"engines.port_min":                {TypeInt, false, nil, 1, 65535},
		"engines.port_max":                {TypeInt, false, nil, 1, 65535},
		"engines.dirs":                    {TypeString, true, nil, none, none},
		"engines.cublas_dir":              {TypeString, false, nil, none, none},
		"engines.repos.basalt.repo":       {TypeString, false, nil, none, none},
		"engines.repos.basalt.accepted":   {TypeString, false, nil, none, none},
		"engines.repos.llamacpp.repo":     {TypeString, false, nil, none, none},
		"engines.repos.llamacpp.accepted": {TypeString, false, nil, none, none},
		"engines.repos.vllm.repo":         {TypeString, false, nil, none, none},
		"engines.repos.vllm.accepted":     {TypeString, false, nil, none, none},
		"updates.check":                   {TypeBool, false, nil, none, none},
		"power.sleep_guard":               {TypeBool, false, nil, none, none},
		"power.throttle_guard":            {TypeBool, false, nil, none, none},
		"power.lid_policy":                {TypeString, false, []string{"warn", "unload", "ignore"}, none, none},
		"ui.theme":                        {TypeString, false, []string{"system", "linen", "cast-iron"}, none, none},
		"ui.plain_speech":                 {TypeBool, false, nil, none, none},
		"logs.max_size_mb":                {TypeInt, false, nil, 1, none},
		"logs.max_files":                  {TypeInt, false, nil, 1, none},
		"history.enabled":                 {TypeBool, false, nil, none, none},
		"history.retention_days":          {TypeInt, false, nil, 1, 36500},
		"chat.keep_history":               {TypeBool, false, nil, none, none},
	}
	number := func(limit *int) int {
		if limit == nil {
			return none
		}
		return *limit
	}
	infos := Describe()
	if len(infos) != len(want) {
		t.Errorf("Describe() has %d entries, want %d", len(infos), len(want))
	}
	for _, info := range infos {
		w, ok := want[info.Key]
		if !ok {
			t.Errorf("%s is described and the table of this test does not hold it", info.Key)
			continue
		}
		got := entry{info.Type, info.List, info.Choices, number(info.Min), number(info.Max)}
		if !reflect.DeepEqual(got, w) {
			t.Errorf("%s is described as %+v, want %+v", info.Key, got, w)
		}
	}
}

// problemsFor returns the problems of cfg that have the given key and one of
// the given codes.
func problemsFor(cfg Config, key string, codes ...string) []Problem {
	var found []Problem
	for _, p := range cfg.Validate() {
		if p.Key == key && slices.Contains(codes, p.Code) {
			found = append(found, p)
		}
	}
	return found
}

// What Describe reports, Validate enforces: a number outside its limits and
// a string outside its choices fail, and a value at a limit does not. The
// test walks the description, so it covers a setting that is added later.
func TestValidateEnforcesWhatDescribeReports(t *testing.T) {
	// setTo returns the defaults with one key set by its text.
	setTo := func(t *testing.T, key, value string) Config {
		t.Helper()
		cfg := Default()
		if err := Set(&cfg, key, value); err != nil {
			t.Fatalf("Set(%s, %q): %v", key, value, err)
		}
		return cfg
	}
	checked := 0
	for _, info := range Describe() {
		rangeCodes := []string{CodePortOutOfRange, CodeOutOfRange}
		if info.Min != nil {
			checked++
			below, least := strconv.Itoa(*info.Min-1), strconv.Itoa(*info.Min)
			if got := problemsFor(setTo(t, info.Key, below), info.Key, rangeCodes...); len(got) != 1 {
				t.Errorf("%s = %s, below the least: problems = %+v, want one", info.Key, below, got)
			}
			if got := problemsFor(setTo(t, info.Key, least), info.Key, rangeCodes...); len(got) != 0 {
				t.Errorf("%s = %s, the least: problems = %+v, want none", info.Key, least, got)
			}
		}
		if info.Max != nil {
			checked++
			above, most := strconv.Itoa(*info.Max+1), strconv.Itoa(*info.Max)
			if got := problemsFor(setTo(t, info.Key, above), info.Key, rangeCodes...); len(got) != 1 {
				t.Errorf("%s = %s, above the most: problems = %+v, want one", info.Key, above, got)
			}
			if got := problemsFor(setTo(t, info.Key, most), info.Key, rangeCodes...); len(got) != 0 {
				t.Errorf("%s = %s, the most: problems = %+v, want none", info.Key, most, got)
			}
		}
		if len(info.Choices) > 0 {
			checked++
			for _, choice := range info.Choices {
				if got := problemsFor(setTo(t, info.Key, choice), info.Key, CodeInvalidChoice); len(got) != 0 {
					t.Errorf("%s = %q, a choice: problems = %+v, want none", info.Key, choice, got)
				}
			}
			other := info.Choices[0] + "-not-a-choice"
			if got := problemsFor(setTo(t, info.Key, other), info.Key, CodeInvalidChoice); len(got) != 1 {
				t.Errorf("%s = %q, not a choice: problems = %+v, want one", info.Key, other, got)
			}
		}
	}
	// 4 ports with two limits, 2 log numbers with one, the retention with
	// two, and 3 settings with choices.
	if checked != 15 {
		t.Errorf("the test checked %d limits, want 15: the description changed, so look at this test", checked)
	}
}

// A caller can change what Describe returns. The next call must not see it.
func TestDescribeReturnsItsOwnValues(t *testing.T) {
	first := Describe()
	for i := range first {
		if first[i].Min != nil {
			*first[i].Min = -999
		}
		if first[i].Max != nil {
			*first[i].Max = -999
		}
		for j := range first[i].Choices {
			first[i].Choices[j] = "changed"
		}
		first[i].Default = "changed"
	}
	for _, info := range Describe() {
		if info.Min != nil && *info.Min == -999 || info.Max != nil && *info.Max == -999 {
			t.Errorf("%s: a change to a limit shows in the next call", info.Key)
		}
		if slices.Contains(info.Choices, "changed") || info.Default == "changed" {
			t.Errorf("%s: a change to a choice or a default shows in the next call", info.Key)
		}
	}
	// Validate reads the same description and must not see the change.
	if problems := Default().Validate(); len(problems) != 0 {
		t.Errorf("the defaults have problems after the change: %+v", problems)
	}
}
