package gateway

import (
	"net/http"
	"strconv"
	"strings"
)

// The limits of the request head on the public listener. The server answers
// a head larger than maxHeaderBytes with 431 itself; checkHeaders answers a
// head with more than maxHeaders lines.
const (
	maxHeaderBytes = 64 << 10
	maxHeaders     = 100
)

var (
	refusedKey = problem{http.StatusUnauthorized, codeInvalidKey,
		"The request needs a valid API key of this Spork, as Authorization: Bearer <key> or as x-api-key: <key>. " +
			"Create a key on the Settings page of the workbench or with spork keys create."}
	refusedModelsScope = problem{http.StatusForbidden, codeKeyScope,
		"This API key may not list the models. Use a key with the scope inference+models."}
	refusedLoadScope = problem{http.StatusForbidden, codeKeyScope,
		"This API key may use a loaded model only, and the model in the request is not loaded. " +
			"Load it in the workbench, or use a key with the scope inference+models."}
	unreadableKeys = problem{http.StatusInternalServerError, codeKeysUnreadable,
		"Spork could not read its API key file, so it refuses the request. The daemon log has the details."}
	tooManyHeaders = problem{http.StatusRequestHeaderFieldsTooLarge, codeHeadersTooMany,
		"The request has more than " + strconv.Itoa(maxHeaders) + " header lines."}
)

// presentedKey returns the key that a request carries: the token of an
// Authorization header with the Bearer scheme, else the x-api-key header.
// OpenAI clients send the first, Anthropic clients the second.
func presentedKey(h http.Header) string {
	if scheme, token, ok := strings.Cut(h.Get("Authorization"), " "); ok && strings.EqualFold(scheme, "Bearer") {
		return strings.TrimSpace(token)
	}
	return strings.TrimSpace(h.Get("X-Api-Key"))
}

// headerLines counts the values of every header.
func headerLines(h http.Header) int {
	n := 0
	for _, values := range h {
		n += len(values)
	}
	return n
}

// checkKey makes the key check of the public listener for a route of the
// allow-list. It answers and returns false when the check fails. On success
// it notes the key in the record of the request. The message of a refusal
// is the same for a missing key and a wrong one.
func (g *Gateway) checkKey(w http.ResponseWriter, r *http.Request, c *call, ent entry) bool {
	if g.keys == nil || ent.kind == kindHealth {
		return true
	}
	value := presentedKey(r.Header)
	info, verdict, err := g.keys.Check(value)
	if err != nil {
		g.log.ErrorContext(r.Context(), "the API key file could not be read, so the gateway refuses the request", "error", err)
		refuse(w, r, c, unreadableKeys)
		return false
	}
	switch {
	case verdict == KeyNone && !g.requireKey:
		return true
	case verdict != KeyMatched:
		refuse(w, r, c, refusedKey)
		return false
	}
	c.keyID, c.keyName, c.scope = info.ID, info.Name, info.Scope
	if ent.kind == kindModels && info.Scope != ScopeInferenceModels {
		refuse(w, r, c, refusedModelsScope)
		return false
	}
	return true
}
