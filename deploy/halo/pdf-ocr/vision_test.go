package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type visionTestTransport func(*http.Request) (*http.Response, error)

func (transport visionTestTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func TestVisionReasoningPayload(t *testing.T) {
	cases := []struct {
		name     string
		model    string
		effort   string
		thinking string
	}{
		{name: "provider defaults", model: "vision-model"},
		{name: "OpenAI low", model: "gpt-5", effort: "low"},
		{name: "DeepSeek high", model: "deepseek-flash", effort: "high", thinking: "enabled"},
		{name: "DeepSeek disabled", model: "ds4.1flash", effort: "none", thinking: "disabled"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vision, err := newVisionClient(visionOptions{
				BaseURL:         "https://example.invalid/open-gateway/v1",
				Model:           tc.model,
				ReasoningEffort: tc.effort,
				Thinking:        tc.thinking,
			})
			if err != nil {
				t.Fatal(err)
			}
			vision.client.Transport = visionTestTransport(func(request *http.Request) (*http.Response, error) {
				defer request.Body.Close()
				if got := request.URL.Path; got != "/open-gateway/v1/chat/completions" {
					t.Errorf("request path = %q", got)
				}
				var payload struct {
					Model    string        `json:"model"`
					Effort   *string       `json:"reasoning_effort"`
					Thinking *thinkingMode `json:"thinking"`
				}
				if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
					t.Fatal(err)
				}
				if payload.Model != tc.model {
					t.Errorf("model = %q, want %q", payload.Model, tc.model)
				}
				if (payload.Effort == nil && tc.effort != "") ||
					(payload.Effort != nil && *payload.Effort != tc.effort) {
					t.Errorf("reasoning_effort differs from %q", tc.effort)
				}
				if (payload.Thinking == nil && tc.thinking != "") ||
					(payload.Thinking != nil && payload.Thinking.Type != tc.thinking) {
					t.Errorf("thinking.type differs from %q", tc.thinking)
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"OCR result"}}]}`)),
				}, nil
			})
			if text, err := vision.transcribe(context.Background(), []byte("test image")); err != nil || text != "OCR result" {
				t.Fatalf("transcribe = %q, %v", text, err)
			}
		})
	}
}
