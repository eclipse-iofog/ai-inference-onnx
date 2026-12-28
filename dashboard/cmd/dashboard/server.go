package main

import (
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/eclipse-iofog/ai-inference-onnx/dashboard/internal/page"
	"github.com/eclipse-iofog/ai-inference-onnx/dashboard/internal/store"
)

// themeCookie holds the theme a browser chose. It is absent for the browser setting.
const themeCookie = "theme"

// themeCookieMaxAge keeps a chosen theme for one year.
const themeCookieMaxAge = 365 * 24 * 60 * 60

// contentPolicy lets a page load files from this server only, and keeps a page from running inline code.
// No other site may show a page in a frame.
const contentPolicy = "default-src 'none'; style-src 'self'; script-src 'self'; font-src 'self'; img-src 'self'; " +
	"connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"

// app serves the pages and their files, the theme choice, and the health check.
// Health means the process can answer. It does not mean snapshots are arriving.
type app struct {
	logger    *slog.Logger
	snapshots *store.Store
	leaf      *subscriber
}

func newApp(logger *slog.Logger, snapshots *store.Store, leaf *subscriber) *app {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	if snapshots == nil {
		snapshots = store.New(nil)
	}
	return &app{logger: logger, snapshots: snapshots, leaf: leaf}
}

// handler routes the pages.
// Any method other than GET on those paths is 405. Any other path is 404.
func (a *app) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/{$}", getOnly(a.overview))
	mux.HandleFunc("/engines", getOnly(a.engines))
	mux.HandleFunc("/models", getOnly(a.models))
	mux.HandleFunc("/engines/{serverID}", getOnly(a.engine))
	mux.HandleFunc("/nodes", getOnly(a.nodes))
	mux.HandleFunc("/static/{name}", getOnly(a.static))
	mux.HandleFunc("/theme", getOnly(a.theme))
	mux.HandleFunc("/health", getOnly(a.health))
	return logRequests(a.logger, mux)
}

func (a *app) overview(w http.ResponseWriter, r *http.Request) {
	a.writePage(w, "overview", func() error {
		return page.Overview(w, a.snapshots, a.view(r))
	})
}

func (a *app) engines(w http.ResponseWriter, r *http.Request) {
	a.writePage(w, "engines", func() error {
		return page.Engines(w, a.snapshots, filterOf(r), a.view(r))
	})
}

func (a *app) models(w http.ResponseWriter, r *http.Request) {
	a.writePage(w, "models", func() error {
		return page.Models(w, a.snapshots, filterOf(r), a.view(r))
	})
}

func (a *app) engine(w http.ResponseWriter, r *http.Request) {
	a.writePage(w, "engine", func() error {
		return page.Engine(w, a.snapshots, r.PathValue("serverID"), r.URL.Query().Get("model"), a.view(r))
	})
}

// nodes keeps old bookmarks working. The engines page replaced the nodes page.
func (*app) nodes(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/engines", http.StatusMovedPermanently)
}

// static serves the style, the script, the fonts, and the mark.
// The page adds a version to the address of the style and the script, so a browser may keep them for a day.
func (*app) static(w http.ResponseWriter, r *http.Request) {
	file, ok := page.StaticFile(r.PathValue("name"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", file.ContentType)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(file.Body)
}

func (a *app) view(r *http.Request) page.View {
	return page.View{Connection: a.leaf.status(), Theme: themeOf(r)}
}

func filterOf(r *http.Request) page.Filter {
	query := r.URL.Query()
	return page.Filter{State: query.Get("state"), Text: query.Get("q")}
}

// theme stores the theme named by set in a cookie and redirects to next.
// set is light, dark, or auto. Auto removes the cookie, so the page follows the browser.
// next must be a path on this server. Any other value redirects to the overview.
func (a *app) theme(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	cookie := &http.Cookie{ // #nosec G124 -- a theme name, not a credential; Secure follows the listener
		Name:     themeCookie,
		Path:     "/",
		HttpOnly: true,
		Secure:   r.TLS != nil,
		SameSite: http.SameSiteLaxMode,
	}
	switch set := query.Get("set"); set {
	case string(page.ThemeLight), string(page.ThemeDark):
		cookie.Value = set
		cookie.MaxAge = themeCookieMaxAge
	case "auto":
		cookie.MaxAge = -1
	default:
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	http.SetCookie(w, cookie)
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, localPath(query.Get("next")), http.StatusSeeOther) // #nosec G710 -- localPath allows only a path on this server
}

// themeOf returns the theme in the request cookie, or the browser setting when there is none.
func themeOf(r *http.Request) page.Theme {
	cookie, err := r.Cookie(themeCookie)
	if err != nil {
		return page.ThemeAuto
	}
	return page.ParseTheme(cookie.Value)
}

// localPath returns next when it is a path on this server, and / otherwise.
// A value with a scheme, a host, a backslash, or a control character is not a local path.
func localPath(next string) string {
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") {
		return "/"
	}
	for _, c := range next {
		if c == '\\' || c < 0x20 || c == 0x7f {
			return "/"
		}
	}
	return next
}

func (a *app) health(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
}

func (a *app) writePage(w http.ResponseWriter, name string, render func() error) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Vary", "Cookie")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", contentPolicy)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if err := render(); err != nil {
		a.logger.Error(fmt.Sprintf("render %s: %v", name, err))
	}
}

func getOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		next(w, r)
	}
}

func logRequests(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		if logger == nil {
			return
		}
		logger.Debug("request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"duration_us", time.Since(start).Microseconds(),
		)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (w *statusWriter) WriteHeader(status int) {
	if w.wrote {
		return
	}
	w.status = status
	w.wrote = true
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Write(p []byte) (int, error) {
	if !w.wrote {
		w.wrote = true
	}
	return w.ResponseWriter.Write(p)
}
