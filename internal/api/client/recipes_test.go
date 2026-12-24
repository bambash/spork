package client_test

import (
	"errors"
	"io"
	"net/http"
	"sync"
	"testing"

	"github.com/bambash/spork/internal/api/client"
)

// TestRecipeCalls checks the method, the escaped path, the body, the decoded
// answer and the coded errors of the recipe calls.
func TestRecipeCalls(t *testing.T) {
	tests := []struct {
		name     string
		method   string
		path     string
		answer   string
		status   int
		call     func(t *testing.T, c *client.Client) error
		body     string
		wantErr  bool
		wantCode string
	}{
		{
			name: "save a recipe", method: http.MethodPut, path: "/api/v1/models/demo-a%2Fb/recipes/long", status: http.StatusOK,
			answer: `{"model":"demo-a/b","engine":"fake","engine_name":"Fake engine","context_length":0,"context_key":"","context_default":0,"settings":[],"saved":{},"saved_problems":[],"effective":[],"proposal":{},"recipes":[{"name":"long","options":{"max-context":32768}}]}`,
			body:   `{"options":{"max-context":32768}}`,
			call: func(t *testing.T, c *client.Client) error {
				s, err := c.SaveRecipe(testContext(t), "demo-a/b", "long", map[string]any{"max-context": 32768})
				if err == nil && (len(s.Recipes) != 1 || s.Recipes[0].Name != "long") {
					t.Errorf("settings = %+v, want the recipe long", s)
				}
				return err
			},
		},
		{
			name: "save a recipe that the model does not take", method: http.MethodPut, path: "/api/v1/models/demo-a/recipes/long", status: http.StatusBadRequest,
			answer: `{"error":{"code":"recipe_invalid","message":"no settings"}}`,
			body:   `{"options":{}}`,
			call: func(t *testing.T, c *client.Client) error {
				_, err := c.SaveRecipe(testContext(t), "demo-a", "long", map[string]any{})
				return err
			},
			wantErr: true, wantCode: "recipe_invalid",
		},
		{
			name: "delete a recipe", method: http.MethodDelete, path: "/api/v1/models/demo-a%2Fb/recipes/long", status: http.StatusOK,
			answer: `{"model":"demo-a/b","engine":"fake","engine_name":"Fake engine","context_length":0,"context_key":"","context_default":0,"settings":[],"saved":{},"saved_problems":[],"effective":[],"proposal":{}}`,
			call: func(t *testing.T, c *client.Client) error {
				_, err := c.DeleteRecipe(testContext(t), "demo-a/b", "long")
				return err
			},
		},
		{
			name: "delete a recipe that is not there", method: http.MethodDelete, path: "/api/v1/models/demo-a/recipes/long", status: http.StatusNotFound,
			answer: `{"error":{"code":"recipe_not_found","message":"no such recipe"}}`,
			call: func(t *testing.T, c *client.Client) error {
				_, err := c.DeleteRecipe(testContext(t), "demo-a", "long")
				return err
			},
			wantErr: true, wantCode: "recipe_not_found",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var mu sync.Mutex
			escaped := ""
			s := startStub(t, func(w http.ResponseWriter, r *http.Request) {
				if answerPing(w, r) {
					return
				}
				mu.Lock()
				escaped = r.URL.EscapedPath()
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.answer)
			})
			c := newClient(t, stubLayout(t, s.addr))
			err := tt.call(t, c)

			var req seen
			for _, r := range s.seen() {
				if !r.isPing() {
					req = r
				}
			}
			if req.method != tt.method {
				t.Errorf("method = %s, want %s", req.method, tt.method)
			}
			mu.Lock()
			gotPath := escaped
			mu.Unlock()
			if gotPath != tt.path {
				t.Errorf("escaped path = %s, want %s", gotPath, tt.path)
			}
			if tt.body != "" {
				assertSameJSON(t, req.body, tt.body)
			}
			if !tt.wantErr {
				if err != nil {
					t.Fatalf("error = %v", err)
				}
				return
			}
			var ce *client.Error
			if !errors.As(err, &ce) {
				t.Fatalf("error = %v, want a *client.Error", err)
			}
			if ce.Code != tt.wantCode {
				t.Errorf("code = %s, want %s", ce.Code, tt.wantCode)
			}
		})
	}
}

// TestRecipeCallsCheckTheNameBeforeAnyRequest: an empty model ID, an empty
// name and a name such as ".." send no request.
func TestRecipeCallsCheckTheNameBeforeAnyRequest(t *testing.T) {
	var mu sync.Mutex
	requests := 0
	s := startStub(t, func(w http.ResponseWriter, r *http.Request) {
		if answerPing(w, r) {
			return
		}
		mu.Lock()
		requests++
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	})
	c := newClient(t, stubLayout(t, s.addr))
	ctx := testContext(t)
	cases := []struct{ model, name string }{
		{"", "long"},
		{"demo-a", ""},
		{"demo-a", ".."},
	}
	for _, tc := range cases {
		if _, err := c.SaveRecipe(ctx, tc.model, tc.name, map[string]any{"max-context": 1}); err == nil {
			t.Errorf("SaveRecipe(%q, %q) gave no error", tc.model, tc.name)
		}
		if _, err := c.DeleteRecipe(ctx, tc.model, tc.name); err == nil {
			t.Errorf("DeleteRecipe(%q, %q) gave no error", tc.model, tc.name)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if requests != 0 {
		t.Errorf("requests = %d, want 0", requests)
	}
}
