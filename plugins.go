package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// ==================== Shared Action Types ====================

type ActionType = string

const (
	ActionDrag          ActionType = "drag"
	ActionClickSequence ActionType = "click_sequence"
	ActionInput         ActionType = "input"
	ActionClick         ActionType = "click"
)

// Action is the structured output of an AI captcha solver.
// Coordinates are in canvas-pixel space (320x200).
// For external callers: scale by (your_element_width / 320.0) etc.
type Action struct {
	Type     ActionType `json:"type"`
	OffsetPx float64    `json:"offset_px,omitempty"` // drag: pixels to slide in 320px canvas
	Points   []Point    `json:"points,omitempty"`     // click_sequence: ordered click targets
	Point    *Point     `json:"point,omitempty"`      // click: single target
	Text     string     `json:"text,omitempty"`       // input: text to type
}

// ==================== Plugin Interface ====================

// CaptchaPlugin defines the contract for each captcha type's AI analysis logic.
// It is intentionally decoupled from go-rod / browser — pure AI in, Action out.
type CaptchaPlugin interface {
	Mode() string
	BuildPrompt(promptText string) string
	ParseResponse(rawJSON string) (Action, error)
}

// ==================== Plugin Registry ====================

var pluginRegistry = map[string]CaptchaPlugin{
	"slider":   &SliderPlugin{},
	"decoy":    &DecoyPlugin{},
	"grid":     &GridPlugin{},
	"text":     &TextPlugin{},
	"math":     &MathPlugin{},
	"smallest": &SmallestPlugin{},
	"cf":       &CFPlugin{},
}

// GetPlugin looks up a plugin by mode name.
func GetPlugin(mode string) (CaptchaPlugin, bool) {
	p, ok := pluginRegistry[mode]
	return p, ok
}

// extractValidJSON extracts the first balanced JSON object from a raw string,
// handles AI responses that include extra trailing braces or markdown wrappers.
func extractValidJSON(raw string) string {
	start := strings.Index(raw, "{")
	if start == -1 {
		return strings.TrimSpace(raw)
	}
	depth := 0
	for i := start; i < len(raw); i++ {
		switch raw[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return raw[start : i+1]
			}
		}
	}
	return raw[start:]
}

// ==================== Plugin: Standard Slider ====================

type SliderPlugin struct{}

func (p *SliderPlugin) Mode() string { return "slider" }

func (p *SliderPlugin) BuildPrompt(_ string) string {
	return `Analyze the puzzle slider captcha image (320x200 pixels).
Identify:
1. "slider": the movable puzzle piece on the LEFT side of the image.
2. "gap": the dark shadow target hole on the RIGHT side where the slider fits.
Return JSON with bounding boxes normalized on a 0-1000 scale:
{
  "slider": [ymin, xmin, ymax, xmax],
  "gap":    [ymin, xmin, ymax, xmax]
}`
}

func (p *SliderPlugin) ParseResponse(raw string) (Action, error) {
	var coord struct {
		Slider []float64 `json:"slider"`
		Gap    []float64 `json:"gap"`
	}
	if err := json.Unmarshal([]byte(extractValidJSON(raw)), &coord); err != nil {
		return Action{}, fmt.Errorf("slider parse: %w", err)
	}
	if len(coord.Slider) < 4 || len(coord.Gap) < 4 {
		return Action{}, fmt.Errorf("slider: incomplete bounding boxes")
	}
	sliderCX := (coord.Slider[1] + coord.Slider[3]) / 2.0
	gapCX := (coord.Gap[1] + coord.Gap[3]) / 2.0
	offsetPx := (gapCX - sliderCX) / 1000.0 * 320.0
	return Action{Type: ActionDrag, OffsetPx: offsetPx}, nil
}

// ==================== Plugin: Decoy Heart Slider ====================

type DecoyPlugin struct{}

func (p *DecoyPlugin) Mode() string { return "decoy" }

