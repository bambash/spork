package client_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"reflect"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
	"github.com/bambash/spork/internal/api/client"
)

// sentBy runs a call against a stub that gives one answer. It returns the
// requests that the call sent, without the proof of the connection, and the
// error of the call.
func sentBy(t *testing.T, status int, answer string, call func(ctx context.Context, c *client.Client) error) ([]sentRequest, error) {
	t.Helper()
	s := startRouteStub(t, func(w http.ResponseWriter, r *http.Request) {
		if answerPing(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	})
	err := call(testContext(t), newClient(t, stubLayout(t, s.addr)))
	var sent []sentRequest
	for _, req := range s.requests() {
		if !isProof(req) {
			sent = append(sent, req)
		}
	}
	return sent, err
}

// wantOneRequest checks that the call sent one request with the method, the
// escaped path and the body. An empty body means none.
func wantOneRequest(t *testing.T, sent []sentRequest, method, target, body string) {
	t.Helper()
	if len(sent) != 1 {
		t.Fatalf("requests = %d, want 1", len(sent))
	}
	if sent[0].method != method || sent[0].target != target {
		t.Errorf("request = %s %s, want %s %s", sent[0].method, sent[0].target, method, target)
	}
	if body == "" {
		if sent[0].body != "" {
			t.Errorf("body = %q, want none", sent[0].body)
		}
		return
	}
	assertSameJSON(t, sent[0].body, body)
}

// TestModelDeletePreview checks the escaped path, the empty body and the
// answer of the preview.
func TestModelDeletePreview(t *testing.T) {
	var got apitypes.ModelDeletePreview
	sent, err := sentBy(t, http.StatusOK, `{"model":"demo/a","name":"Demo A","token":"example-token"}`,
		func(ctx context.Context, c *client.Client) error {
			var err error
			got, err = c.ModelDeletePreview(ctx, "demo/a")
			return err
		})
	if err != nil {
		t.Fatalf("ModelDeletePreview: %v", err)
	}
	wantOneRequest(t, sent, http.MethodPost, "/api/v1/library/demo%2Fa/delete/preview", "")
	if got.Model != "demo/a" || got.Token != "example-token" {
		t.Errorf("preview = %+v", got)
	}
}

// TestDeleteModel checks the escaped path, the token in the body and the
// answer of the delete.
func TestDeleteModel(t *testing.T) {
	var got apitypes.ModelDeleteResult
	sent, err := sentBy(t, http.StatusOK, `{"model":"demo/a","deleted":["example.gguf"],"freed_bytes":1024}`,
		func(ctx context.Context, c *client.Client) error {
			var err error
			got, err = c.DeleteModel(ctx, "demo/a", apitypes.ModelDeleteRequest{Token: "example-token"})
			return err
		})
	if err != nil {
		t.Fatalf("DeleteModel: %v", err)
	}
	wantOneRequest(t, sent, http.MethodPost, "/api/v1/library/demo%2Fa/delete", `{"token":"example-token"}`)
	if len(got.Deleted) != 1 || got.FreedBytes != 1024 {
		t.Errorf("result = %+v", got)
	}
}

// TestDeleteModelKeepsTheDetailOfARefusal: the command names the paths that
// remain from the detail of the error.
func TestDeleteModelKeepsTheDetailOfARefusal(t *testing.T) {
	_, err := sentBy(t, http.StatusInternalServerError,
		`{"error":{"code":"`+apitypes.CodeModelDeleteIncomplete+`","message":"Example message.","detail":{"`+apitypes.ModelDeleteDetailRemaining+`":["example.gguf"]}}}`,
		func(ctx context.Context, c *client.Client) error {
			_, err := c.DeleteModel(ctx, "demo-a", apitypes.ModelDeleteRequest{Token: "example-token"})
			return err
		})
	var ce *client.Error
	if !errors.As(err, &ce) {
		t.Fatalf("error = %v, want a *client.Error", err)
	}
	if ce.Status != http.StatusInternalServerError || ce.Code != apitypes.CodeModelDeleteIncomplete {
		t.Errorf("error = %d %s, want 500 %s", ce.Status, ce.Code, apitypes.CodeModelDeleteIncomplete)
	}
	if want := []any{"example.gguf"}; !reflect.DeepEqual(ce.Detail[apitypes.ModelDeleteDetailRemaining], want) {
		t.Errorf("detail = %v, want the path that remains", ce.Detail)
	}
}

// TestModelDeleteCallsRefuseAnEmptyID: an empty ID sends no request.
func TestModelDeleteCallsRefuseAnEmptyID(t *testing.T) {
	sent, _ := sentBy(t, http.StatusOK, `{}`, func(ctx context.Context, c *client.Client) error {
		if _, err := c.ModelDeletePreview(ctx, ""); err == nil {
			t.Error("ModelDeletePreview with an empty ID gave no error")
		}
		if _, err := c.DeleteModel(ctx, "", apitypes.ModelDeleteRequest{Token: "example-token"}); err == nil {
			t.Error("DeleteModel with an empty ID gave no error")
		}
		return nil
	})
	if len(sent) != 0 {
		t.Errorf("requests = %d, want none", len(sent))
	}
}
