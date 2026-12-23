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

// withEngineCode returns the error object of an engine with the code
// engine_error. The message is the text of the engine when it is plain, and
// engineErrorMessage otherwise. data itself comes back when it is no error
// object, or when the error has a code already, so the engine's own code is
// never replaced. The other values keep their meaning; the keys are written
// in sorted order.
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
// 500 or more. Every other reply passes unchanged. A body that is too large,
// or that a read fails on, is given back as it was read, so the proxy copies
// the same bytes that the engine sent.
func codeEngineReply(res *http.Response) {
	if res.StatusCode < http.StatusInternalServerError ||
		!strings.HasPrefix(res.Header.Get("Content-Type"), "application/json") ||
		res.Header.Get("Content-Encoding") != "" {
		return
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxEngineError+1))
	if err != nil || len(data) > maxEngineError {
		res.Body = replayBody{Reader: io.MultiReader(bytes.NewReader(data), res.Body), Closer: res.Body}
		return
	}
	_ = res.Body.Close()
	coded := withEngineCode(data)
	res.Body = io.NopCloser(bytes.NewReader(coded))
	res.ContentLength = int64(len(coded))
	res.Header.Set("Content-Length", strconv.Itoa(len(coded)))
}

// replayBody gives back the bytes that were read, then the rest of the body.
// Close closes the body that the bytes came from.
type replayBody struct {
	io.Reader
	io.Closer
}

// codeEngineEvents adds the code to each error event among the whole events
// of a stream. Every other event passes unchanged, and so does the event when
// its code is there already. The caller passes whole events only.
func codeEngineEvents(events []byte) []byte {
	if !bytes.Contains(events, []byte(`"error"`)) {
		return events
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
		return events
	}
	return bytes.Join(lines, nil)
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
