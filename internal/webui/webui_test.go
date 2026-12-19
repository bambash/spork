package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func testBuild() fstest.MapFS {
	return fstest.MapFS{
		"index.html":          {Data: []byte("<html>app</html>")},
		"favicon.svg":         {Data: []byte("<svg/>")},
		"assets/app-abc12.js": {Data: []byte("console.log(1)")},
	}
}

func TestHandlerRoutes(t *testing.T) {
	h := NewHandler(testBuild())
	tests := []struct {
		name       string
		method     string
		path       string
		wantStatus int
		wantBody   string
		wantCache  string
	}{
		{"root is the app", http.MethodGet, "/", 200, "<html>app</html>", "no-cache"},
		{"index by name is the app", http.MethodGet, "/index.html", 200, "<html>app</html>", "no-cache"},
		{"a page path is the app", http.MethodGet, "/models/qwen", 200, "<html>app</html>", "no-cache"},
		{"hashed asset is cached", http.MethodGet, "/assets/app-abc12.js", 200, "console.log(1)", "public, max-age=31536000, immutable"},
		{"other file is not cached", http.MethodGet, "/favicon.svg", 200, "<svg/>", "no-cache"},
		{"missing asset is not found", http.MethodGet, "/assets/gone.js", 404, "", ""},
		{"missing file with extension is not found", http.MethodGet, "/robots.txt", 404, "", ""},
		{"path cannot leave the build", http.MethodGet, "/../../etc/passwd", 200, "<html>app</html>", "no-cache"},
		{"post is refused", http.MethodPost, "/", 405, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(tt.method, tt.path, nil))
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if tt.wantBody != "" && rec.Body.String() != tt.wantBody {
				t.Errorf("body = %q, want %q", rec.Body.String(), tt.wantBody)
			}
			if got := rec.Header().Get("Cache-Control"); tt.wantCache != "" && got != tt.wantCache {
				t.Errorf("Cache-Control = %q, want %q", got, tt.wantCache)
			}
		})
	}
}

func TestIndexCarriesSecurityHeaders(t *testing.T) {
	rec := httptest.NewRecorder()
	NewHandler(testBuild()).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	csp := rec.Header().Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'self'", "script-src 'self'", "frame-ancestors 'none'", "connect-src 'self'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("Content-Security-Policy lacks %q: %s", want, csp)
		}
	}
	if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Errorf("X-Frame-Options = %q, want DENY", got)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}
}

func TestHeadSendsNoBody(t *testing.T) {
	rec := httptest.NewRecorder()
	NewHandler(testBuild()).ServeHTTP(rec, httptest.NewRequest(http.MethodHead, "/models", nil))
	if rec.Code != 200 {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if rec.Body.Len() != 0 {
		t.Errorf("HEAD sent a body of %d bytes", rec.Body.Len())
	}
}

func TestMissingBuildServesNotice(t *testing.T) {
	rec := httptest.NewRecorder()
	NewHandler(fstest.MapFS{".gitkeep": {Data: []byte("keep")}}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != 200 {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "does not hold the workbench") {
		t.Errorf("body does not explain the missing build: %q", rec.Body.String())
	}
}

func TestEmbeddedHandlerWorks(t *testing.T) {
	// The embedded directory holds at least the keep file, so the handler
	// answers whether or not the web build ran.
	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != 200 {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}
