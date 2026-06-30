package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
	"github.com/sirupsen/logrus"
	"google.golang.org/genai"
)

// ==================== Universal Captcha Analyzer ====================
// This is the core production function.
// It performs a SINGLE Gemini API call that simultaneously:
//   1. Auto-detects the captcha type (no mode parameter needed)
//   2. Computes the exact action required to solve it
//
// The caller receives an Action struct and executes it in their own browser.
// This service has NO knowledge of or control over the caller's browser.

// UniversalAnalysisResult is the parsed output from Gemini's universal analysis.
type UniversalAnalysisResult struct {
	CaptchaType string  `json:"captcha_type"` // detected type
	Confidence  float64 `json:"confidence"`   // 0.0–1.0
	Action      Action  `json:"action"`
}

const universalPromptTemplate = `You are an expert captcha analyst. Carefully examine the provided screenshot of a captcha challenge.

STEP 1 — Identify the captcha type. Common types include (but are NOT limited to):
  - puzzle_slider     : A jigsaw/puzzle piece on the left that must be dragged right to fill a dark shadow gap in the background image.
  - decoy_slider      : Like puzzle_slider but the background contains MULTIPLE gap shapes; only ONE is the true target (deep black fill, solid gold/yellow border); the others are decoys (lighter fill, dashed border).
  - grid_select       : A grid of N×N cells each containing an icon/image; specific cells must be selected based on the page instruction.
  - text_click        : Characters or words scattered at random positions and angles; they must be clicked in the exact order specified by the page instruction.
  - math_captcha      : An arithmetic equation rendered as an image (e.g. "14 + 28 = ?") that must be read and computed.
  - smallest_shape    : Several geometric shapes (circles, rectangles, etc.) of different sizes; the one with the smallest area must be clicked.
  - checkbox          : A simple human-verification checkbox (Cloudflare Turnstile style) that must be clicked with a natural mouse trajectory.
  - rotate_captcha    : An image that must be rotated to a correct upright orientation.
  - unknown           : Any type not listed above.

STEP 2 — Solve it. Determine the minimal action required to pass the captcha.

COORDINATE SYSTEM:
  - All bounding boxes are normalized on a 0–1000 scale (0 = top/left edge, 1000 = bottom/right edge of the image).
  - The image reference size is 320×200 pixels for canvas captchas.

Return ONLY a single valid JSON object. Choose the correct schema based on the captcha type:

Schema A — drag (for puzzle_slider, decoy_slider):
{
  "captcha_type": "puzzle_slider",
  "confidence": 0.95,
  "action": {
    "type": "drag",
    "slider_box": [ymin, xmin, ymax, xmax],
    "gap_box":    [ymin, xmin, ymax, xmax]
  }
}

Schema B — click_sequence (for grid_select, text_click):
{
  "captcha_type": "grid_select",
  "confidence": 0.90,
  "action": {
    "type": "click_sequence",
    "clicks": [
      [ymin, xmin, ymax, xmax],
      ...one per target in required order...
    ]
  }
}

Schema C — input (for math_captcha):
{
  "captcha_type": "math_captcha",
  "confidence": 0.99,
  "action": {
    "type": "input",
    "text": "42"
  }
}

Schema D — click (for smallest_shape, checkbox, or any single-target captcha):
{
  "captcha_type": "smallest_shape",
  "confidence": 0.88,
  "action": {
    "type": "click",
    "target_box": [ymin, xmin, ymax, xmax]
  }
}`

func base64Encode(data []byte) string {
	return base64.StdEncoding.EncodeToString(data)
}

