package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"unicode/utf16"
)

// writeJSON prints v as indented JSON with a final newline. Output that
// scripts read uses this form and never the human one.
func writeJSON(w io.Writer, v any) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return err
	}
	_, err := w.Write(escapeJSON(buf.Bytes()))
	return err
}

// escapeJSON writes each character that can hide or reorder text on a screen
// as a JSON escape. In encoded JSON such a character stands only inside a
// string, so the value that a script reads stays the same.
func escapeJSON(data []byte) []byte {
	// The bound keeps the line feeds of the layout, which are below 0x7f.
	raw := func(r rune) bool { return r >= 0x7f && unsafeRune(r) }
	if !bytes.ContainsFunc(data, raw) {
		return data
	}
	var out bytes.Buffer
	for _, r := range string(data) {
		switch {
		case !raw(r):
			out.WriteRune(r)
		case r > 0xffff:
			hi, lo := utf16.EncodeRune(r)
			fmt.Fprintf(&out, `\u%04x\u%04x`, hi, lo)
		default:
			fmt.Fprintf(&out, `\u%04x`, r)
		}
	}
	return out.Bytes()
}
