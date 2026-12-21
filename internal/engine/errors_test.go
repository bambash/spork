package engine

import (
	"errors"
	"fmt"
	"testing"
)

func TestErrorCarriesCodeAndKey(t *testing.T) {
	err := NewError(CodeOptionManaged, "port", "option %q is set by Spork", "port")
	if err.Error() != `option "port" is set by Spork` {
		t.Errorf("message = %q", err.Error())
	}
	wrapped := fmt.Errorf("plan the start: %w", err)
	if CodeOf(wrapped) != CodeOptionManaged {
		t.Errorf("CodeOf through a wrap = %q, want %q", CodeOf(wrapped), CodeOptionManaged)
	}
	if !HasCode(wrapped, CodeOptionManaged) || HasCode(wrapped, CodeOptionRefused) {
		t.Error("HasCode gave the wrong answer through a wrap")
	}
	all := Errors(wrapped)
	if len(all) != 1 || all[0].Key != "port" {
		t.Errorf("Errors = %v, want the one error for port", all)
	}
}

func TestErrorsOfPlainErrors(t *testing.T) {
	if Errors(nil) != nil || CodeOf(nil) != "" || HasCode(nil, CodeOptionManaged) {
		t.Error("a nil error holds no code")
	}
	plain := errors.New("disk is full")
	if Errors(plain) != nil || CodeOf(plain) != "" {
		t.Error("an error without a code holds no code")
	}
}

func TestProblemsCollectsEveryError(t *testing.T) {
	var found problems
	if found.err() != nil {
		t.Fatal("no problem must give a nil error")
	}

	found.add(CodeRequestInvalid, nil)
	if found.err() != nil {
		t.Fatal("adding nil must change nothing")
	}

	first := NewError(CodeOptionManaged, "host", "first")
	found.add(CodeRequestInvalid, first)
	var one *Error
	if err := found.err(); !errors.As(err, &one) || one != first {
		t.Fatalf("one problem must come back as itself, got %v", err)
	}

	// A list inside a wrap is flattened, and a plain error gets the fallback
	// code.
	var inner problems
	inner.add(CodeRequestInvalid, NewError(CodeOptionRefused, "config", "second"))
	inner.add(CodeRequestInvalid, NewError(CodeOptionUnknown, "nope", "third"))
	found.add(CodeRequestInvalid, fmt.Errorf("check the options: %w", inner.err()))
	found.add(CodeEnvInvalid, errors.New("fourth"))

	err := found.err()
	all := Errors(err)
	if len(all) != 4 {
		t.Fatalf("got %d errors, want 4: %v", len(all), err)
	}
	wantCodes := []Code{CodeOptionManaged, CodeOptionRefused, CodeOptionUnknown, CodeEnvInvalid}
	for i, want := range wantCodes {
		if all[i].Code != want {
			t.Errorf("error %d has the code %q, want %q", i, all[i].Code, want)
		}
	}
	if err.Error() != "first; second; third; fourth" {
		t.Errorf("message = %q", err.Error())
	}
	if CodeOf(err) != CodeOptionManaged {
		t.Errorf("CodeOf a list = %q, want the first code", CodeOf(err))
	}
	if !HasCode(err, CodeEnvInvalid) {
		t.Error("HasCode must find a code anywhere in the list")
	}
	if !errors.Is(err, first) {
		t.Error("errors.Is must reach an error of the list")
	}
}

func TestJSONAndPathCodesAreStable(t *testing.T) {
	want := map[Code]string{
		CodeOptionJSONInvalid:    "option_json_invalid",
		CodeOptionJSONTooLarge:   "option_json_too_large",
		CodeOptionJSONKeyRefused: "option_json_key_refused",
		CodeOptionPathRefused:    "option_path_refused",
	}
	for code, text := range want {
		if string(code) != text {
			t.Errorf("code %q has the text %q, want %q", code, string(code), text)
		}
	}
}