func (p *DecoyPlugin) BuildPrompt(_ string) string {
	return `Analyze the high-difficulty decoy heart-shaped slider captcha (320x200).
On the LEFT: a pink/red heart-shaped slider piece.
On the RIGHT: TWO heart gaps exist — you must distinguish them:
  - TRUE target: deep black fill, solid gold/yellow border stroke.
  - DECOY trap:  semi-transparent lighter fill, dashed border.
Identify ONLY the TRUE target gap (the black one with gold border).
Return JSON normalized 0-1000:
{
  "slider": [ymin, xmin, ymax, xmax],
  "gap":    [ymin, xmin, ymax, xmax]
}`
}

func (p *DecoyPlugin) ParseResponse(raw string) (Action, error) {
	var coord struct {
		Slider []float64 `json:"slider"`
		Gap    []float64 `json:"gap"`
	}
	if err := json.Unmarshal([]byte(extractValidJSON(raw)), &coord); err != nil {
		return Action{}, fmt.Errorf("decoy parse: %w", err)
	}
	if len(coord.Slider) < 4 || len(coord.Gap) < 4 {
		return Action{}, fmt.Errorf("decoy: incomplete bounding boxes")
	}
	sliderCX := (coord.Slider[1] + coord.Slider[3]) / 2.0
	gapCX := (coord.Gap[1] + coord.Gap[3]) / 2.0
	offsetPx := (gapCX - sliderCX) / 1000.0 * 320.0
	return Action{Type: ActionDrag, OffsetPx: offsetPx}, nil
}

// ==================== Plugin: 3×3 Grid Selection ====================

type GridPlugin struct{}

func (p *GridPlugin) Mode() string { return "grid" }

func (p *GridPlugin) BuildPrompt(promptText string) string {
	return fmt.Sprintf(`Analyze the 3×3 image-grid selection captcha (320x200).
Instruction from the page: "%s"
Grid cell indices (row-major, 0-indexed):
  [0] [1] [2]
  [3] [4] [5]
  [6] [7] [8]
Identify ALL cell indices that match the target category in the instruction.
Return JSON:
{
  "selected_grids": [list of integers 0-8]
}`, promptText)
}

func (p *GridPlugin) ParseResponse(raw string) (Action, error) {
	var resp struct {
		SelectedGrids []int `json:"selected_grids"`
	}
	if err := json.Unmarshal([]byte(extractValidJSON(raw)), &resp); err != nil {
		return Action{}, fmt.Errorf("grid parse: %w", err)
	}
	cellW := 320.0 / 3.0
	cellH := 200.0 / 3.0
	var points []Point
	for _, idx := range resp.SelectedGrids {
		if idx < 0 || idx > 8 {
			continue
		}
		col := float64(idx % 3)
		row := float64(idx / 3)
		points = append(points, Point{
			X: col*cellW + cellW/2.0,
			Y: row*cellH + cellH/2.0,
		})
	}
	return Action{Type: ActionClickSequence, Points: points}, nil
}

// ==================== Plugin: Sequential Text Click ====================

type TextPlugin struct{}

func (p *TextPlugin) Mode() string { return "text" }

func (p *TextPlugin) BuildPrompt(promptText string) string {
	return fmt.Sprintf(`Analyze the sequential text-click captcha image (320x200).
Instruction from the page: "%s"
Locate each target character in the EXACT order specified by the instruction.
Return JSON with bounding boxes normalized 0-1000:
{
  "clicks": [
    [ymin, xmin, ymax, xmax],
    ...one per target character in order...
  ]
}`, promptText)
}

