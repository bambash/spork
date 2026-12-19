package basaltpack

import (
	"bytes"
	"encoding/json"
	"math"
	"strconv"
)

// Limits on what a Values holds.
const (
	maxValues      = 1024 // values in one Values
	maxKeyBytes    = 256  // one key
	maxValueBytes  = 256  // one string value
	maxNumberBytes = 64   // the text of one number
)

// Values holds small scalar values by key. A value is a string, a bool, an
// int64, a uint64 or a float64. A whole number is an int64, or a uint64 when
// it is too large for an int64. Any other number is a float64.
//
// A Values holds at most 1024 values, with keys and strings of at most 256
// bytes and numbers of at most 64 bytes of text. A value above a limit is
// left out, and so is a number that no float64 holds. A null, a list and an
// object are no values.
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

// decodeScalar decodes the text of a JSON value when it is a small scalar. ok
// is false for a null, a list, an object, and a string or a number above the
// limits.
func decodeScalar(raw []byte) (value any, ok bool) {
	if len(raw) == 0 {
		return nil, false
	}
	switch raw[0] {
	case '"':
		return decodeText(raw, maxValueBytes)
	case 't':
		return true, true
	case 'f':
		return false, true
	case 'n', '{', '[':
		return nil, false
	}
	return decodeNumber(raw)
}

// decodeText decodes the text of a JSON string. ok is false for another
// value and for a string of more than limit bytes.
func decodeText(raw []byte, limit int) (string, bool) {
	// An escape takes at most six bytes of text for one byte of the string.
	if len(raw) < 2 || raw[0] != '"' || len(raw)-2 > 6*limit {
		return "", false
	}
	var s string
	if json.Unmarshal(raw, &s) != nil || len(s) > limit {
		return "", false
	}
	return s, true
}

// decodeNumber decodes the text of a JSON number. ok is false for a number
// that a float64 cannot hold, and for a text above the limit.
func decodeNumber(raw []byte) (any, bool) {
	if len(raw) > maxNumberBytes {
		return nil, false
	}
	text := string(raw)
	if !bytes.ContainsAny(raw, ".eE") {
		if n, err := strconv.ParseInt(text, 10, 64); err == nil {
			return n, true
		}
		if n, err := strconv.ParseUint(text, 10, 64); err == nil {
			return n, true
		}
	}
	f, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsInf(f, 0) {
		return nil, false
	}
	return f, true
}
