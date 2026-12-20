package hub

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

// repoAt returns the path of the repo detail for a repo at main.
func repoAt(id string) string {
	return "/api/models/" + id + "/revision/main"
}

func TestSearchReadsTheResults(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{"/api/models": jsonAnswer(searchAnswer)})
	c := newTestClient(t, srv.Server, testToken, nil)
	got, err := c.Search(context.Background(), SearchQuery{})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(got.Results) != 4 {
		t.Fatalf("results = %d, want 4 (the entry with the ID ../escape is dropped)", len(got.Results))
	}
	first := got.Results[0]
	if first.ID != "mapleworks/heron-7b-gguf" || len(first.Formats) != 1 || first.Formats[0] != apitypes.HubFormatGGUF ||
		first.Task != "text-generation" || first.Downloads != 12345 {
		t.Errorf("first result = %+v, want the GGUF repo with its task and downloads", first)
	}
	byID := map[string]apitypes.HubRepoSummary{}
	for _, r := range got.Results {
		byID[r.ID] = r
	}
	if r := byID["mapleworks/heron-7b-basalt"]; len(r.Formats) != 1 || r.Formats[0] != apitypes.HubFormatPack {
		t.Errorf("basalt repo formats = %v, want [pack]", r.Formats)
	}
	if r, ok := byID["mapleworks/odd-task"]; !ok || r.Task != "" {
		t.Errorf("odd-task repo = %+v, %v; want the repo with no task", r, ok)
	}
	if !got.TokenPresent {
		t.Error("TokenPresent = false, want true with a token set")
	}
}

func TestRepoGroupsAMultiQuantGGUFRepo(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{repoPath: jsonAnswer(ggufRepoAnswer)})
	c := newTestClient(t, srv.Server, "", nil)
	got, err := c.Repo(context.Background(), "mapleworks/heron-7b-gguf", "")
	if err != nil {
		t.Fatalf("Repo: %v", err)
	}
	if len(got.Choices) != 3 {
		t.Fatalf("choices = %d, want 3", len(got.Choices))
	}
	labels := []string{"UD-Q2_K_XL", "Q4_K_M", "Q8_0"}
	sizes := []int64{3313500160, 5031487078, 8145338368}
	for i, choice := range got.Choices {
		if choice.Kind != apitypes.HubChoiceGGUF || choice.Label != labels[i] {
			t.Errorf("choice %d = kind %s label %q, want gguf %q", i, choice.Kind, choice.Label, labels[i])
			continue
		}
		if choice.SizeBytes == nil || *choice.SizeBytes != sizes[i] {
			t.Errorf("choice %d size = %v, want %d", i, choice.SizeBytes, sizes[i])
		}
		last := choice.Files[len(choice.Files)-1]
		if last.Path != "mmproj-F16.gguf" || last.Role != apitypes.HubFileProjector {
			t.Errorf("choice %d: last file = %+v, want the F16 projector", i, last)
		}
	}
	q8 := got.Choices[2]
	if !q8.Complete || len(q8.Files) != 3 ||
		q8.Files[0].Path != "Q8_0/heron-7b-Q8_0-00001-of-00002.gguf" || q8.Files[1].Path != "Q8_0/heron-7b-Q8_0-00002-of-00002.gguf" {
		t.Errorf("Q8_0 choice = %+v, want both parts in order and complete", q8)
	}
	if sha := got.Choices[1].Files[0].SHA256; sha != strings.Repeat("a", 64) {
		t.Errorf("Q4_K_M SHA-256 = %q, want 64 lower-case a", sha)
	}
	if got.License != "apache-2.0" || got.Commit != "0123456789abcdef0123456789abcdef01234567" || got.Gated {
		t.Errorf("repo = licence %q, commit %q, gated %v; want apache-2.0, the commit, not gated", got.License, got.Commit, got.Gated)
	}
	if got.SkippedFiles != 1 || got.FileCount != 8 {
		t.Errorf("skipped = %d, files = %d; want 1 and 8", got.SkippedFiles, got.FileCount)
	}
}

func TestRepoReportsAGatedRepo(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{
		repoAt("mapleworks/heron-7b-gated"):                 jsonAnswer(gatedRepoAnswer),
		"/mapleworks/heron-7b-gated/resolve/main/README.md": statusAnswer(http.StatusForbidden),
	})
	c := newTestClient(t, srv.Server, "", nil)
	got, err := c.Repo(context.Background(), "mapleworks/heron-7b-gated", "")
	if err != nil {
		t.Fatalf("Repo: %v", err)
	}
	if !got.Gated || got.TokenPresent {
		t.Errorf("gated = %v, token present = %v; want true and false", got.Gated, got.TokenPresent)
	}
	if got.License != "other, heron-community" {
		t.Errorf("licence = %q, want \"other, heron-community\"", got.License)
	}
	if len(got.Choices) != 1 || got.Choices[0].Kind != apitypes.HubChoiceCheckpoint {
		t.Errorf("choices = %+v, want one checkpoint", got.Choices)
	}
	_, err = c.Card(context.Background(), "mapleworks/heron-7b-gated", "")
	wantHubError(t, err, apitypes.CodeHubGated)
}

