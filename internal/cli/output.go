package cli

import (
	"encoding/json"
	"io"
)

// writeJSON prints v as indented JSON with a final newline. Output that
// scripts read uses this form and never the human one.
func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}
