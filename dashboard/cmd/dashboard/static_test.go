package main

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func request(handler http.Handler, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

// TestPagesLoadOnlyTheirOwnFiles fails when a page names a file that the server does not have,
// or when it needs something that its content policy refuses.
func TestPagesLoadOnlyTheirOwnFiles(t *testing.T) {
	t.Parallel()
	handler := newApp(nil, nil, nil).handler()
	link := regexp.MustCompile(`(?:src|href)="(/static/[^"]+)"`)
	for _, path := range []string{"/", "/engines", "/models", "/engines/engine-a"} {
		rec := request(handler, path)
		body := rec.Body.String()
		policy := rec.Header().Get("Content-Security-Policy")
		if !strings.HasPrefix(policy, "default-src 'none'") || strings.Contains(policy, "unsafe") {
			t.Fatalf("%s policy %q", path, policy)
		}
		for _, inline := range []string{"<style", " style=", "<script>", " onclick="} {
			if strings.Contains(body, inline) {
				t.Fatalf("%s has %q, which the policy refuses", path, inline)
			}
		}
		if strings.Contains(body, "https://") || strings.Contains(body, "http://") {
			t.Fatalf("%s names another server", path)
		}
		links := link.FindAllStringSubmatch(body, -1)
		if len(links) < 3 {
			t.Fatalf("%s loads %d files", path, len(links))
		}
		for _, item := range links {
			file := request(handler, item[1])
			if file.Code != http.StatusOK || file.Body.Len() == 0 || file.Header().Get("Cache-Control") == "" {
				t.Fatalf("%s: %s status %d", path, item[1], file.Code)
			}
		}
	}
}

func TestStaticFiles(t *testing.T) {
	t.Parallel()
	handler := newApp(nil, nil, nil).handler()
	for name, kind := range map[string]string{
		"style.css":                "text/css; charset=utf-8",
		"app.js":                   "text/javascript; charset=utf-8",
		"Geist-Variable.woff2":     "font/woff2",
		"GeistMono-Variable.woff2": "font/woff2",
		"OFL.txt":                  "text/plain; charset=utf-8",
	} {
		rec := request(handler, "/static/"+name)
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != kind || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("%s status %d type %q", name, rec.Code, rec.Header().Get("Content-Type"))
		}
	}
	style := request(handler, "/static/style.css").Body.String()
	if strings.Contains(style, "/*DARK*/") || strings.Count(style, "color-scheme: dark;") != 2 {
		t.Fatal("the dark theme is missing from the style")
	}
	for _, font := range regexp.MustCompile(`url\("([^"]+)"\)`).FindAllStringSubmatch(style, -1) {
		if request(handler, font[1]).Code != http.StatusOK {
			t.Fatalf("missing %s", font[1])
		}
	}
	for _, name := range []string{"dark.css", "missing", "..%2Fpage.go", "brand"} {
		if rec := request(handler, "/static/"+name); rec.Code != http.StatusNotFound {
			t.Fatalf("%s status %d", name, rec.Code)
		}
	}
}

func TestNodesRedirectsToEngines(t *testing.T) {
	t.Parallel()
	rec := request(newApp(nil, nil, nil).handler(), "/nodes")
	if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/engines" {
		t.Fatalf("status %d location %q", rec.Code, rec.Header().Get("Location"))
	}
}
