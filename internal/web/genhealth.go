package web

import (
	"strings"

	"github.com/jhisse/spoor/internal/otlp"
	"github.com/jhisse/spoor/internal/store"
)

// healthBadge is a deterministic pointer on a generation, never a verdict.
type healthBadge struct{ Label, Title string }

// Lower-cased finish reasons of OpenAI, Anthropic, Gemini and the Vercel AI SDK.
var finishLabels = map[string]string{
	"length": "truncated", "max_tokens": "truncated", "model_context_window_exceeded": "truncated",
	"content_filter": "filtered", "content-filter": "filtered", "refusal": "filtered", "safety": "filtered",
}

// genHealth reads why a generation stopped from its output messages, else
// from the span, and its parsed output. "empty" also needs a recorded
// prompt: without one the SDK was not capturing content at all.
func genHealth(sp store.Span, out []chatMessage) []healthBadge {
	if sp.Kind != store.SpanKindGeneration {
		return nil
	}
	var reasons []string
	empty := len(out) > 0 && sp.Input != nil
	for _, m := range out {
		if m.FinishReason != "" {
			reasons = append(reasons, m.FinishReason)
		}
		empty = empty && strings.TrimSpace(m.Content) == "" && len(m.ToolCalls) == 0
	}
	if len(reasons) == 0 {
		reasons = otlp.FinishReasons(sp)
	}
	var badges []healthBadge
	for _, r := range reasons {
		if label := finishLabels[strings.ToLower(r)]; label != "" {
			badges = append(badges, healthBadge{label, "finish_reason: " + r})
		}
	}
	if empty {
		badges = append(badges, healthBadge{"empty", "output with no content and no tool call"})
	}
	return badges
}

// healthGlyph is the tree row's version: the badge labels, or "".
func healthGlyph(sp store.Span) string {
	var labels []string
	for _, b := range genHealth(sp, parseMessages(sp.Output)) {
		labels = append(labels, b.Label)
	}
	return strings.Join(labels, ", ")
}
