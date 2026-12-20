package config

import "slices"

// The values of KeyInfo.Type.
const (
	TypeBool   = "bool"
	TypeInt    = "int"
	TypeString = "string"
)

// KeyInfo describes one setting. It holds what a settings page needs to show
// the setting and to check a value before it sends the value.
type KeyInfo struct {
	// Key is the dotted key of the setting, such as gateway.port.
	Key string
	// Type is the type of one value: TypeBool, TypeInt or TypeString.
	Type string
	// List says that the setting holds a list of values of Type. Get and Set
	// write a list as one entry on each line.
	List bool
	// Default is the default value, as Get gives it.
	Default string
	// Choices are the only values that the setting takes. For a list, each
	// entry is one of them, and no entry repeats. It is empty for a setting
	// that is not limited to a fixed list.
	Choices []string
	// Min is the least that a number takes. It is nil for a number without
	// such a limit and for a setting that is not a number.
	Min *int
	// Max is the most that a number takes. It is nil for a number without
	// such a limit and for a setting that is not a number.
	Max *int
}

// Describe returns the description of every setting, in the order of Keys.
//
// Validate enforces every choice and every limit of the description. It also
// has rules that a description of one setting cannot hold: the rules that
// compare two settings, the rules for addresses and folders, and the one
// port that a listener cannot take. A value that fits the description can
// still fail one of those.
func Describe() []KeyInfo {
	all := describeAll()
	infos := make([]KeyInfo, len(all))
	for i, d := range all {
		infos[i] = d.KeyInfo
	}
	return infos
}

// limits is the part of a description that the Config struct cannot show:
// the fixed choices of a string, and the least and the most of a number.
type limits struct {
	choices        []string
	hasMin, hasMax bool
	min, max       int
	// port says that the number is a TCP port. Validate reports a port that
	// is out of range with its own code.
	port bool
}

func oneOf(choices ...string) limits { return limits{choices: choices} }

func atLeast(least int) limits { return limits{hasMin: true, min: least} }

func between(least, most int) limits {
	return limits{hasMin: true, min: least, hasMax: true, max: most}
}

// maxRetentionDays is the longest history retention, one hundred years. A
// longer time does not fit in a time.Duration, and code that subtracts it
// from the clock would get a date in the future and drop the whole history.
const maxRetentionDays = 36500

// limitsByKey returns the limits of every setting that has any. It is the
// one place that states them: Describe reports them and Validate enforces
// them, so the two cannot disagree.
func limitsByKey() map[string]limits {
	port := between(1, 65535)
	port.port = true
	return map[string]limits{
		"control.port":              port,
		"gateway.port":              port,
		"engines.port_min":          port,
		"engines.port_max":          port,
		"power.lid_policy":          oneOf(LidWarn, LidUnload, LidIgnore),
		"ui.theme":                  oneOf(ThemeSystem, ThemeLinen, ThemeCastIron),
		"gateway.on_demand_engines": oneOf(OnDemandEngineChoices()...),
		"logs.max_size_mb":          atLeast(1),
		"logs.max_files":            atLeast(1),
		"history.retention_days":    between(1, maxRetentionDays),
	}
}

// described is the description of one setting with what only Validate needs.
type described struct {
	KeyInfo
	port bool
}

// describeAll walks the settings, as Keys, Get and Set do, and joins each
// setting with its limits. Every call returns its own slices and numbers, so
// a caller can change the result.
func describeAll() []described {
	def := Default()
	table := limitsByKey()
	all := settings(&def)
	out := make([]described, len(all))
	for i, s := range all {
		l := table[s.key]
		info := KeyInfo{
			Key:     s.key,
			Type:    s.typeName(),
			List:    s.isList(),
			Default: s.text(),
			Choices: slices.Clone(l.choices),
		}
		if l.hasMin {
			least := l.min
			info.Min = &least
		}
		if l.hasMax {
			most := l.max
			info.Max = &most
		}
		out[i] = described{KeyInfo: info, port: l.port}
	}
	return out
}

// holds reports whether a number is within the limits of the description.
func (d described) holds(value int) bool {
	return (d.Min == nil || value >= *d.Min) && (d.Max == nil || value <= *d.Max)
}

// outOfRange is the problem of a number that the limits do not hold.
func (d described) outOfRange(value int) Problem {
	switch {
	case d.port:
		return problemf(CodePortOutOfRange, d.Key, "%s is %d. A port is a number from %d to %d.", d.Key, value, *d.Min, *d.Max)
	case d.Min != nil && d.Max != nil:
		return problemf(CodeOutOfRange, d.Key, "%s is %d. Use a number from %d to %d.", d.Key, value, *d.Min, *d.Max)
	case d.Min != nil:
		return problemf(CodeOutOfRange, d.Key, "%s is %d. Use %d or more.", d.Key, value, *d.Min)
	default:
		return problemf(CodeOutOfRange, d.Key, "%s is %d. Use %d or less.", d.Key, value, *d.Max)
	}
}
