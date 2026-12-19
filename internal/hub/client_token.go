package hub

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// The places of the token, as the Hub tools define them.
const (
	tokenEnv       = "HF_TOKEN"
	legacyTokenEnv = "HUGGING_FACE_HUB_TOKEN"
	tokenPathEnv   = "HF_TOKEN_PATH"
	hubHomeEnv     = "HF_HOME"
	cacheHomeEnv   = "XDG_CACHE_HOME"

	// maxTokenFileBytes is the largest token file that is read.
	maxTokenFileBytes = 4 << 10
)

// TokenPlaces is the view of the system that ReadToken takes. Tests give
// their own.
type TokenPlaces struct {
	// Getenv returns the value of an environment variable, or "".
	Getenv func(name string) string
	// UserHomeDir returns the home folder of the user.
	UserHomeDir func() (string, error)
	// ReadFile returns the content of a regular file of at most limit
	// bytes, or an error.
	ReadFile func(path string, limit int64) ([]byte, error)
}

// SystemToken returns the token of the Hub from the standard places on this
// system, or "" when there is none. It reads at each call, so a token that
// the user saves while Spork runs counts at the next request.
func SystemToken() string {
	return ReadToken(TokenPlaces{Getenv: os.Getenv, UserHomeDir: os.UserHomeDir, ReadFile: readSmallFile})
}

// ReadToken returns the token from the places, in the order of the Hub
// tools: HF_TOKEN, then HUGGING_FACE_HUB_TOKEN, then the token file. The
// token file is HF_TOKEN_PATH, else HF_HOME/token, else
// XDG_CACHE_HOME/huggingface/token, else .cache/huggingface/token in the
// home folder. A value that is not a valid token counts as none. It returns
// "" when no place holds a token, and never reports why.
func ReadToken(p TokenPlaces) string {
	for _, name := range []string{tokenEnv, legacyTokenEnv} {
		if token := strings.TrimSpace(p.Getenv(name)); validToken(token) {
			return token
		}
	}
	path := tokenPath(p)
	if path == "" {
		return ""
	}
	data, err := p.ReadFile(path, maxTokenFileBytes)
	if err != nil {
		return ""
	}
	if token := strings.TrimSpace(string(data)); validToken(token) {
		return token
	}
	return ""
}

// tokenPath returns the path of the token file, or "" when there is no
// home folder.
func tokenPath(p TokenPlaces) string {
	if path := p.Getenv(tokenPathEnv); path != "" {
		return path
	}
	if home := p.Getenv(hubHomeEnv); home != "" {
		return filepath.Join(home, "token")
	}
	if cache := p.Getenv(cacheHomeEnv); cache != "" {
		return filepath.Join(cache, "huggingface", "token")
	}
	home, err := p.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".cache", "huggingface", "token")
}

// readSmallFile returns the content of a regular file of at most limit
// bytes. It refuses anything else, so a pipe in the place of the token file
// cannot hold the request up.
func readSmallFile(path string, limit int64) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("the token file is not a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("the token file is larger than a token")
	}
	return data, nil
}
