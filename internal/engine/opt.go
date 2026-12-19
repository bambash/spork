package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// Opt holds a value that may be unknown. The zero Opt is unknown, so a field
// that nobody set never reads as a real zero.
//
// In JSON a known value is the value itself and an unknown value is null.
// Tag the field with omitzero to leave an unknown value out.
type Opt[T any] struct {
	v  T
	ok bool
}

// Known returns an Opt that holds v.
func Known[T any](v T) Opt[T] { return Opt[T]{v: v, ok: true} }

// Get returns the value, and false when it is unknown.
func (o Opt[T]) Get() (T, bool) { return o.v, o.ok }

// IsKnown reports whether the value is known.
func (o Opt[T]) IsKnown() bool { return o.ok }

// Or returns the value, or fallback when it is unknown.
func (o Opt[T]) Or(fallback T) T {
	if o.ok {
		return o.v
	}
	return fallback
}

// String returns the value as text, or "unknown".
func (o Opt[T]) String() string {
	if !o.ok {
		return "unknown"
	}
	return fmt.Sprint(o.v)
}

// MarshalJSON writes the value, or null when it is unknown.
func (o Opt[T]) MarshalJSON() ([]byte, error) {
	if !o.ok {
		return []byte("null"), nil
	}
	data, err := json.Marshal(o.v)
	if err != nil {
		return nil, fmt.Errorf("write an optional value: %w", err)
	}
	return data, nil
}

// UnmarshalJSON reads a value. A null makes it unknown.
func (o *Opt[T]) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		*o = Opt[T]{}
		return nil
	}
	var v T
	if err := json.Unmarshal(data, &v); err != nil {
		return fmt.Errorf("read an optional value: %w", err)
	}
	*o = Known(v)
	return nil
}
