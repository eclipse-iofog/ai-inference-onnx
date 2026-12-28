package main

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestThemeSetsCookieAndReturns(t *testing.T) {
	t.Parallel()
	handler := newApp(nil, nil, nil).handler()
	for _, tc := range []struct {
		set    string
		value  string
		maxAge int
	}{
		{set: "light", value: "light", maxAge: themeCookieMaxAge},
		{set: "dark", value: "dark", maxAge: themeCookieMaxAge},
		{set: "auto", value: "", maxAge: -1},
	} {
		t.Run(tc.set, func(t *testing.T) {
			t.Parallel()
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/theme?set="+tc.set+"&next=%2Fengines%2Fengine-a%3Fmodel%3Dwafer", nil))
			if rec.Code != http.StatusSeeOther {
				t.Fatalf("status %d", rec.Code)
			}
			if got := rec.Header().Get("Location"); got != "/engines/engine-a?model=wafer" {
				t.Fatalf("location %q", got)
			}
			cookies := rec.Result().Cookies()
			if len(cookies) != 1 {
				t.Fatalf("cookies %v", cookies)
			}
			c := cookies[0]
			if c.Name != themeCookie || c.Value != tc.value || c.Path != "/" || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode {
				t.Fatalf("cookie %+v", c)
			}
			if tc.maxAge < 0 && c.MaxAge >= 0 || tc.maxAge > 0 && c.MaxAge != tc.maxAge {
				t.Fatalf("max age %d", c.MaxAge)
			}
		})
	}
}

func TestThemeRejectsUnknownValue(t *testing.T) {
	t.Parallel()
	handler := newApp(nil, nil, nil).handler()
	for _, target := range []string{"/theme", "/theme?set=blue", "/theme?set=LIGHT"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		if rec.Code != http.StatusBadRequest || len(rec.Result().Cookies()) != 0 {
			t.Fatalf("%s status %d cookies %v", target, rec.Code, rec.Result().Cookies())
		}
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/theme?set=dark", nil))
	if rec.Code != http.StatusMethodNotAllowed || len(rec.Result().Cookies()) != 0 {
		t.Fatalf("POST status %d", rec.Code)
	}
}

func TestThemeRedirectStaysOnServer(t *testing.T) {
	t.Parallel()
	for _, next := range []string{
		"",
		"nodes",
		"https://example.com/",
		"//example.com/",
		"/\\example.com",
		"/nodes\r\nSet-Cookie: x=y",
		"javascript:alert(1)",
		"/\t/example.com",
		"/a\\b",
		"/nodes\x7f",
	} {
		if got := localPath(next); got != "/" {
			t.Fatalf("localPath(%q) = %q", next, got)
		}
	}
	for _, next := range []string{"/", "/engines", "/models?q=wafer&state=ready", "/engines/engine-a?model=wafer"} {
		if got := localPath(next); got != next {
			t.Fatalf("localPath(%q) = %q", next, got)
		}
	}
}

func TestPagesRenderTheCookieTheme(t *testing.T) {
	t.Parallel()
	handler := newApp(nil, nil, nil).handler()
	for _, path := range []string{"/", "/engines", "/models", "/engines/engine-a"} {
		for _, tc := range []struct {
			cookie string
			attr   string
			active string
		}{
			{cookie: "", attr: "", active: "Auto"},
			{cookie: "light", attr: ` data-theme="light"`, active: "Light"},
			{cookie: "dark", attr: ` data-theme="dark"`, active: "Dark"},
			{cookie: "purple", attr: "", active: "Auto"},
		} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			if tc.cookie != "" {
				req.AddCookie(&http.Cookie{Name: themeCookie, Value: tc.cookie})
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			body := rec.Body.String()
			if rec.Code != http.StatusOK || !strings.Contains(body, `<html lang="en"`+tc.attr+`>`) {
				t.Fatalf("%s cookie %q: status %d\n%s", path, tc.cookie, rec.Code, body)
			}
			_, theme, _ := strings.Cut(body, `aria-label="Theme"`)
			if !strings.Contains(theme, `aria-current="true">`+tc.active+`</a></div>`) && !strings.Contains(theme, `aria-current="true">`+tc.active+`</a><a`) {
				t.Fatalf("%s cookie %q: active option\n%s", path, tc.cookie, body)
			}
			if rec.Header().Get("Vary") != "Cookie" {
				t.Fatalf("%s vary %q", path, rec.Header().Get("Vary"))
			}
		}
	}
}

func TestThemeRedirectDecodesNextFirst(t *testing.T) {
	t.Parallel()
	handler := newApp(nil, nil, nil).handler()
	for _, target := range []string{
		"/theme?set=dark",
		"/theme?set=dark&next=%2F%2Fexample.com",
		"/theme?set=dark&next=%2F%5Cexample.com",
		"/theme?set=dark&next=%2F%09%2Fexample.com",
		"/theme?set=dark&next=https%3A%2F%2Fexample.com",
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
			t.Fatalf("%s status %d location %q", target, rec.Code, rec.Header().Get("Location"))
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s cache %q", target, rec.Header().Get("Cache-Control"))
		}
	}
}

func TestThemeCookieIsSecureOverTLS(t *testing.T) {
	t.Parallel()
	handler := newApp(nil, nil, nil).handler()
	for _, secure := range []bool{false, true} {
		req := httptest.NewRequest(http.MethodGet, "/theme?set=light&next=%2Fmodels", nil)
		if secure {
			req.TLS = &tls.ConnectionState{}
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		cookies := rec.Result().Cookies()
		if len(cookies) != 1 || cookies[0].Secure != secure {
			t.Fatalf("tls %v cookies %+v", secure, cookies)
		}
	}
}