// AnalyzeImageUniversal sends an image to Gemini with a comprehensive prompt
func AnalyzeImageUniversal(ctx context.Context, client *genai.Client, modelName string, imgBytes []byte, promptHint string, modeHint string) (UniversalAnalysisResult, time.Duration, error) {
	start := time.Now()

	contextBlock := ""
	if promptHint != "" {
		contextBlock += fmt.Sprintf("\n\nPage instruction text visible to the user: \"%s\"", promptHint)
	}
	if modeHint != "" {
		contextBlock += fmt.Sprintf("\n\nCaller hint (soft, not authoritative): this may be a \"%s\" type captcha.", modeHint)
	}

	prompt := universalPromptTemplate + contextBlock

	parts := []*genai.Part{
		{Text: prompt},
		{InlineData: &genai.Blob{Data: imgBytes, MIMEType: "image/png"}},
	}
	config := &genai.GenerateContentConfig{
		ResponseMIMEType: "application/json",
		Temperature:      genai.Ptr(0.05), // very low temp → deterministic, structured output
	}

	logrus.Infof("调用 Gemini (%s) 全自动识别验证码类型并求解...", modelName)
	result, err := client.Models.GenerateContent(ctx, modelName, []*genai.Content{{Parts: parts}}, config)
	if err != nil {
		return UniversalAnalysisResult{}, 0, fmt.Errorf("GenAI API 错误: %w", err)
	}
	if len(result.Candidates) == 0 || len(result.Candidates[0].Content.Parts) == 0 {
		return UniversalAnalysisResult{}, 0, fmt.Errorf("GenAI 未返回有效响应")
	}

	rawText := result.Candidates[0].Content.Parts[0].Text
	logrus.Infof("[Universal] AI 原始响应: %s", rawText)

	parsed, err := parseUniversalResponse(rawText)
	return parsed, time.Since(start), err
}

// parseUniversalResponse converts the raw JSON from Gemini into a UniversalAnalysisResult.
// It handles all 4 action schemas and normalizes coordinates to canvas-pixel space (320×200).
func parseUniversalResponse(raw string) (UniversalAnalysisResult, error) {
	jsonStr := extractValidJSON(raw)

	// Flexible intermediate struct that covers all schemas
	var resp struct {
		CaptchaType string  `json:"captcha_type"`
		Confidence  float64 `json:"confidence"`
		Action      struct {
			Type      string      `json:"type"`
			SliderBox []float64   `json:"slider_box"` // Schema A
			GapBox    []float64   `json:"gap_box"`    // Schema A
			Clicks    [][]float64 `json:"clicks"`     // Schema B
			TargetBox []float64   `json:"target_box"` // Schema D
			Text      string      `json:"text"`       // Schema C
		} `json:"action"`
	}

	if err := json.Unmarshal([]byte(jsonStr), &resp); err != nil {
		return UniversalAnalysisResult{}, fmt.Errorf("universal JSON 解析失败: %w (raw: %s)", err, jsonStr)
	}

	var action Action
	switch resp.Action.Type {
	case "drag":
		if len(resp.Action.SliderBox) < 4 || len(resp.Action.GapBox) < 4 {
			return UniversalAnalysisResult{}, fmt.Errorf("drag schema: slider_box 或 gap_box 不完整")
		}
		sliderCX := (resp.Action.SliderBox[1] + resp.Action.SliderBox[3]) / 2.0
		gapCX := (resp.Action.GapBox[1] + resp.Action.GapBox[3]) / 2.0
		// Convert from 0-1000 normalized to canvas pixels (320px wide)
		offsetPx := (gapCX - sliderCX) / 1000.0 * 320.0
		action = Action{Type: ActionDrag, OffsetPx: offsetPx}

	case "click_sequence":
		var points []Point
		for _, box := range resp.Action.Clicks {
			if len(box) < 4 {
				continue
			}
			points = append(points, Point{
				X: ((box[1] + box[3]) / 2.0) / 1000.0 * 320.0,
				Y: ((box[0] + box[2]) / 2.0) / 1000.0 * 200.0,
			})
		}
		action = Action{Type: ActionClickSequence, Points: points}

	case "input":
		action = Action{Type: ActionInput, Text: resp.Action.Text}

	case "click":
		if len(resp.Action.TargetBox) < 4 {
			return UniversalAnalysisResult{}, fmt.Errorf("click schema: target_box 不完整")
		}
		action = Action{
			Type: ActionClick,
			Point: &Point{
				X: ((resp.Action.TargetBox[1] + resp.Action.TargetBox[3]) / 2.0) / 1000.0 * 320.0,
				Y: ((resp.Action.TargetBox[0] + resp.Action.TargetBox[2]) / 2.0) / 1000.0 * 200.0,
			},
		}

	default:
		return UniversalAnalysisResult{}, fmt.Errorf("未知 action type: %q", resp.Action.Type)
	}

	return UniversalAnalysisResult{
		CaptchaType: resp.CaptchaType,
		Confidence:  resp.Confidence,
		Action:      action,
	}, nil
}

// ==================== Sandbox-Only: Analyze + Execute ====================
// The functions below are ONLY used for local sandbox CLI testing.
// They are NOT part of the production API path.
// In production, the caller's browser executes the action based on the API response.

