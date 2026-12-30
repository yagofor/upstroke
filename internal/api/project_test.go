package api

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/yagofor/upstroke/internal/gate"
)

type studioWith struct {
	gate.Upstream
	status map[string]any
}

func (s studioWith) Call(context.Context, string, json.RawMessage, func(json.RawMessage)) (json.RawMessage, error) {
	return json.Marshal(map[string]any{"structuredContent": s.status})
}

func TestOpenProject(t *testing.T) {
	for file, want := range map[string]string{
		"Upstroke test.flp":        "Upstroke test",
		"Upstroke test (AI 2).flp": "Upstroke test",
		"v1.2 final.zip":           "v1.2 final",
		"":                         "",
	} {
		status := map[string]any{"window_title": "FL Studio 2026"}
		if file != "" {
			status["project_file"] = file
		}
		if got := (&API{Tools: studioWith{status: status}}).OpenProject(context.Background()); got != want {
			t.Errorf("%q: %q, want %q", file, got, want)
		}
	}
}

type markedTools struct {
	gate.Upstream
	called bool
}

func (m *markedTools) Call(context.Context, string, json.RawMessage, func(json.RawMessage)) (json.RawMessage, error) {
	m.called = true
	return json.RawMessage(`{"isError":true,"content":[{"text":"other_project: another project is open"}]}`), nil
}

// A control on the page belongs to the project that the step changed.
func TestAdjustNeedsItsProject(t *testing.T) {
	a, _ := newAPI(t, &fakeTool{})
	m := &markedTools{}
	a.Tools = m
	call(t, a, "studio.adjust", `{"tool":"mixer_set","args":{"track":1,"current_name":"Bass"},"name":"pan","value":0}`, "invalid_input")
	if m.called {
		t.Error("a value was set without saying in which project")
	}
	call(t, a, "studio.adjust", `{"tool":"mixer_set","args":{"track":1,"current_name":"Bass"},"name":"pan","value":0,"project":"p1"}`, "other_project")
}
