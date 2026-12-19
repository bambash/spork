package checkpoint

import (
	"bytes"
	"math"
	"strconv"
)

// Limits on what a Values holds.
const (
	maxValues         = 1024         // values in one Values, with the elements of its lists
	maxValueKeyBytes  = 256          // one key
	maxValueTextBytes = maxTextBytes // one string value
	maxValueListLen   = 256          // the elements of one list
)

// Values holds small values by key. A value is a string, a bool, an int64, a
// uint64, a float64, or a list of such values as a []any. A whole number is
// an int64, or a uint64 when it is too large for an int64. Any other number
// is a float64.
//
// A Values holds at most 1024 values: each element of a list counts as one
// value, and a list without elements counts as one. A key and a string have
// at most 256 bytes, a number has at most 64 bytes of text, and a list has
// at most 256 elements. A value above a limit is left out, and so is a
// number that no float64 holds. A list with such an element is left out as a
// whole.
//
// A null and an object are no values. A list that holds a null, an object or
// a list is no value either.
type Values map[string]any

// Text returns the value of key when it is a string.
func (v Values) Text(key string) (string, bool) {
	s, ok := v[key].(string)
	return s, ok
}

// Bool returns the value of key when it is a bool.
func (v Values) Bool(key string) (value, ok bool) {
	value, ok = v[key].(bool)
	return value, ok
}

// Int returns the value of key when it is a whole number that fits in an
// int64. A writer can give a whole number in float form, such as 40.0, so a
// float64 without a fraction counts up to 2^53.
func (v Values) Int(key string) (int64, bool) {
	switch n := v[key].(type) {
	case int64:
		return n, true
	case float64:
		if n == math.Trunc(n) && math.Abs(n) <= 1<<53 {
			return int64(n), true
		}
	}
	return 0, false
}

// Float returns the value of key when it is a number.
func (v Values) Float(key string) (float64, bool) {
	switch n := v[key].(type) {
	case int64:
		return float64(n), true
	case uint64:
		return float64(n), true
	case float64:
		return n, true
	}
	return 0, false
}

// List returns the value of key when it is a list. An element of the list is
// a string, a bool, an int64, a uint64 or a float64.
func (v Values) List(key string) ([]any, bool) {
	list, ok := v[key].([]any)
	return list, ok
}

// places returns how many of the values of a Values the value v takes: one
// for each element of a list, and one for any other value. A list without
// elements takes one, so the number of keys has a limit too.
func places(v any) int {
	if list, ok := v.([]any); ok {
		return max(1, len(list))
	}
	return 1
}

// decodeNumber decodes the text of a JSON number. ok is false for a number
// that a float64 cannot hold.
func decodeNumber(text []byte) (value any, ok bool) {
	if !bytes.ContainsAny(text, ".eE") {
		if n, err := strconv.ParseInt(string(text), 10, 64); err == nil {
			return n, true
		}
		if n, err := strconv.ParseUint(string(text), 10, 64); err == nil {
			return n, true
		}
	}
	f, err := strconv.ParseFloat(string(text), 64)
	if err != nil || math.IsInf(f, 0) {
		return nil, false
	}
	return f, true
}

// node holds the values of one object of config.json while the reader walks
// the file, and the nodes of the objects inside it. The tree lets the reader
// drop an object in one step when its key comes a second time: the last one
// counts, as it does for the loaders that read the file.
type node struct {
	values   map[string]any
	children map[string]*node
	// count is the number of places that the values of this node and below
	// take: see places.
	count int
	// signs is the number of values of this node that are signs of a vision
	// part.
	signs int
}

// visionSign stands in a node for a sign of a vision part whose value the
// values do not hold. It is not a value of the checkpoint.
type visionSign struct{}

// flatten adds the values of n and of the nodes below it to out. The key of
// a value of an inner object has the keys of the objects before it, with a
// dot after each.
func (n *node) flatten(prefix string, out Values) {
	for key, value := range n.values {
		if _, sign := value.(visionSign); !sign {
			out[prefix+key] = value
		}
	}
	for key, child := range n.children {
		child.flatten(prefix+key+".", out)
	}
}
