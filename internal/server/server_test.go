package server

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	forgejo "github.com/ainsel-project/ainsel-plugin-forgejo"
)

// testUI is a UI bundle with two assets — one at the root and one in a
// subdirectory — so the /ui/ routes can be checked without a build step.
func testUI() fs.FS {
	return fstest.MapFS{
		"index.js":         &fstest.MapFile{Data: []byte("export const NowPage = 1")},
		"assets/index.css": &fstest.MapFile{Data: []byte(":root{}")},
	}
}

// TestServerRoutes walks every route the plugin serves, including the ones a
// stranger will probe: a directory must not be listed, and a request aimed at
// the manifest through /ui/ must not end up serving it.
func TestServerRoutes(t *testing.T) {
	h := New(Config{
		ManifestJSON: forgejo.ManifestJSON,
		UI:           testUI(),
		Version:      "0.1.0",
	})

	tests := []struct {
		name string
		// Fields with a want* of "" leave that part unchecked.
		method     string
		target     string
		wantStatus int
		wantBody   string // exact body, for the bytes served as-is
		wantType   string // Content-Type prefix
	}{
		{
			name:       "manifest is served verbatim",
			method:     http.MethodGet,
			target:     "/ainsel-plugin.json",
			wantStatus: http.StatusOK,
			wantBody:   string(forgejo.ManifestJSON),
			wantType:   "application/json",
		},
		{
			name:       "manifest is not served for other methods",
			method:     http.MethodPost,
			target:     "/ainsel-plugin.json",
			wantStatus: http.StatusMethodNotAllowed,
		},
		{
			name:       "health check",
			method:     http.MethodGet,
			target:     "/healthz",
			wantStatus: http.StatusOK,
			wantBody:   "ok",
		},
		{
			name:       "api path with no route yet",
			method:     http.MethodGet,
			target:     "/api/work",
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "ui asset",
			method:     http.MethodGet,
			target:     "/ui/index.js",
			wantStatus: http.StatusOK,
			wantBody:   "export const NowPage = 1",
			wantType:   "text/javascript",
		},
		{
			name:       "nested ui asset",
			method:     http.MethodGet,
			target:     "/ui/assets/index.css",
			wantStatus: http.StatusOK,
			wantBody:   ":root{}",
			wantType:   "text/css",
		},
		{
			name:       "missing ui asset",
			method:     http.MethodGet,
			target:     "/ui/missing.js",
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "ui root is not listed",
			method:     http.MethodGet,
			target:     "/ui/",
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "ui subdirectory is not listed",
			method:     http.MethodGet,
			target:     "/ui/assets/",
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "ui cannot serve the manifest by traversal",
			method:     http.MethodGet,
			target:     "/ui/../ainsel-plugin.json",
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "unknown path",
			method:     http.MethodGet,
			target:     "/nope",
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "mcp without a handler",
			method:     http.MethodPost,
			target:     "/mcp",
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "the provisioning-era skill path is not served",
			method:     http.MethodGet,
			target:     "/skills/forgejo/SKILL.md",
			wantStatus: http.StatusNotFound,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, tt.target, nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			res := rec.Result()
			if res.StatusCode != tt.wantStatus {
				t.Fatalf("status = %d, want %d (body %q, location %q)",
					res.StatusCode, tt.wantStatus, rec.Body.String(), res.Header.Get("Location"))
			}
			if tt.wantBody != "" && rec.Body.String() != tt.wantBody {
				t.Errorf("body = %q, want %q", rec.Body.String(), tt.wantBody)
			}
			if tt.wantType != "" && !strings.HasPrefix(res.Header.Get("Content-Type"), tt.wantType) {
				t.Errorf("Content-Type = %q, want prefix %q", res.Header.Get("Content-Type"), tt.wantType)
			}
		})
	}
}

// TestServerMCPRoutesToHandler checks the other side of the /mcp route: once a
// handler is configured it receives the request, whatever the method — the MCP
// streamable-HTTP transport uses GET, POST and DELETE on one path.
func TestServerMCPRoutesToHandler(t *testing.T) {
	reached := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	})
	h := New(Config{
		ManifestJSON: forgejo.ManifestJSON,
		UI:           testUI(),
		MCP:          reached,
		Version:      "0.1.0",
	})

	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			req := httptest.NewRequest(method, "/mcp", nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Result().StatusCode != http.StatusAccepted {
				t.Fatalf("status = %d, want %d (body %q)", rec.Result().StatusCode, http.StatusAccepted, rec.Body.String())
			}
		})
	}
}

// TestServerRoutesToAPI checks the other side of the /api mount: once an API handler is
// configured it receives the request at the path it was asked for — the API's own mux
// declares full "/api/…" paths, so the mount must pass the path through, not strip it.
func TestServerRoutesToAPI(t *testing.T) {
	reached := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/work" {
			t.Errorf("handler saw path %q, want the full path %q", r.URL.Path, "/api/work")
		}
		w.WriteHeader(http.StatusAccepted)
	})
	h := New(Config{
		ManifestJSON: forgejo.ManifestJSON,
		Version:      "0.1.0",
		API:          reached,
	})

	req := httptest.NewRequest(http.MethodGet, "/api/work", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Result().StatusCode != http.StatusAccepted {
		t.Fatalf("status = %d, want %d (body %q)", rec.Result().StatusCode, http.StatusAccepted, rec.Body.String())
	}
}

// TestServerWithoutUI checks that a server built without a UI bundle still
// serves the manifest and health check instead of panicking on a nil fs.FS.
func TestServerWithoutUI(t *testing.T) {
	h := New(Config{ManifestJSON: forgejo.ManifestJSON, Version: "0.1.0"})

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Result().StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Result().StatusCode, http.StatusOK)
	}

	req = httptest.NewRequest(http.MethodGet, "/ui/index.js", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Result().StatusCode != http.StatusNotFound {
		t.Errorf("status for /ui/index.js = %d, want %d", rec.Result().StatusCode, http.StatusNotFound)
	}
}