// AnalyzeImage calls Gemini using a mode-specific plugin prompt.
// Used by the sandbox CLI for controlled benchmark tests.
func AnalyzeImage(ctx context.Context, client *genai.Client, modelName string, plugin CaptchaPlugin, imgBytes []byte, promptText string) (Action, time.Duration, error) {
	start := time.Now()

	parts := []*genai.Part{
		{Text: plugin.BuildPrompt(promptText)},
		{InlineData: &genai.Blob{Data: imgBytes, MIMEType: "image/png"}},
	}
	config := &genai.GenerateContentConfig{
		ResponseMIMEType: "application/json",
		Temperature:      genai.Ptr(0.1),
	}

	logrus.Infof("调用 Gemini (%s) 分析 [%s]...", modelName, plugin.Mode())
	result, err := client.Models.GenerateContent(ctx, modelName, []*genai.Content{{Parts: parts}}, config)
	if err != nil {
		return Action{}, 0, fmt.Errorf("GenAI API 错误: %w", err)
	}
	if len(result.Candidates) == 0 || len(result.Candidates[0].Content.Parts) == 0 {
		return Action{}, 0, fmt.Errorf("GenAI 未返回有效响应")
	}

	rawText := result.Candidates[0].Content.Parts[0].Text
	logrus.Infof("[%s] AI 原始响应: %s", plugin.Mode(), rawText)

	action, err := plugin.ParseResponse(rawText)
	if err != nil {
		return Action{}, 0, fmt.Errorf("响应解析失败: %w", err)
	}
	return action, time.Since(start), nil
}

// solveCaptcha is the SANDBOX-ONLY full cycle: navigate → screenshot → AI → execute → verify.
func solveCaptcha(ctx context.Context, provider AIProvider, page *rod.Page, baseURL string, mode string) (bool, Action, time.Duration, error) {
	plugin, ok := GetPlugin(mode)
	if !ok {
		return false, Action{}, 0, fmt.Errorf("未知验证码模式: %s", mode)
	}

	targetURL := fmt.Sprintf("%s?mode=%s", baseURL, mode)
	logrus.Infof("进入沙盒场景 [%s]: %s", mode, targetURL)
	page.MustNavigate(targetURL)
	page.MustWaitDOMStable()
	time.Sleep(700 * time.Millisecond)

	promptText := ""
	if mode == "grid" || mode == "text" {
		if el, err := page.Element("#prompt-box"); err == nil {
			promptText, _ = el.Text()
		}
	}

	var screenshotEl *rod.Element
	if mode == "cf" {
		screenshotEl = page.MustElement(".container")
	} else {
		screenshotEl = page.MustElement("#canvas")
	}

	imgBytes, err := screenshotEl.Screenshot(proto.PageCaptureScreenshotFormatPng, 100)
	if err != nil {
		return false, Action{}, 0, fmt.Errorf("截图失败: %w", err)
	}

	action, latency, err := provider.AnalyzeImagePlugin(ctx, plugin, imgBytes, promptText)
	if err != nil {
		return false, Action{}, 0, err
	}
	logrus.Infof("[%s] AI分析完成 (%dms) type=%s", mode, latency.Milliseconds(), action.Type)

	shape, err := screenshotEl.Shape()
	if err != nil || len(shape.Quads) == 0 {
		return false, Action{}, 0, fmt.Errorf("获取元素坐标失败")
	}
	elemLeft := shape.Quads[0][0]
	elemTop := shape.Quads[0][1]
	elemW := shape.Quads[0][2] - elemLeft
	elemH := shape.Quads[0][7] - elemTop

	if err := ExecuteAction(page, action, mode, elemLeft, elemTop, elemW, elemH); err != nil {
		return false, Action{}, 0, fmt.Errorf("执行动作失败: %w", err)
	}

	if mode == "grid" || mode == "text" || mode == "math" {
		time.Sleep(450 * time.Millisecond)
		if btn, err := page.Element("#submit-btn"); err == nil {
			btn.MustClick()
		}
	}

	time.Sleep(1100 * time.Millisecond)
	statusEl, err := page.Element("#status-message")
	if err != nil {
		return false, action, latency, fmt.Errorf("读取状态元素失败: %w", err)
	}
	statusMsg, _ := statusEl.Text()
	success := strings.Contains(statusMsg, "成功") ||
		strings.Contains(statusMsg, "通过") ||
		strings.Contains(statusMsg, "正确")
	logrus.Infof("[%s] 沙盒结果: %q (success=%v)", mode, statusMsg, success)

	return success, action, latency, nil
}