func TestRepoOfAPackRepo(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{repoAt("mapleworks/heron-7b-basalt"): jsonAnswer(packRepoAnswer)})
	c := newTestClient(t, srv.Server, "", nil)
	got, err := c.Repo(context.Background(), "mapleworks/heron-7b-basalt", "")
	if err != nil {
		t.Fatalf("Repo: %v", err)
	}
	if len(got.Choices) != 2 {
		t.Fatalf("choices = %d, want 2 packs", len(got.Choices))
	}
	whole := got.Choices[0]
	if whole.Kind != apitypes.HubChoicePack || whole.Label != "heron-7b-NVFP4" || len(whole.Files) != 1 ||
		whole.SizeBytes == nil || *whole.SizeBytes != 5368709120 {
		t.Errorf("first pack = %+v, want one file of 5368709120", whole)
	}
	parts := got.Choices[1]
	if parts.Label != "heron-70b-NVFP4" || len(parts.Files) != 2 || !parts.Complete ||
		parts.Files[0].Path != "heron-70b-NVFP4-01.basalt" || parts.Files[1].Path != "heron-70b-NVFP4-02.basalt" ||
		parts.SizeBytes == nil || *parts.SizeBytes != 32212254720 {
		t.Errorf("second pack = %+v, want two parts in order, complete, of 32212254720", parts)
	}
}

func TestRepoOfACheckpointRepo(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{repoAt("mapleworks/heron-7b"): jsonAnswer(checkpointRepoAnswer)})
	c := newTestClient(t, srv.Server, "", nil)
	got, err := c.Repo(context.Background(), "mapleworks/heron-7b", "")
	if err != nil {
		t.Fatalf("Repo: %v", err)
	}
	if len(got.Choices) != 1 || got.Choices[0].Kind != apitypes.HubChoiceCheckpoint {
		t.Fatalf("choices = %+v, want one checkpoint", got.Choices)
	}
	cp := got.Choices[0]
	want := map[string]apitypes.HubFileRole{
		"config.json":                      apitypes.HubFileOther,
		"generation_config.json":           apitypes.HubFileOther,
		"model-00001-of-00002.safetensors": apitypes.HubFileWeights,
		"model-00002-of-00002.safetensors": apitypes.HubFileWeights,
		"model.safetensors.index.json":     apitypes.HubFileOther,
		"tokenizer.json":                   apitypes.HubFileOther,
	}
	if len(cp.Files) != len(want) {
		t.Fatalf("checkpoint files = %d, want %d", len(cp.Files), len(want))
	}
	for _, f := range cp.Files {
		role, ok := want[f.Path]
		if !ok || f.Role != role {
			t.Errorf("checkpoint file %q role %q, want it with role %q", f.Path, f.Role, role)
		}
	}
	if cp.SizeBytes == nil || *cp.SizeBytes != 6451475764 {
		t.Errorf("checkpoint size = %v, want 6451475764", cp.SizeBytes)
	}
}

func TestCardDropsTheMetadataBlock(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{
		cardPath: jsonAnswer("---\nlicense: apache-2.0\n---\n# Heron 7B\n"),
	})
	c := newTestClient(t, srv.Server, "", nil)
	got, err := c.Card(context.Background(), "mapleworks/heron-7b-gguf", "")
	if err != nil {
		t.Fatalf("Card: %v", err)
	}
	if !got.Present || got.Text != "# Heron 7B\n" {
		t.Errorf("card = %+v, want the text without the metadata", got)
	}
}

func TestARepoAnswerThatIsNotJSONIsABadAnswer(t *testing.T) {
	srv := newTestServer(t, map[string]http.HandlerFunc{repoPath: jsonAnswer("<html>")})
	c := newTestClient(t, srv.Server, "", nil)
	_, err := c.Repo(context.Background(), "mapleworks/heron-7b-gguf", "")
	wantHubError(t, err, apitypes.CodeHubBadAnswer)
}

func TestCardText(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"no block keeps the text", "# T\n", "# T\n"},
		{"line ends become LF", "# A\r\nline\r\n", "# A\nline\n"},
		{"an empty block", "---\n---\n# T", "# T"},
		{"a block that is not closed keeps the whole text", "---\nlicense: x\n# T", "---\nlicense: x\n# T"},
		{"invalid UTF-8 becomes U+FFFD", "# \xff", "# \uFFFD"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cardText([]byte(tt.in)); got != tt.want {
				t.Errorf("cardText(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}
