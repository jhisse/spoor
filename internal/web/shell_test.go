package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// shellPage is one full page of the UI, as the tests below request it.
type shellPage struct {
	name, target, tab string // tab: the one the header marks current
	handler           http.HandlerFunc
	pathValues        map[string]string
}

func (p shellPage) get(t *testing.T, cookie string) string {
	t.Helper()
	r := httptest.NewRequest("GET", p.target, nil)
	for k, v := range p.pathValues {
		r.SetPathValue(k, v)
	}
	if cookie != "" {
		r.Header.Set("Cookie", "spoor_theme="+cookie)
	}
	w := httptest.NewRecorder()
	p.handler(w, r)
	if w.Code != 200 {
		t.Fatalf("%s: status = %d, body: %s", p.name, w.Code, w.Body.String())
	}
	return w.Body.String()
}

// shellPages seeds service "acme" (with a session) and service "other", and
// returns every page of the UI narrowed to acme where a page can be, plus
// the three tab URLs by name.
func shellPages(t *testing.T) ([]shellPage, map[string]string) {
	t.Helper()
	s := newTestStore(t)
	h := newTestHandlers(t, s)
	seedSessionTurn(t, s, "trace-1", "sess-1", time.Now())
	seedServiceTrace(t, s, "acme", "trace-1", time.Now())
	seedServiceTrace(t, s, "other", "trace-2", time.Now())

	tabs := map[string]string{"Traces": "/?service=acme", "Sessions": "/sessions?service=acme", "Blind spots": "/blind-spots"}
	return []shellPage{
		{"list", tabs["Traces"], "Traces", h.List, nil},
		{"trace", "/traces/trace-1", "Traces", h.Detail, map[string]string{"trace_id": "trace-1"}},
		{"sessions", tabs["Sessions"], "Sessions", h.Sessions, nil},
		{"session", "/sessions/sess-1?service=acme", "Sessions", h.Sessions, map[string]string{"session_id": "sess-1"}},
	}, tabs
}

// The guard against a page forgetting the header: each carries the service
// menu and the three tabs, with its own current.
func TestShellOnEveryPage(t *testing.T) {
	pages, tabs := shellPages(t)
	for _, page := range pages {
		body := page.get(t, "")
		want := []string{
			`<span class="ellip" title="acme">acme</span></summary>`, `aria-current="true">acme</a>`, `>other</a>`, `>All services</a>`,
			`href="#main"`, `<main id="main"`, `id="hatch"`,
			`<link rel="icon" type="image/svg+xml" href="/static/favicon.svg">`,
		}
		for name, href := range tabs {
			current := ""
			if name == page.tab {
				current = ` aria-current="page"`
			}
			want = append(want, `<a href="`+href+`"`+current+`>`+name+`</a>`)
		}
		for _, w := range want {
			if !strings.Contains(body, w) {
				t.Errorf("%s: page missing %s", page.name, w)
			}
		}
		if strings.Count(body, `aria-current="page"`) != 1 {
			t.Errorf("%s: want exactly one current tab", page.name)
		}
	}
}

// The page follows the system theme: nothing forces one, not even a
// spoor_theme cookie a browser still carries, and nothing offers a choice.
func TestPageFollowsTheSystemTheme(t *testing.T) {
	pages, _ := shellPages(t)
	for _, cookie := range []string{"", "dark"} {
		for _, page := range pages {
			body := page.get(t, cookie)
			if !strings.Contains(body, `<html lang="en">`) || strings.Contains(body, `action="/theme"`) {
				t.Errorf("%s, cookie %q: want <html lang=\"en\"> and no theme form", page.name, cookie)
			}
		}
	}
}

// With no service chosen every tab still leads somewhere, and from Blind spots
// (which no service narrows) the menu leads to that service's traces.
func TestShellWithoutService(t *testing.T) {
	s := newTestStore(t)
	h := newTestHandlers(t, s)
	seedServiceTrace(t, s, "acme", "trace-1", time.Now())

	body := doList(t, h, "").Body.String()
	for _, want := range []string{
		`<span class="ellip" title="">All services</span></summary>`,
		`<a href="/" aria-current="true">All services</a>`,
		`<a href="/" aria-current="page">Traces</a>`,
		`<a href="/sessions">Sessions</a>`,
		`<a href="/blind-spots">Blind spots</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("header missing %s", want)
		}
	}
	body = blindSpotsBody(t, h)
	for _, want := range []string{`<a href="/?service=acme" title="acme">acme</a>`, `<a href="/blind-spots" aria-current="page">Blind spots</a>`, `<a href="/">Traces</a>`} {
		if !strings.Contains(body, want) {
			t.Errorf("blind-spots header missing %s", want)
		}
	}
}

// An htmx swap replaces the page's content only.
func TestFragmentHasNoShell(t *testing.T) {
	s := newTestStore(t)
	h := newTestHandlers(t, s)

	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("HX-Request", "true")
	w := httptest.NewRecorder()
	h.List(w, r)
	if body := w.Body.String(); w.Code != 200 || strings.Contains(body, "<header") || strings.Contains(body, "<html") {
		t.Errorf("fragment: status %d, should carry no layout, got: %s", w.Code, body)
	}
}

// Going back to a page htmx no longer has in its history cache asks for it
// again as an htmx request, and the answer takes the place of the whole body.
func TestHistoryRestoreGetsTheWholePage(t *testing.T) {
	s := newTestStore(t)
	h := newTestHandlers(t, s)

	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("HX-Request", "true")
	r.Header.Set("HX-History-Restore-Request", "true")
	w := httptest.NewRecorder()
	h.List(w, r)
	if body := w.Body.String(); w.Code != 200 || !strings.Contains(body, "<header") || !strings.Contains(body, `<svg width="0" height="0" class="sr"`) {
		t.Errorf("history restore: status %d, should carry the header and the icon sprite, got: %s", w.Code, body)
	}
}
