package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/sirupsen/logrus"
	"google.golang.org/genai"
)

// AIProvider abstracts vision LLM engines (Gemini, OpenAI GPT-4o, etc.)
type AIProvider interface {
	Name() string
	AnalyzeImageUniversal(ctx context.Context, imgBytes []byte, promptHint, modeHint string) (UniversalAnalysisResult, time.Duration, error)
	AnalyzeImagePlugin(ctx context.Context, plugin CaptchaPlugin, imgBytes []byte, promptText string) (Action, time.Duration, error)
}

// ==================== Gemini Provider ====================

type GeminiProvider struct {
	client *genai.Client
	model  string
}

func NewGeminiProvider(ctx context.Context, model string) (*GeminiProvider, error) {
	if model == "" {
		model = "gemini-3.5-flash"
	}
	projectID := os.Getenv("GCP_PROJECT")
	if projectID == "" {
		projectID = "project-12526171-d9fb-428a-b89"
	}
	client, err := genai.NewClient(ctx, &genai.ClientConfig{
		Project:  projectID,
		Location: "global",
		Backend:  genai.BackendVertexAI,
		HTTPOptions: genai.HTTPOptions{
			BaseURL: "https://aiplatform.googleapis.com/",
		},
	})
	if err != nil {
		return nil, fmt.Errorf("gemini init failed: %w", err)
	}
	return &GeminiProvider{client: client, model: model}, nil
}

func (g *GeminiProvider) Name() string { return "gemini (" + g.model + ")" }

func (g *GeminiProvider) AnalyzeImageUniversal(ctx context.Context, imgBytes []byte, promptHint, modeHint string) (UniversalAnalysisResult, time.Duration, error) {
	return AnalyzeImageUniversal(ctx, g.client, g.model, imgBytes, promptHint, modeHint)
}

func (g *GeminiProvider) AnalyzeImagePlugin(ctx context.Context, plugin CaptchaPlugin, imgBytes []byte, promptText string) (Action, time.Duration, error) {
	return AnalyzeImage(ctx, g.client, g.model, plugin, imgBytes, promptText)
}

// ==================== OpenAI Provider (GPT-4o) ====================

type OpenAIProvider struct {
	apiKey  string
	baseURL string
	model   string
	client  *http.Client
}

func NewOpenAIProvider(apiKey, baseURL, model string) (*OpenAIProvider, error) {
	if apiKey == "" {
		apiKey = os.Getenv("OPENAI_API_KEY")
	}
	if apiKey == "" {
		return nil, fmt.Errorf("使用 OpenAI 必须设置 OPENAI_API_KEY 环境变量或传入 api-key 参数")
	}
	if baseURL == "" {
		baseURL = os.Getenv("OPENAI_BASE_URL")
	}
	if baseURL == "" {
		baseURL = "https://api.openai.com/v1"
	}
	if model == "" {
		model = "gpt-4o"
	}
	return &OpenAIProvider{
		apiKey:  apiKey,
		baseURL: baseURL,
		model:   model,
		client:  &http.Client{Timeout: 60 * time.Second},
	}, nil
}

func (o *OpenAIProvider) Name() string { return "openai (" + o.model + ")" }

func (o *OpenAIProvider) callVisionAPI(ctx context.Context, prompt string, imgBytes []byte) (string, error) {
	b64Img := base64Encode(imgBytes)
	reqBody := map[string]interface{}{
		"model": o.model,
		"messages": []map[string]interface{}{
			{
				"role": "user",
				"content": []map[string]interface{}{
					{"type": "text", "text": prompt},
					{
						"type": "image_url",
						"image_url": map[string]string{
							"url": fmt.Sprintf("data:image/png;base64,%s", b64Img),
						},
					},
				},
			},
		},
		"response_format": map[string]string{"type": "json_object"},
		"temperature":     0.05,
	}

	payload, _ := json.Marshal(reqBody)
	req, err := http.NewRequestWithContext(ctx, "POST", o.baseURL+"/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+o.apiKey)

	resp, err := o.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("openai network error: %w", err)
	}
	defer resp.Body.Close()

	bodyBytes, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("openai api error (status %d): %s", resp.StatusCode, string(bodyBytes))
	}

	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(bodyBytes, &parsed); err != nil || len(parsed.Choices) == 0 {
		return "", fmt.Errorf("openai invalid response JSON format")
	}

	return parsed.Choices[0].Message.Content, nil
}

func (o *OpenAIProvider) AnalyzeImageUniversal(ctx context.Context, imgBytes []byte, promptHint, modeHint string) (UniversalAnalysisResult, time.Duration, error) {
	start := time.Now()
	contextBlock := ""
	if promptHint != "" {
		contextBlock += fmt.Sprintf("\n\nPage instruction text visible to the user: \"%s\"", promptHint)
	}
	if modeHint != "" {
		contextBlock += fmt.Sprintf("\n\nCaller hint (soft, not authoritative): this may be a \"%s\" type captcha.", modeHint)
	}

	prompt := universalPromptTemplate + contextBlock
	logrus.Infof("调用 OpenAI (%s) 全自动识别验证码并求解...", o.model)
	rawText, err := o.callVisionAPI(ctx, prompt, imgBytes)
	if err != nil {
		return UniversalAnalysisResult{}, time.Since(start), err
	}
	logrus.Infof("[Universal OpenAI] 响应: %s", rawText)
	res, err := parseUniversalResponse(rawText)
	return res, time.Since(start), err
}

func (o *OpenAIProvider) AnalyzeImagePlugin(ctx context.Context, plugin CaptchaPlugin, imgBytes []byte, promptText string) (Action, time.Duration, error) {
	start := time.Now()
	prompt := plugin.BuildPrompt(promptText)
	logrus.Infof("调用 OpenAI (%s) 分析 [%s]...", o.model, plugin.Mode())
	rawText, err := o.callVisionAPI(ctx, prompt, imgBytes)
	if err != nil {
		return Action{}, time.Since(start), err
	}
	logrus.Infof("[%s OpenAI] 响应: %s", plugin.Mode(), rawText)
	action, err := plugin.ParseResponse(rawText)
	return action, time.Since(start), err
}
