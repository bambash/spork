package gateway

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/bambash/spork/internal/engine"
)

// engineErrorMessage is the message of an engine failure whose text of the
// engine is not plain. Such a text can hold a path or a part of a request, so
// the reply says what happened in Spork's words instead (D1516).
const engineErrorMessage = "The engine failed while it answered this request. Send the request again. " +
	"If the engine had stopped, the new request waits for the model to load again."

// withEngineCode returns the body of an engine failure with the code
// engine_error. The message is the text of the engine when it is plain, and
// engineErrorMessage otherwise. data itself comes back when it is no error
// object, when the error is no engine failure (see engineFailure), or when the
// error has a code already, so the engine's own code is never replaced. The
// whole body is written again when the code is added: its keys are written in
// sorted order, and its spacing changes. The values keep their meaning.
func withEngineCode(data []byte) []byte {
	var body map[string]json.RawMessage
	if json.Unmarshal(data, &body) != nil {
		return data
	}
	raw, ok := body["error"]
	if !ok {
		return data
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil || object == nil {
		return data
	}
	if _, has := object["code"]; has {
		return data
	}
	if !engineFailure(object) {
		return data
	}
	object["code"] = json.RawMessage(`"` + codeEngineError + `"`)
	message, _ := json.Marshal(engineMessage(object["message"]))
	object["message"] = message
	errorJSON, err := json.Marshal(object)
	if err != nil {
		return data
	}
	body["error"] = errorJSON
	out, err := json.Marshal(body)
	if err != nil {
		return data
	}
	return out
}

// engineFailure tells whether an error object is a failure of the engine. Its
// type must be server_error or api_error, the types that Basalt gives an
// engine failure. A refusal of the request can carry the same type after the
// stream has started, so a message that starts like a refusal is no failure.
func engineFailure(object map[string]json.RawMessage) bool {
	var kind string
	if json.Unmarshal(object["type"], &kind) != nil {
		return false
	}
	if kind != "server_error" && kind != "api_error" {
		return false
	}
	var message string
	if json.Unmarshal(object["message"], &message) == nil && engine.RefusesRequest(message) {
		return false
	}
	return true
}

// engineMessage returns the message of an engine error when it is plain text
// that engine.PlainReason keeps, and engineErrorMessage otherwise.
func engineMessage(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		if plain := engine.PlainReason(text); plain != "" {
			return plain
		}
	}
	return engineErrorMessage
}

// codeEngineReply adds the code to the JSON error of an engine whose status is
// 500 or more. A 503 with a Retry-After header is the engine that starts or
// pauses, not a failure, so it gets no code. A reply that gets no code passes
// unchanged, with its headers. A body that is too large, or that a read fails
// on, is given back as it was read, so the proxy copies the same bytes that
// the engine sent. It reports whether the reply got the code.
func codeEngineReply(res *http.Response) (failed bool) {
	if res.StatusCode < http.StatusInternalServerError ||
		(res.StatusCode == http.StatusServiceUnavailable && res.Header.Get("Retry-After") != "") ||
		!strings.HasPrefix(res.Header.Get("Content-Type"), "application/json") ||
		res.Header.Get("Content-Encoding") != "" {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxEngineError+1))
	if err != nil || len(data) > maxEngineError {
		res.Body = replayBody{Reader: io.MultiReader(bytes.NewReader(data), res.Body), Closer: res.Body}
		return false
	}
	_ = res.Body.Close()
	coded := withEngineCode(data)
	res.Body = io.NopCloser(bytes.NewReader(coded))
	if bytes.Equal(coded, data) {
		return false
	}
	res.ContentLength = int64(len(coded))
	res.Header.Set("Content-Length", strconv.Itoa(len(coded)))
	return true
}

// replayBody gives back the bytes that were read, then the rest of the body.
// Close closes the body that the bytes came from.
type replayBody struct {
	io.Reader
	io.Closer
}

// codeEngineEvents adds the code to each error event among the whole events
// of a stream. Every other event passes unchanged, and so does the event when
// its code is there already. The caller passes whole events only. It reports
// whether an event got the code.
func codeEngineEvents(events []byte) (out []byte, failed bool) {
	if !bytes.Contains(events, []byte(`"error"`)) {
		return events, false
	}
	lines := bytes.SplitAfter(events, []byte("\n"))
	changed := false
	for i, line := range lines {
		rest, ok := bytes.CutPrefix(line, []byte("data: "))
		if !ok || !isErrorEvent(rest) {
			continue
		}
		body := bytes.TrimRight(rest, "\r\n")
		coded := withEngineCode(body)
		if bytes.Equal(coded, body) {
			continue
		}
		lines[i] = slices.Concat([]byte("data: "), coded, rest[len(body):])
		changed = true
	}
	if !changed {
		return events, false
	}
	return bytes.Join(lines, nil), true
}

// isErrorEvent tells whether the data of an event is an error object. Each
// form starts the object the way the engines write it.
func isErrorEvent(data []byte) bool {
	for _, start := range []string{`{"error"`, `{"type":"error"`, `{"type": "error"`} {
		if bytes.HasPrefix(data, []byte(start)) {
			return true
		}
	}
	return false
}
