package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/events"
	"github.com/bambash/spork/internal/fetch"
	hubclient "github.com/bambash/spork/internal/hub"
)

// After a download has finished, the model library lists the model from the
// folder that the download made inside the models folder.
func TestDownloadedModelIsInTheLibrary(t *testing.T) {
	const repo, commit, file = "mapleworks/tern-9b-gguf", "0123456789abcdef0123456789abcdef01234567", "tern-9b-Q4_K_M.gguf"
	model := ggufBytes(ggufModel("Tern 9B", "tern", 8192)...)
	sum := sha256.Sum256(model)
	answer, err := json.Marshal(map[string]any{
		"id": repo, "sha": commit,
		"siblings": []map[string]any{{
			"rfilename": file, "size": len(model),
			"lfs": map[string]any{"sha256": hex.EncodeToString(sum[:]), "size": len(model)},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/models/" + repo + "/revision/main":
			_, _ = w.Write(answer)
		case "/" + repo + "/resolve/" + commit + "/" + file:
			w.Header().Set("ETag", `"tern"`)
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(model))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	plenty := func(string) (uint64, error) { return 1 << 40, nil }
	client, err := hubclient.New(hubclient.Options{
		Fetch:   fetch.New(fetch.Options{HTTPClient: srv.Client(), FreeSpace: plenty}),
		BaseURL: srv.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	bus := events.NewHub()
	defer bus.Close()
	finished := bus.Subscribe([]string{apitypes.TopicHubDownloadFinished}, 4)
	root := t.TempDir()
	downloads, err := hubclient.NewDownloads(hubclient.DownloadOptions{
		Client:    client,
		StateFile: filepath.Join(t.TempDir(), "downloads.json"),
		ModelsDir: func() string { return root },
		Events:    bus,
		FreeSpace: plenty,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		downloads.Run(ctx)
	}()
	defer func() {
		cancel()
		<-done
	}()

	job, err := downloads.Add(ctx, apitypes.HubDownloadRequest{Repo: repo, Choice: "gguf:" + file})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-finished.Events():
		if got, ok := ev.Data.(apitypes.HubDownload); !ok || got.ID != job.ID {
			t.Fatalf("finished event = %+v, want the download %s", ev.Data, job.ID)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no event says that the download finished")
	}

	models, err := newModelLibrary([]string{root}, slog.New(slog.DiscardHandler)).List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 1 || models[0].Ref.Path != filepath.Join(job.Folder, file) {
		t.Errorf("the library lists %+v, want the downloaded model at %s", models, filepath.Join(job.Folder, file))
	}
}
