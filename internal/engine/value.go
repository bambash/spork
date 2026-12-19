package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
)

// Kind is the type of a Value.
type Kind string

// The kinds of a Value. A Value with an empty kind is unset.
const (
	KindBool   Kind = "bool"
	KindInt    Kind = "int"
	KindFloat  Kind = "float"
	KindString Kind = "string"
)

// maxWhole is the largest whole number that a float64 holds exactly.
const maxWhole = 1 << 53

// notScalar is the reason given for a value that is not a plain scalar.
const notScalar = "must be true or false, a number, or text; a list or a table is not allowed"

// Value is one option value: true or false, a whole number, a number with a
// fraction, or text. It cannot hold a list or a table, so one option can
// never become more than one argument. The zero Value is unset.
type Value struct {
	v any // bool, int64, float64 or string; nil when unset
}

// Bool returns a Value that holds b.
func Bool(b bool) Value { return Value{v: b} }

// Int returns a Value that holds i.
func Int(i int64) Value { return Value{v: i} }

// Float returns a Value that holds f. A number with no fraction is stored as
// a whole number, because JSON and TOML readers do not keep the difference.
// One number therefore has one form, whatever path it took.
func Float(f float64) Value {
	if f == math.Trunc(f) && math.Abs(f) <= maxWhole {
		return Value{v: int64(f)}
	}
	return Value{v: f}
}

// String returns a Value that holds s.
func String(s string) Value { return Value{v: s} }

// ValueOf converts a decoded JSON or TOML value. It refuses everything that
// is not a plain scalar: a list, a table, a date, or nothing at all.
func ValueOf(raw any) (Value, error) {
	v, ok := valueOf(raw)
	if !ok {
		return Value{}, NewError(CodeOptionValueInvalid, "", "an option value %s", notScalar)
	}
	return v, nil
}

func valueOf(raw any) (Value, bool) {
	switch x := raw.(type) {
	case Value:
		return x, !x.IsZero()
	case bool:
		return Bool(x), true
	case string:
		return String(x), true
	case int:
		return Int(int64(x)), true
	case int8:
		return Int(int64(x)), true
	case int16:
		return Int(int64(x)), true
	case int32:
		return Int(int64(x)), true
	case int64:
		return Int(x), true
	case uint8:
		return Int(int64(x)), true
	case uint16:
		return Int(int64(x)), true
	case uint32:
		return Int(int64(x)), true
	case uint:
		return fromUnsigned(uint64(x))
	case uint64:
		return fromUnsigned(x)
	case float32:
		return Float(float64(x)), true
	case float64:
		return Float(x), true
	case json.Number:
		if i, err := strconv.ParseInt(string(x), 10, 64); err == nil {
			return Int(i), true
		}
		f, err := strconv.ParseFloat(string(x), 64)
		if err != nil {
			return Value{}, false
		}
		return Float(f), true
	default:
		return Value{}, false
	}
}

func fromUnsigned(u uint64) (Value, bool) {
	if u > math.MaxInt64 {
		return Value{}, false
	}
	return Int(int64(u)), true
}

// Kind returns the type of the value, or an empty kind when it is unset.
func (v Value) Kind() Kind {
	switch v.v.(type) {
	case bool:
		return KindBool
	case int64:
		return KindInt
	case float64:
		return KindFloat
	case string:
		return KindString
	default:
		return ""
	}
}

// IsZero reports whether the value is unset.
func (v Value) IsZero() bool { return v.v == nil }

// AsBool returns the value when it is true or false.
func (v Value) AsBool() (b, ok bool) {
	b, ok = v.v.(bool)
	return b, ok
}

// AsInt returns the value when it is a whole number.
func (v Value) AsInt() (int64, bool) {
	i, ok := v.v.(int64)
	return i, ok
}

// AsFloat returns the value when it is a number, whole or not.
func (v Value) AsFloat() (float64, bool) {
	switch x := v.v.(type) {
	case int64:
		return float64(x), true
	case float64:
		return x, true
	default:
		return 0, false
	}
}

// AsString returns the value when it is text.
func (v Value) AsString() (string, bool) {
	s, ok := v.v.(string)
	return s, ok
}

// Any returns the value as a bool, an int64, a float64 or a string, and nil
// when it is unset.
func (v Value) Any() any { return v.v }

// String returns the text that an engine gets as the argument. A number
// never uses an exponent, because not every engine reads one.
func (v Value) String() string {
	switch x := v.v.(type) {
	case bool:
		return strconv.FormatBool(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case string:
		return x
	default:
		return ""
	}
}

// MarshalJSON writes the value as a JSON scalar, and null when it is unset.
func (v Value) MarshalJSON() ([]byte, error) {
	data, err := json.Marshal(v.v)
	if err != nil {
		return nil, fmt.Errorf("write an option value: %w", err)
	}
	return data, nil
}

// UnmarshalJSON reads a JSON scalar. It refuses a list and an object. A null
// leaves the value as it is.
func (v *Value) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var raw any
	if err := dec.Decode(&raw); err != nil {
		return fmt.Errorf("read an option value: %w", err)
	}
	if raw == nil {
		return nil
	}
	val, err := ValueOf(raw)
	if err != nil {
		return err
	}
	*v = val
	return nil
}

// Options are the option values of a recipe, by option name.
type Options map[string]Value

// OptionsFrom converts decoded JSON or TOML data to options. It refuses a
// nested value and reports every one it finds.
func OptionsFrom(raw map[string]any) (Options, error) {
	out := make(Options, len(raw))
	var found problems
	for _, key := range slices.Sorted(maps.Keys(raw)) {
		v, ok := valueOf(raw[key])
		if !ok {
			found.add(CodeOptionValueInvalid, NewError(CodeOptionValueInvalid, key, "option %q %s", key, notScalar))
			continue
		}
		out[key] = v
	}
	if err := found.err(); err != nil {
		return nil, err
	}
	return out, nil
}

// Keys returns the option names in order.
func (o Options) Keys() []string {
	return slices.Sorted(maps.Keys(o))
}

// Clone returns a copy that shares nothing with o. The copy of nil options
// is an empty map, so the caller can add to it.
func (o Options) Clone() Options {
	out := make(Options, len(o))
	maps.Copy(out, o)
	return out
}
