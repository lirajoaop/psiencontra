package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/joaop/psiencontra/api/config"
)

const (
	geminiModelsURL = "https://generativelanguage.googleapis.com/v1beta/models/"
	// defaultGeminiModel follows Google's current Flash-Lite release. Override with GEMINI_MODEL.
	defaultGeminiModel = "gemini-flash-lite-latest"
	defaultGroqURL     = "https://api.groq.com/openai/v1/chat/completions"

	// Caps on how much of a provider response is read into memory.
	maxErrorBodyBytes    = 64 << 10
	maxResponseBodyBytes = 1 << 20
)

// geminiURL returns the generateContent endpoint for a Gemini model.
func geminiURL(model string) string {
	return geminiModelsURL + model + ":generateContent"
}

// LLMProvider is a single LLM backend able to turn a prompt into an AIResult.
// Gemini and Groq implement it; tests substitute fakes.
type LLMProvider interface {
	Name() string
	Generate(prompt string) (*AIResult, error)
}

// ResultCheck validates an AI answer. An error counts as a failure of the
// provider that produced it, and must not quote the answer because it is logged.
type ResultCheck func(*AIResult) error

// AIService tries each configured provider in order and returns the first
// successful result (Gemini first, Groq as fallback).
type AIService struct {
	providers []LLMProvider
}

type AIResult struct {
	ApproachScores  json.RawMessage `json:"approach_scores"`
	FieldScores     json.RawMessage `json:"field_scores"`
	ApproachDetails json.RawMessage `json:"approach_details"`
	FieldDetails    json.RawMessage `json:"field_details"`
	Summary         string          `json:"summary"`
}

func NewAIService() *AIService {
	httpClient := &http.Client{Timeout: 60 * time.Second}
	var providers []LLMProvider
	if key := config.GetEnv("GEMINI_API_KEY", ""); key != "" {
		model := config.GetEnv("GEMINI_MODEL", defaultGeminiModel)
		providers = append(providers, &geminiProvider{apiKey: key, baseURL: geminiURL(model), httpClient: httpClient})
	}
	if key := config.GetEnv("GROQ_API_KEY", ""); key != "" {
		providers = append(providers, &groqProvider{apiKey: key, url: defaultGroqURL, httpClient: httpClient})
	}
	return NewAIServiceWithProviders(providers...)
}

// NewAIServiceWithProviders builds an AIService from an explicit, ordered
// list of providers. Mainly useful for tests.
func NewAIServiceWithProviders(providers ...LLMProvider) *AIService {
	return &AIService{providers: providers}
}

// Analyze sends the prompt to each provider in order, falling back to the
// next one on failure or when check rejects the answer. A nil check accepts
// anything. It returns the result and the name of the provider that produced
// it.
func (s *AIService) Analyze(prompt string, check ResultCheck) (*AIResult, string, error) {
	if len(s.providers) == 0 {
		return nil, "", fmt.Errorf("no AI provider configured")
	}

	var lastErr error
	for i, p := range s.providers {
		result, err := p.Generate(prompt)
		if err == nil && check != nil {
			err = check(result)
		}
		if err == nil {
			return result, p.Name(), nil
		}
		lastErr = err
		if i < len(s.providers)-1 && config.Log != nil {
			config.Log.Error.Printf("%s failed, falling back to %s: %v", p.Name(), s.providers[i+1].Name(), err)
		}
	}
	return nil, "", fmt.Errorf("all AI providers failed: %w", lastErr)
}

type geminiProvider struct {
	apiKey     string
	baseURL    string
	httpClient *http.Client
}

func (p *geminiProvider) Name() string { return "gemini" }

type groqProvider struct {
	apiKey     string
	url        string
	httpClient *http.Client
}

func (p *groqProvider) Name() string { return "groq" }

func (p *geminiProvider) Generate(prompt string) (*AIResult, error) {
	body := map[string]any{
		"contents": []map[string]any{
			{
				"parts": []map[string]string{
					{"text": prompt},
				},
			},
		},
		"generationConfig": map[string]any{
			"temperature":      0.7,
			"maxOutputTokens":  8192,
			"responseMimeType": "application/json",
		},
	}

	var geminiResp struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}

	headers := map[string]string{"x-goog-api-key": p.apiKey}
	if err := postJSON(p.httpClient, p.Name(), p.baseURL, headers, body, &geminiResp); err != nil {
		return nil, err
	}

	if len(geminiResp.Candidates) == 0 || len(geminiResp.Candidates[0].Content.Parts) == 0 {
		return nil, fmt.Errorf("empty gemini response")
	}

	text := geminiResp.Candidates[0].Content.Parts[0].Text
	return parseAIResponse(text)
}

