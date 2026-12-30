package ai

import (
	"fmt"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/SamyBaouche/neuroops/pkg/awsauth"
)

// FromEnv builds the advisor from the NEUROOPS_AI_* variables set by the Helm
// chart. It returns nil when NEUROOPS_AI_PROVIDER is empty: AI is off.
func FromEnv() (*Advisor, error) {
	provider := os.Getenv("NEUROOPS_AI_PROVIDER")
	if provider == "" {
		return nil, nil
	}
	num := func(name string, def float64) (float64, error) {
		s := os.Getenv("NEUROOPS_AI_" + name)
		if s == "" {
			return def, nil
		}
		v, err := strconv.ParseFloat(s, 64)
		if err != nil || v < 0 {
			return 0, fmt.Errorf("NEUROOPS_AI_%s=%q is not a positive number", name, s)
		}
		return v, nil
	}
	vals := map[string]float64{
		"MAX_TOKENS": 1200, "TIMEOUT_SECONDS": 30, "INPUT_USD": 0, "OUTPUT_USD": 0, "MONTHLY_USD": 0,
		"COLD_START_SECONDS": 0,
	}
	for name, def := range vals {
		v, err := num(name, def)
		if err != nil {
			return nil, err
		}
		vals[name] = v
	}
	client := &http.Client{}
	a := &Advisor{
		Timeout:   time.Duration(vals["TIMEOUT_SECONDS"] * float64(time.Second)),
		ColdStart: time.Duration(vals["COLD_START_SECONDS"] * float64(time.Second)),
		InputUSD:  vals["INPUT_USD"], OutputUSD: vals["OUTPUT_USD"], MonthlyBudgetUSD: vals["MONTHLY_USD"],
	}
	model, maxTokens := os.Getenv("NEUROOPS_AI_MODEL"), int(vals["MAX_TOKENS"])
	if model == "" {
		return nil, fmt.Errorf("NEUROOPS_AI_MODEL is not set")
	}
	switch provider {
	case "bedrock":
		a.Backend = &Bedrock{Region: os.Getenv("NEUROOPS_AI_REGION"), Model: model, MaxTokens: maxTokens,
			HTTP: client, Credentials: awsauth.EnvCredentials(client)}
	case "ollama":
		a.Backend = &Ollama{URL: os.Getenv("NEUROOPS_AI_OLLAMA_URL"), Model: model, MaxTokens: maxTokens, HTTP: client}
	case "openai":
		url := os.Getenv("NEUROOPS_AI_OPENAI_URL")
		if url == "" {
			return nil, fmt.Errorf("NEUROOPS_AI_OPENAI_URL is not set")
		}
		a.Backend = &OpenAI{URL: url, Model: model, Key: os.Getenv("NEUROOPS_AI_OPENAI_KEY"), MaxTokens: maxTokens,
			HTTP: client}
	default:
		return nil, fmt.Errorf("unknown AI provider %q: use bedrock, ollama or openai", provider)
	}
	return a, nil
}
