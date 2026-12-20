package hub

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

// hostileRepoIDs are IDs that the client refuses before it sends anything.
var hostileRepoIDs = []string{
	"", "mapleworks", "a/b/c", "../etc", "mapleworks/..", "-maple/x", "maple/x.", "maple/x--y",
	"maple/x..y", "maple works/x", "maple/x?y=1", "maple/x#y", "%2e%2e/x", "maple/x\n",
	"https://evil.example/x", "maple/" + strings.Repeat("a", 91),
}

func TestValidRepoID(t *testing.T) {
	for _, id := range []string{"mapleworks/heron-7b", "a/b", "Maple.Works/heron_7b.v2", "x1/y-2"} {
		if !ValidRepoID(id) {
			t.Errorf("ValidRepoID(%q) = false, want true", id)
		}
	}
	for _, id := range hostileRepoIDs {
		if ValidRepoID(id) {
			t.Errorf("ValidRepoID(%q) = true, want false", id)
		}
	}
}

func TestAHostileRepoIDIsRefusedBeforeAnyRequest(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{})
	c := newTestClient(t, srv.Server, "", nil)
	for _, id := range hostileRepoIDs {
		_, err := c.Repo(context.Background(), id, "")
		hubErr := wantHubError(t, err, apitypes.CodeInvalidRequest)
		if hubErr.Parameter != apitypes.HubRepoParameter {
			t.Errorf("Repo(%q): parameter = %q, want repo", id, hubErr.Parameter)
		}
		_, err = c.Card(context.Background(), id, "")
		hubErr = wantHubError(t, err, apitypes.CodeInvalidRequest)
		if hubErr.Parameter != apitypes.HubRepoParameter {
			t.Errorf("Card(%q): parameter = %q, want repo", id, hubErr.Parameter)
		}
	}
	if n := len(srv.seen()); n != 0 {
		t.Errorf("requests = %d, want none", n)
	}
}

func TestAHostileRevisionIsRefused(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{
		"/api/models/mapleworks/heron-7b/revision/main":                       jsonAnswer(checkpointRepoAnswer),
		"/api/models/mapleworks/heron-7b/revision/" + strings.Repeat("a", 40): jsonAnswer(checkpointRepoAnswer),
	})
	c := newTestClient(t, srv.Server, "", nil)
	for _, rev := range []string{
		"../main", "main/../../x", "a b", "refs%2Fpr%2F1", "refs/pr/1", strings.Repeat("a", 129),
	} {
		_, err := c.Repo(context.Background(), "mapleworks/heron-7b", rev)
		hubErr := wantHubError(t, err, apitypes.CodeInvalidRequest)
		if hubErr.Parameter != apitypes.HubRevisionParameter {
			t.Errorf("revision %q: parameter = %q, want revision", rev, hubErr.Parameter)
		}
	}
	if n := len(srv.seen()); n != 0 {
		t.Fatalf("requests = %d after the refused revisions, want none", n)
	}
	if _, err := c.Repo(context.Background(), "mapleworks/heron-7b", ""); err != nil {
		t.Fatalf("empty revision: %v", err)
	}
	if got := srv.seen()[0].URL.Path; got != "/api/models/mapleworks/heron-7b/revision/main" {
		t.Errorf("path = %q, want the revision main", got)
	}
	commit := strings.Repeat("a", 40)
	if _, err := c.Repo(context.Background(), "mapleworks/heron-7b", commit); err != nil {
		t.Fatalf("commit revision: %v", err)
	}
}

func TestSearchRefusesBadParameters(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{})
	c := newTestClient(t, srv.Server, "", nil)
	tests := []struct {
		name      string
		query     SearchQuery
		parameter string
	}{
		{"text too long", SearchQuery{Text: strings.Repeat("a", 201)}, apitypes.HubQueryParameter},
		{"text with a control character", SearchQuery{Text: "her\x00on"}, apitypes.HubQueryParameter},
		{"format zip", SearchQuery{Format: "zip"}, apitypes.HubFormatParameter},
		{"sort random", SearchQuery{Sort: "random"}, apitypes.HubSortParameter},
		{"task with a space", SearchQuery{Task: "Text Generation"}, apitypes.HubTaskParameter},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := c.Search(context.Background(), tt.query)
			hubErr := wantHubError(t, err, apitypes.CodeInvalidRequest)
			if hubErr.Parameter != tt.parameter {
				t.Errorf("parameter = %q, want %q", hubErr.Parameter, tt.parameter)
			}
		})
	}
	if n := len(srv.seen()); n != 0 {
		t.Errorf("requests = %d, want none", n)
	}
}

func TestValidFilePath(t *testing.T) {
	for _, p := range []string{"model.gguf", "Q8_0/heron-Q8_0-00001-of-00002.gguf", ".gitattributes"} {
		if !ValidFilePath(p) {
			t.Errorf("ValidFilePath(%q) = false, want true", p)
		}
	}
	for _, p := range []string{
		"", "../x.gguf", "/abs.gguf", "a//b", "a/./b", `dir\x.gguf`, "C:x.gguf", "con.gguf",
		"sub/NUL", "name.", "name ", "a\x01b", "a?b", strings.Repeat("a", 1025),
	} {
		if ValidFilePath(p) {
			t.Errorf("ValidFilePath(%q) = true, want false", p)
		}
	}
}
