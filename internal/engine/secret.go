package engine

import (
	"cmp"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
)

// Mask is what is shown in place of a secret.
const Mask = "********"

// Secret is a text that must never be shown: an engine key. It prints as a
// mask with every fmt verb, in a log and in JSON. Only Reveal returns the
// text, so every place that handles the real key is easy to find.
//
// A secret is in one of three states. The zero secret is no secret. A
// secret with a text holds that text: NewSecret gives one for every text but
// the empty text and the mask. A masked secret stands for a secret whose
// text is not here: MaskSecrets gives one, and so does a secret that is read
// back from JSON. A masked secret prints as the mask and reveals nothing, so
// Reveal never returns the mask.
//
// Keep a Secret in an exported field. The fmt package cannot call the
// methods of a value that it reaches through an unexported field.
//
// Never embed a Secret in another struct. The outer struct gets the methods
// Format and MarshalText of the secret. It then prints and encodes as the
// mask alone, and its own fields do not show. Give the secret a named field.
type Secret struct {
	// A pointer, so that even a printer that ignores the methods shows an
	// address and not the text.
	text *string
	// masked is true for a masked secret. Its text is nil.
	masked bool
}

// NewSecret wraps a text that must not be shown. An empty text gives the
// zero secret. The mask gives a masked secret: the mask stands for a secret
// and is never one itself.
func NewSecret(text string) Secret {
	switch text {
	case "":
		return Secret{}
	case Mask:
		return Secret{masked: true}
	}
	return Secret{text: &text}
}

// Reveal returns the text. Pass the result on: do not print it, log it, or
// put it in an argument. The zero secret and a masked secret reveal the
// empty text.
func (s Secret) Reveal() string {
	if s.text == nil {
		return ""
	}
	return *s.text
}

// IsZero reports whether the secret is the zero secret: there is no secret.
// A masked secret is not zero.
func (s Secret) IsZero() bool { return s.text == nil && !s.masked }

// IsMasked reports whether the secret is masked: it stands for a secret
// whose text is not here. KeyFile, WriteFiles, CheckRequest and CheckPlan
// refuse a masked secret.
func (s Secret) IsMasked() bool { return s.masked }

// String returns the mask, or an empty string for the zero secret.
func (s Secret) String() string {
	if s.IsZero() {
		return ""
	}
	return Mask
}

// Format prints the mask for every verb. Without it, a verb that fmt does
// not pass to String would print the fields.
func (s Secret) Format(f fmt.State, _ rune) {
	fmt.Fprint(f, s.String())
}

// LogValue keeps the text out of a structured log.
func (s Secret) LogValue() slog.Value { return slog.StringValue(s.String()) }

// MarshalText keeps the text out of JSON and of every other encoding that
// uses text. A secret is stored by an explicit call to Reveal, never as a
// side effect of storing something else.
func (s Secret) MarshalText() ([]byte, error) { return []byte(s.String()), nil }

// UnmarshalText reads back what MarshalText wrote. The mask gives a masked
// secret, and the empty text gives the zero secret. A value that was saved
// with a secret in it therefore loads with a masked secret, which reveals
// nothing and says so (IsMasked).
//
// The text that was read replaces what the secret held. A value that is
// decoded over a value with a real secret loses that secret.
//
// Every other text is an error, so no key is ever read from JSON or from a
// config file as a side effect of reading something else. Code that reads a
// key calls NewSecret. The error does not repeat the text, because the text
// may be a key.
func (s *Secret) UnmarshalText(text []byte) error {
	switch string(text) {
	case "", Mask:
		*s = NewSecret(string(text))
		return nil
	}
	return errors.New("a secret is not read from a stored text: only the mask and the empty text read back")
}

// MaskSecrets returns a copy of the plan in which every secret of the plan
// is replaced by the mask: in the arguments, in the environment, and in the
// paths and the plain content of the files. A file with a secret content
// gets a masked secret in its place.
//
// The copy holds no secret, so it is the one to show and to store. It is a
// masked copy (LaunchPlan.IsMasked), for reading only: where a secret was a
// plain text, as the key in the environment is, the copy holds the mask as a
// plain text. WriteFiles and CheckPlan refuse the copy, and every copy of
// it, also when it has no files.
func MaskSecrets(p LaunchPlan) LaunchPlan {
	secrets := make([]string, 0, len(p.Secrets))
	for _, s := range p.Secrets {
		// The zero secret and a masked secret have no text to look for.
		if text := s.Reveal(); text != "" {
			secrets = append(secrets, text)
		}
	}
	// The longest first, so a secret that holds another one is masked whole.
	slices.SortStableFunc(secrets, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	mask := func(text string) string {
		for _, s := range secrets {
			text = strings.ReplaceAll(text, s, Mask)
		}
		return text
	}

	out := p
	out.masked = true
	out.Secrets = nil
	out.Executable = mask(p.Executable)
	out.Dir = mask(p.Dir)
	out.Args = mapStrings(p.Args, mask)
	out.Env = mapStrings(p.Env, mask)
	if p.Files != nil {
		out.Files = make([]PlanFile, len(p.Files))
		for i, f := range p.Files {
			out.Files[i] = PlanFile{Path: mask(f.Path), Content: mask(f.Content), Mode: f.Mode}
			if !f.Secret.IsZero() {
				out.Files[i].Secret = Secret{masked: true}
			}
		}
	}
	return out
}

func mapStrings(in []string, f func(string) string) []string {
	if in == nil {
		return nil
	}
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = f(s)
	}
	return out
}

// CommandLine returns the program and the arguments of the plan as one line
// for people, with every secret masked. An argument with a space is put in
// quotes. The line is for reading: it is not escaped for any shell.
func CommandLine(p LaunchPlan) string {
	masked := MaskSecrets(p)
	parts := make([]string, 0, len(masked.Args)+1)
	parts = append(parts, quoteArg(masked.Executable))
	for _, arg := range masked.Args {
		parts = append(parts, quoteArg(arg))
	}
	return strings.Join(parts, " ")
}

func quoteArg(arg string) string {
	if arg != "" && !strings.ContainsAny(arg, " \t\"") {
		return arg
	}
	return `"` + strings.ReplaceAll(arg, `"`, `\"`) + `"`
}
