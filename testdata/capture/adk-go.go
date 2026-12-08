// Google ADK for Go on OpenAI's Chat Completions API, exporting OTLP/HTTP.
// The scenario is the first argument: plain or tool. Since 2.7.0 ADK Go sends
// the message attributes as OTLP arrays and maps, not as JSON text.
package main

import (
	"context"
	"log"
	"os"
	"time"

	"google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/agent/llmagent"
	"google.golang.org/adk/v2/model/openaimodel"
	"google.golang.org/adk/v2/runner"
	"google.golang.org/adk/v2/telemetry"
	"google.golang.org/adk/v2/tool"
	"google.golang.org/adk/v2/tool/functiontool"
	"google.golang.org/genai"
)

type weatherInput struct {
	City string `json:"city"`
}

type weatherOutput struct {
	Report string `json:"report"`
}

func getWeather(agent.Context, weatherInput) (weatherOutput, error) {
	return weatherOutput{Report: "18 C, clear"}, nil
}

func main() {
	ctx := context.Background()
	if err := os.Setenv("OTEL_INSTRUMENTATION_GENAI_CAPTURE_MESSAGE_CONTENT", "SPAN_ONLY"); err != nil {
		log.Fatal(err)
	}
	providers, err := telemetry.New(ctx)
	if err != nil {
		log.Fatal(err)
	}
	providers.SetGlobalOtelProviders()

	model, err := openaimodel.NewModel(ctx, "gpt-4o-mini", &openaimodel.ClientConfig{
		APIKey:  os.Getenv("OPENAI_API_KEY"),
		BaseURL: os.Getenv("OPENAI_BASE_URL"),
		API:     openaimodel.APIChatCompletions,
	})
	if err != nil {
		log.Fatal(err)
	}
	cfg := llmagent.Config{Name: "capture_agent", Model: model, Instruction: "Answer in one word."}
	question := "Capital of France?"
	if len(os.Args) > 1 && os.Args[1] == "tool" {
		weather, err := functiontool.New(functiontool.Config{Name: "get_weather", Description: "Weather in a city"}, getWeather)
		if err != nil {
			log.Fatal(err)
		}
		cfg.Tools, question = []tool.Tool{weather}, "Weather in Paris?"
	}
	a, err := llmagent.New(cfg)
	if err != nil {
		log.Fatal(err)
	}
	r, err := runner.NewInMemory("capture", a)
	if err != nil {
		log.Fatal(err)
	}
	for _, err := range r.Run(ctx, "user", "session", genai.NewContentFromText(question, genai.RoleUser), agent.RunConfig{}) {
		if err != nil {
			log.Fatal(err)
		}
	}
	flush, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := providers.Shutdown(flush); err != nil {
		log.Fatal(err)
	}
}