func (p *groqProvider) Generate(prompt string) (*AIResult, error) {
	body := map[string]any{
		"model": "openai/gpt-oss-20b",
		"messages": []map[string]string{
			{"role": "system", "content": "You are a JSON generator. You MUST return only valid JSON. Every opening { must have a matching }. Every opening [ must have a matching ]. Never use ] to close an object that was opened with {."},
			{"role": "user", "content": prompt},
		},
		"temperature":     0.7,
		"max_tokens":      4096,
		"response_format": map[string]string{"type": "json_object"},
	}

	var groqResp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}

	headers := map[string]string{"Authorization": "Bearer " + p.apiKey}
	if err := postJSON(p.httpClient, p.Name(), p.url, headers, body, &groqResp); err != nil {
		return nil, err
	}

	if len(groqResp.Choices) == 0 {
		return nil, fmt.Errorf("empty groq response")
	}

	return parseAIResponse(groqResp.Choices[0].Message.Content)
}

// postJSON sends body to a provider and decodes a 200 response into out. Its
// errors never quote the response, which can carry generated text.
func postJSON(client *http.Client, provider, url string, headers map[string]string, body, out any) error {
	jsonBody, err := json.Marshal(body)
	if err != nil {
		return err
	}

	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(jsonBody))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	for name, value := range headers {
		req.Header.Set(name, value)
	}

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%s request failed: %w", provider, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
		return fmt.Errorf("%s API error %d%s", provider, resp.StatusCode, providerErrorCodes(respBody))
	}

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes))
	if err != nil {
		return fmt.Errorf("failed to read %s response: %w", provider, err)
	}
	if err := json.Unmarshal(respBody, out); err != nil {
		return fmt.Errorf("failed to decode %s response: %s", provider, describeJSONError(err))
	}
	return nil
}

// errorCodePattern matches machine-readable codes such as RESOURCE_EXHAUSTED or
// json_validate_failed, and rejects free text.
var errorCodePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,63}$`)

// providerErrorCodes extracts the machine-readable codes from a Gemini or Groq
// error body, formatted as " (code, code)". Free-text fields are left out
// because they can echo the prompt or the generated answer.
func providerErrorCodes(body []byte) string {
	var parsed struct {
		Error struct {
			Status  string `json:"status"`
			Type    string `json:"type"`
			Code    any    `json:"code"`
			Details []struct {
				Reason string `json:"reason"`
			} `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return ""
	}

	candidates := []string{parsed.Error.Status, parsed.Error.Type}
	if code, ok := parsed.Error.Code.(string); ok {
		candidates = append(candidates, code)
	}
	for _, d := range parsed.Error.Details {
		candidates = append(candidates, d.Reason)
	}

	var codes []string
	for _, c := range candidates {
		if errorCodePattern.MatchString(c) && !slices.Contains(codes, c) {
			codes = append(codes, c)
		}
	}
	if len(codes) == 0 {
		return ""
	}
	return " (" + strings.Join(codes, ", ") + ")"
}

// describeJSONError says where decoding stopped without quoting the payload.
func describeJSONError(err error) string {
	var syntaxErr *json.SyntaxError
	var typeErr *json.UnmarshalTypeError
	switch {
	case errors.As(err, &syntaxErr):
		return fmt.Sprintf("syntax error at byte %d", syntaxErr.Offset)
	case errors.As(err, &typeErr):
		return fmt.Sprintf("unexpected type at byte %d", typeErr.Offset)
	default:
		return "invalid JSON"
	}
}

func parseAIResponse(text string) (*AIResult, error) {
	text = strings.TrimSpace(text)
	// Remove markdown code fences if present
	text = strings.TrimPrefix(text, "```json")
	text = strings.TrimPrefix(text, "```")
	text = strings.TrimSuffix(text, "```")
	text = strings.TrimSpace(text)

	var result AIResult
	if err := json.Unmarshal([]byte(text), &result); err != nil {
		// Try to repair common JSON issues from LLMs
		repaired := repairJSON(text)
		if err2 := json.Unmarshal([]byte(repaired), &result); err2 != nil {
			return nil, fmt.Errorf("failed to parse AI JSON (%d bytes): %s", len(text), describeJSONError(err))
		}
	}

	return &result, nil
}

// removeNUL drops NUL characters, which Postgres rejects in text and jsonb.
func removeNUL(text string) string {
	return strings.ReplaceAll(text, "\x00", "")
}

func repairJSON(text string) string {
	// Fix common LLM mistake: "] instead of "} to close objects
	text = strings.ReplaceAll(text, "\"]", "\"}")
	// Fix "] with whitespace variations
	text = strings.ReplaceAll(text, "\" ]", "\" }")
	return text
}
