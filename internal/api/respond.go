package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"reflect"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/bambash/spork/internal/api/apitypes"
)

// maxPathValue is the longest path value that PathValue accepts, in bytes.
const maxPathValue = 512

// WriteJSON writes v as the JSON body of an answer with the given status.
// It is the one way in which a route writes JSON.
//
// The answer is never stored by a browser or a proxy. When v cannot be
// written as JSON, the answer is a 500 in the error shape, and the request
// log holds the reason.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		noteError(w, fmt.Errorf("encode the answer as JSON: %w", err))
		status = http.StatusInternalServerError
		body = internalErrorBody()
		if t := trackerOf(w); t != nil {
			t.code = apitypes.CodeInternalError
		}
	}
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = w.Write(append(body, '\n'))
}

// internalErrorBody is the body of the 500 answer for an answer that could
// not be encoded. It is made of strings only, so it always encodes.
func internalErrorBody() []byte {
	body, _ := json.Marshal(errorBody(apitypes.CodeInternalError,
		"Spork could not write the answer to this request. The daemon log has the details.", nil))
	return body
}

// errorBody builds the body of an error answer. The detail is an object on
// the wire also when it holds nothing, so every error has the same shape.
func errorBody(code, message string, detail map[string]any) apitypes.ErrorBody {
	if detail == nil {
		detail = map[string]any{}
	}
	return apitypes.ErrorBody{Error: apitypes.ErrorInfo{Code: code, Message: message, Detail: detail}}
}

// WriteError writes an error answer in the one error shape of the API. The
// code is stable and for programs: use a Code constant of apitypes, or a
// code that the service defines beside its wire types. The message is for
// people: it says what happened and what to do next.
//
// Never put a secret, a prompt or a part of a request body in the message.
func WriteError(w http.ResponseWriter, status int, code, message string) {
	WriteErrorDetail(w, status, code, message, nil)
}

// WriteErrorDetail is WriteError with values that belong to the code, such
// as the name of the field that is wrong. The workbench reads them from the
// detail of the error. A nil detail is an empty object on the wire.
func WriteErrorDetail(w http.ResponseWriter, status int, code, message string, detail map[string]any) {
	if t := trackerOf(w); t != nil {
		t.code = code
	}
	WriteJSON(w, status, errorBody(code, message, detail))
}

// writeTooLarge answers a request whose body is over the limit.
func writeTooLarge(w http.ResponseWriter) {
	WriteErrorDetail(w, http.StatusRequestEntityTooLarge, apitypes.CodeBodyTooLarge,
		"The body of the request is larger than the admin API reads. The limit is 1 MiB.",
		map[string]any{"limit_bytes": maxBodyBytes})
}

// writeTooSlow answers a body that did not arrive before the read deadline.
// The connection closes, because the rest of the body never came.
func writeTooSlow(w http.ResponseWriter) {
	w.Header().Set("Connection", "close")
	WriteError(w, http.StatusRequestTimeout, apitypes.CodeRequestTimeout,
		"The body of the request arrived too slowly, so Spork stopped reading it. Send the request again.")
}

// DecodeJSON reads the body of the request into v, which is a pointer as for
// json.Unmarshal. It returns true when v holds the body.
//
// When the body is not acceptable, DecodeJSON writes the error answer itself
// and returns false. The handler then returns at once:
//
//	var in apitypes.Something
//	if !DecodeJSON(w, r, &in) {
//		return
//	}
//
// The limits: the body is one JSON value of one mebibyte at most (413 with
// the code body_too_large). A body that does not arrive before the read
// deadline gets 408 with the code request_timeout, also when a whole JSON
// value came before the stop. A field that v does not have is refused, and so
// are a value of the wrong type, an empty body and text after the value
// (400 with the code invalid_json; the detail names the field when one field
// is at fault).
func DecodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	return decodeJSON(w, r, v, bodyIsNeeded)
}

// The two answers to the question whether a route works without a body.
const (
	bodyIsNeeded     = false
	bodyCanBeLeftOut = true
)

