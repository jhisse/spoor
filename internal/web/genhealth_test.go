package web

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jhisse/spoor/internal/store"
)

func TestGenHealth(t *testing.T) {
	in := ptr(`[{"role":"user","content":"hi"}]`)
	labels := func(sp store.Span) string { return healthGlyph(sp) }
	out := func(input *string, output string) store.Span {
		sp := gen("t", "g", nil, time.Now(), input)
		sp.Output = &output
		return sp
	}
	onSpan := func(meta string) store.Span { // the reason only on the span
		sp := out(in, `[{"role":"assistant","content":"x"}]`)
		sp.Metadata = []byte(meta)
		return sp
	}
	cases := map[string]struct {
		span store.Span
		want string
	}{
		"normal stop":            {out(in, `[{"role":"assistant","content":"ok","finish_reason":"stop"}]`), ""},
		"openai length":          {out(in, `[{"role":"assistant","content":"cut","finish_reason":"length"}]`), "truncated"},
		"anthropic max_tokens":   {out(in, `[{"role":"assistant","content":"cut","finish_reason":"max_tokens"}]`), "truncated"},
		"content filter":         {out(in, `[{"role":"assistant","content":"x","finish_reason":"content_filter"}]`), "filtered"},
		"refusal":                {out(in, `[{"role":"assistant","content":"x","finish_reason":"refusal"}]`), "filtered"},
		"empty":                  {out(in, `[{"role":"assistant","finish_reason":"stop"}]`), "empty"},
		"tool call is not empty": {out(in, `[{"role":"assistant","tool_calls":[{"name":"f","arguments":"{}"}]}]`), ""},
		"content not captured":   {out(nil, `[{"role":"assistant","finish_reason":"stop"}]`), ""},
		"unparsed output":        {out(in, `"plain string"`), ""},
		"vercel content-filter":  {onSpan(`{"gen_ai.response.finish_reasons":["content-filter"]}`), "filtered"},
		"full context window":    {onSpan(`{"anthropic.message.stop_reason":"model_context_window_exceeded"}`), "truncated"},
		"pause_turn is a step":   {onSpan(`{"anthropic.message.stop_reason":"pause_turn"}`), ""},
	}
	for name, tc := range cases {
		if got := labels(tc.span); got != tc.want {
			t.Errorf("%s: badges = %q, want %q", name, got, tc.want)
		}
	}
	notGen := out(in, `[{"role":"assistant","finish_reason":"length"}]`)
	notGen.Kind = store.SpanKindTool
	if got := labels(notGen); got != "" {
		t.Errorf("a tool span has no generation health, got %q", got)
	}
	both := out(in, `[{"role":"assistant","content":"cut","finish_reason":"length"}]`)
	both.Metadata = []byte(`{"gen_ai.response.finish_reasons":["length"]}`)
	if got := labels(both); got != "truncated" {
		t.Errorf("a reason in the message and on the span: badges = %q, want one", got)
	}
}

// Three captures stopped on their token limit: the Gemini one says so in
// its message, the two "-truncated" ones only on the span. No other capture
// may raise a badge.
func TestGenHealthOnRealCaptures(t *testing.T) {
	files, _ := filepath.Glob("../../testdata/*.pb")
	for _, f := range files {
		s := newTestStore(t)
		ingestCapture(t, s, filepath.Base(f))
		_, spans := onlyTrace(t, s)
		for _, sp := range spans {
			want := ""
			if (strings.Contains(f, "gemini-simple") || strings.Contains(f, "-truncated")) && sp.Kind == store.SpanKindGeneration {
				want = "truncated"
			}
			if got := healthGlyph(sp); got != want {
				t.Errorf("%s %s: badges = %q, want %q", filepath.Base(f), sp.Name, got, want)
			}
		}
	}
}

func TestDetailHealthBadgeOnRealTruncatedCapture(t *testing.T) {
	for file, reason := range map[string]string{
		"openllmetry-openrouter-gemini-simple.pb": "length",
		"anthropic-sdk-truncated.pb":              "max_tokens",
		"otel-openai-v2-truncated.pb":             "length",
	} {
		s := newTestStore(t)
		h := newTestHandlers(t, s)
		ingestCapture(t, s, file)
		tr, _ := onlyTrace(t, s)
		body := doDetail(t, h, tr.ID).Body.String()
		for _, want := range []string{"</svg> truncated</span>", `title="finish_reason: ` + reason + `"`, "pointers worth a look, not verdicts", `</svg>truncated</span>`} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: body missing %q", file, want)
			}
		}
	}
}