func (p *TextPlugin) ParseResponse(raw string) (Action, error) {
	var resp struct {
		Clicks [][]float64 `json:"clicks"`
	}
	if err := json.Unmarshal([]byte(extractValidJSON(raw)), &resp); err != nil {
		return Action{}, fmt.Errorf("text parse: %w", err)
	}
	var points []Point
	for _, box := range resp.Clicks {
		if len(box) < 4 {
			continue
		}
		points = append(points, Point{
			X: ((box[1] + box[3]) / 2.0) / 1000.0 * 320.0,
			Y: ((box[0] + box[2]) / 2.0) / 1000.0 * 200.0,
		})
	}
	return Action{Type: ActionClickSequence, Points: points}, nil
}

// ==================== Plugin: Math Arithmetic ====================

type MathPlugin struct{}

func (p *MathPlugin) Mode() string { return "math" }

func (p *MathPlugin) BuildPrompt(_ string) string {
	return `Analyze the arithmetic equation in this captcha image.
Read the expression carefully (e.g. "14 + 28 = ?" or "45 - 18 = ?").
Compute the exact integer result.
Return JSON:
{
  "answer": integer_value
}`
}

func (p *MathPlugin) ParseResponse(raw string) (Action, error) {
	var resp struct {
		Answer int `json:"answer"`
	}
	if err := json.Unmarshal([]byte(extractValidJSON(raw)), &resp); err != nil {
		return Action{}, fmt.Errorf("math parse: %w", err)
	}
	return Action{Type: ActionInput, Text: strconv.Itoa(resp.Answer)}, nil
}

// ==================== Plugin: Smallest Shape ====================

type SmallestPlugin struct{}

func (p *SmallestPlugin) Mode() string { return "smallest" }

func (p *SmallestPlugin) BuildPrompt(_ string) string {
	return `Analyze the geometric shapes in this captcha image (320x200).
Multiple shapes of different sizes and colors are visible.
Identify the shape with the SMALLEST area among all shapes.
Return the bounding box of ONLY that smallest shape, normalized 0-1000:
{
  "click": [ymin, xmin, ymax, xmax]
}`
}

func (p *SmallestPlugin) ParseResponse(raw string) (Action, error) {
	var resp struct {
		Click []float64 `json:"click"`
	}
	if err := json.Unmarshal([]byte(extractValidJSON(raw)), &resp); err != nil {
		return Action{}, fmt.Errorf("smallest parse: %w", err)
	}
	if len(resp.Click) < 4 {
		return Action{}, fmt.Errorf("smallest: incomplete bounding box")
	}
	pt := &Point{
		X: ((resp.Click[1] + resp.Click[3]) / 2.0) / 1000.0 * 320.0,
		Y: ((resp.Click[0] + resp.Click[2]) / 2.0) / 1000.0 * 200.0,
	}
	return Action{Type: ActionClick, Point: pt}, nil
}

// ==================== Plugin: Cloudflare Turnstile ====================

type CFPlugin struct{}

func (p *CFPlugin) Mode() string { return "cf" }

func (p *CFPlugin) BuildPrompt(_ string) string {
	return `Analyze this Cloudflare Turnstile human verification widget image.
Find the bounding box of the small square CHECKBOX element on the left side
(to the left of the text "Verify you are human" / "确认您是真人").
Return JSON normalized 0-1000 relative to the full image:
{
  "box": [ymin, xmin, ymax, xmax]
}`
}

func (p *CFPlugin) ParseResponse(raw string) (Action, error) {
	var resp struct {
		Box []float64 `json:"box"`
	}
	// If parsing fails, fall back to a safe default center-left position
	if err := json.Unmarshal([]byte(extractValidJSON(raw)), &resp); err != nil || len(resp.Box) < 4 {
		return Action{Type: ActionClick, Point: &Point{X: 28, Y: 32}}, nil
	}
	pt := &Point{
		X: ((resp.Box[1] + resp.Box[3]) / 2.0) / 1000.0 * 320.0,
		Y: ((resp.Box[0] + resp.Box[2]) / 2.0) / 1000.0 * 200.0,
	}
	return Action{Type: ActionClick, Point: pt}, nil
}