// decodeJSON is DecodeJSON for a route that says whether its body can be
// left out. A request without a body then leaves v as it is.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any, optional bool) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if optional && errors.Is(err, io.EOF) {
		return true
	}
	if err == nil {
		// The decoder stops after the first value. Anything but white space
		// after it is a mistake of the caller.
		if _, err = dec.Token(); errors.Is(err, io.EOF) {
			return true
		}
		if !isTooLarge(err) && !isTooSlow(err) {
			writeInvalidJSON(w, "The body has text after its JSON value. Send one JSON value and nothing else.", nil)
			return false
		}
	}

	var wrongType *json.UnmarshalTypeError
	var syntax *json.SyntaxError
	switch {
	case isTooLarge(err):
		writeTooLarge(w)
	case isTooSlow(err):
		writeTooSlow(w)
	case errors.Is(err, io.EOF):
		writeInvalidJSON(w, "The body is empty. Send a JSON value.", nil)
	case errors.As(err, &wrongType) && wrongType.Field != "":
		writeInvalidJSON(w,
			fmt.Sprintf("The field %s must be %s, and the body has %s.",
				strconv.Quote(wrongType.Field), wanted(wrongType.Type), jsonKind(wrongType.Value)),
			map[string]any{"field": wrongType.Field})
	case errors.As(err, &wrongType):
		writeInvalidJSON(w,
			fmt.Sprintf("The body must be %s, and it is %s.", wanted(wrongType.Type), jsonKind(wrongType.Value)), nil)
	case errors.As(err, &syntax), errors.Is(err, io.ErrUnexpectedEOF):
		writeInvalidJSON(w, "The body is not valid JSON.", nil)
	default:
		if field, ok := unknownField(err); ok {
			writeInvalidJSON(w,
				fmt.Sprintf("The body has the field %s, which this route does not know.", strconv.Quote(field)),
				map[string]any{"field": field})
			return false
		}
		// The text of other errors can quote the body, so the caller gets
		// none of it.
		writeInvalidJSON(w, "The body is not the JSON that this route takes.", nil)
	}
	return false
}

func writeInvalidJSON(w http.ResponseWriter, message string, detail map[string]any) {
	WriteErrorDetail(w, http.StatusBadRequest, apitypes.CodeInvalidJSON, message, detail)
}

// isTooLarge reports whether a read stopped at the limit of the body.
func isTooLarge(err error) bool {
	var tooLarge *http.MaxBytesError
	return errors.As(err, &tooLarge)
}

// isTooSlow reports whether a read stopped at the read deadline of the body.
func isTooSlow(err error) bool {
	return errors.Is(err, os.ErrDeadlineExceeded)
}

// unknownField returns the name of the field that the decoder refused
// because the target does not have it. Package json has no error type for
// that, only this text.
func unknownField(err error) (string, bool) {
	quoted, ok := strings.CutPrefix(err.Error(), "json: unknown field ")
	if !ok {
		return "", false
	}
	name, unquoteErr := strconv.Unquote(quoted)
	return name, unquoteErr == nil
}

// wanted names the JSON value that a Go type takes, for a message.
func wanted(t reflect.Type) string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Bool:
		return "true or false"
	case reflect.String:
		return "a string"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "a whole number"
	case reflect.Float32, reflect.Float64:
		return "a number"
	case reflect.Slice, reflect.Array:
		return "a list"
	case reflect.Map, reflect.Struct:
		return "an object"
	default:
		return "a value of another type"
	}
}

// jsonKind names the JSON value that the body has, from the word that
// package json uses for it. The word never holds a part of the body.
func jsonKind(value string) string {
	switch {
	case value == "string":
		return "a string"
	case value == "bool":
		return "true or false"
	case value == "array":
		return "a list"
	case value == "object":
		return "an object"
	case value == "number":
		return "a number"
	case strings.HasPrefix(value, "number "):
		// Package json adds the number itself. It stays out of the message.
		return "a number that does not fit"
	default:
		return "another value"
	}
}

// PathValue returns the value of the wildcard with the given name in the
// pattern of the route, such as "id" for "GET /api/v1/models/{id}". It
// returns true when the value is safe to use as a name.
//
// A path value is text that the caller chose. PathValue refuses a value that
// is empty, is longer than 512 bytes, is not valid UTF-8, or holds a control
// character or a backslash. It also refuses "." and ".." as the value or as
// one of its parts between slashes. It then writes a 400 answer with the
// code invalid_request and returns false, and the handler returns at once.
//
// A value that passes is still not a file path. Look the name up; do not
// join it to a folder.
func PathValue(w http.ResponseWriter, r *http.Request, name string) (string, bool) {
	value := r.PathValue(name)
	if !safePathValue(value) {
		WriteErrorDetail(w, http.StatusBadRequest, apitypes.CodeInvalidRequest,
			"The address of this request has a part that is not a valid name.",
			map[string]any{"part": name})
		return "", false
	}
	return value, true
}

func safePathValue(value string) bool {
	if value == "" || len(value) > maxPathValue || !utf8.ValidString(value) {
		return false
	}
	if strings.ContainsFunc(value, func(r rune) bool { return r == '\\' || unicode.IsControl(r) }) {
		return false
	}
	for part := range strings.SplitSeq(value, "/") {
		if part == "." || part == ".." {
			return false
		}
	}
	return true
}
