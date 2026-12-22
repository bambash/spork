package chats

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
)

// header is the part of a conversation file that the index reads. The
// messages are not in it, so the start reads no message.
type header struct {
	Version   int       `json:"version"`
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Model     string    `json:"model"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Revision  int       `json:"revision"`
}

// fileForm is the content of a conversation file. The keys are in this
// order: the header, then the messages.
type fileForm struct {
	header
	Messages []apitypes.ConversationMessage `json:"messages"`
}

// reasonError is the error of a file that Spork does not read. Its text is a
// fixed reason. It never holds the text of the file, because a JSON error can
// quote it.
type reasonError string

// Error returns the reason, in a fixed form.
func (r reasonError) Error() string { return "the conversation file " + string(r) }

// readFile reads the file of the conversation id. With withMessages false it
// decodes the header only. It returns fs.ErrNotExist when the file is not
// there, and a reasonError when the file does not pass: too large, not JSON,
// another version, another ID, or a revision below 1.
func readFile(path, id string, withMessages bool) (fileForm, error) {
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fileForm{}, fs.ErrNotExist
		}
		return fileForm{}, reasonError("cannot be opened")
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxFileBytes+1))
	if err != nil {
		return fileForm{}, reasonError("cannot be read")
	}
	if len(data) > maxFileBytes {
		return fileForm{}, reasonError("is too large")
	}
	var f fileForm
	if withMessages {
		err = json.Unmarshal(data, &f)
	} else {
		err = json.Unmarshal(data, &f.header)
	}
	if err != nil {
		return fileForm{}, reasonError("is not JSON")
	}
	switch {
	case f.Version != fileVersion:
		return fileForm{}, reasonError("has another version")
	case f.ID != id:
		return fileForm{}, reasonError("has another ID")
	case f.Revision < 1:
		return fileForm{}, reasonError("has no revision of 1 or more")
	}
	return f, nil
}
