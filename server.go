package main

import (
	"embed"
	"encoding/base64"
	"encoding/json"
	"io/fs"
	"math"
	"net/http"
	"sort"
	"sync/atomic"
	"time"

	"github.com/sirupsen/logrus"
)

//go:embed static/*
var staticFiles embed.FS

// ==================== Sandbox Verify Types ====================

type SandboxVerifyRequest struct {
	Mode            string  `json:"mode"`
	TargetX         float64 `json:"targetX"`
	CurrentX        float64 `json:"currentX"`
	SelectedIndices []int   `json:"selectedIndices"`
	TargetIndices   []int   `json:"targetIndices"`
	ClickedSequence []Point `json:"clickedSequence"`
	TargetSequence  []Point `json:"targetSequence"`
	MathInput       int     `json:"mathInput"`
	MathAnswer      int     `json:"mathAnswer"`
	Checked         bool    `json:"checked"`
}

type VerifyResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
}

// SolveAPIRequest is the external REST API request body.
// Only image_b64 is required — Gemini auto-detects the captcha type.
// Providing mode_hint or prompt_hint improves accuracy but is never mandatory.
type SolveAPIRequest struct {
	ImageB64   string `json:"image_b64"`   // required: base64-encoded PNG of the captcha
	PromptHint string `json:"prompt_hint"` // optional: page instruction text visible to user
	ModeHint   string `json:"mode_hint"`   // optional: soft type hint (e.g. "slider", "grid_select")
}

// SolveAPIResponse is the external REST API response.
type SolveAPIResponse struct {
	Success     bool    `json:"success"`
	CaptchaType string  `json:"captcha_type,omitempty"` // auto-detected type
	Confidence  float64 `json:"confidence,omitempty"`   // detection confidence 0-1
	Action      Action  `json:"action"`
	LatencyMs   int64   `json:"latency_ms"`
	Error       string  `json:"error,omitempty"`
}

// ==================== REST API State ====================
var (
	aiProvider    AIProvider
	apiRequestCnt int64
)

// ==================== Server Setup ====================

func startServer(addr string, _ string, provider AIProvider) *http.Server {
	aiProvider = provider

	subFS, err := fs.Sub(staticFiles, "static")
	if err != nil {
		logrus.Fatalf("无法加载嵌入静态资源: %v", err)
	}

	mux := http.NewServeMux()

	// Static sandbox files
	mux.Handle("/", http.FileServer(http.FS(subFS)))

	// Sandbox captcha verification endpoint (used by frontend JS)
	mux.HandleFunc("/api/verify", handleSandboxVerify)

	// ==================== REST API Endpoints ====================

	// POST /api/solve — analysis-only captcha solver
	// Accepts image_b64 (base64 PNG) + mode, returns Action JSON
	mux.HandleFunc("/api/solve", handleAPISolve)

	// GET /api/health — liveness check
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"status":    "ok",
			"provider":  aiProvider.Name(),
			"requests":  atomic.LoadInt64(&apiRequestCnt),
			"timestamp": time.Now().Format(time.RFC3339),
		})
	})

	// GET /api/stats — aggregated success rate by mode
	mux.HandleFunc("/api/stats", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(globalStore.Stats())
	})

	srv := &http.Server{
		Addr:    addr,
		Handler: mux,
	}

	go func() {
		logrus.Infof("验证码服务器启动 → %s", addr)
		logrus.Infof("  当前AI驱动:   %s", aiProvider.Name())
		logrus.Infof("  沙盒UI:      http://localhost%s/index.html", addr)
		logrus.Infof("  REST API:    POST http://localhost%s/api/solve", addr)
		logrus.Infof("  健康检查:    GET  http://localhost%s/api/health", addr)
		logrus.Infof("  统计报告:    GET  http://localhost%s/api/stats", addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logrus.Fatalf("HTTP 服务错误: %v", err)
		}
	}()

	return srv
}

// ==================== REST API Handler: /api/solve ====================

func handleAPISolve(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	var req SolveAPIRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return
	}
	if req.ImageB64 == "" {
		writeAPIError(w, http.StatusBadRequest, "image_b64 is required")
		return
	}

	imgBytes, err := base64.StdEncoding.DecodeString(req.ImageB64)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid base64 image: "+err.Error())
		return
	}

	atomic.AddInt64(&apiRequestCnt, 1)
	ctx := r.Context()

	// Universal analysis via AI provider abstraction
	analysis, latency, err := aiProvider.AnalyzeImageUniversal(ctx, imgBytes, req.PromptHint, req.ModeHint)

	success := err == nil
	resp := SolveAPIResponse{
		Success:     success,
		CaptchaType: analysis.CaptchaType,
		Confidence:  analysis.Confidence,
		Action:      analysis.Action,
		LatencyMs:   latency.Milliseconds(),
	}
	if err != nil {
		resp.Error = err.Error()
	}

	detectedMode := analysis.CaptchaType
	if detectedMode == "" {
		detectedMode = req.ModeHint
	}
	globalStore.Record(aiProvider.Name(), detectedMode, success, latency.Milliseconds())

	logrus.Infof("[REST /api/solve] detected=%s confidence=%.2f action=%s latency=%dms",
		analysis.CaptchaType, analysis.Confidence, analysis.Action.Type, latency.Milliseconds())

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

func writeAPIError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// ==================== Sandbox Verify Handler ====================

func handleSandboxVerify(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	var req SandboxVerifyRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}

	success := false
	msg := "验证失败"

	switch req.Mode {
	case "slider", "decoy":
		diff := math.Abs(req.TargetX - req.CurrentX)
		success = diff <= 4.0
		if success {
			msg = "验证成功！"
		}
		logrus.Infof("[沙盒校验] %s - 目标X: %.1f, 操作X: %.1f, 误差: %.1f px → %v",
			req.Mode, req.TargetX, req.CurrentX, diff, success)

	case "grid":
		sort.Ints(req.SelectedIndices)
		sort.Ints(req.TargetIndices)
		success = len(req.SelectedIndices) == len(req.TargetIndices)
		if success {
			for i := range req.SelectedIndices {
				if req.SelectedIndices[i] != req.TargetIndices[i] {
					success = false
					break
				}
			}
		}
		if success {
			msg = "九宫格验证通过！"
		}
		logrus.Infof("[沙盒校验] grid - 选中: %v, 目标: %v → %v", req.SelectedIndices, req.TargetIndices, success)

	case "text":
		if len(req.ClickedSequence) == len(req.TargetSequence) && len(req.TargetSequence) > 0 {
			all := true
			for i, click := range req.ClickedSequence {
				if math.Hypot(click.X-req.TargetSequence[i].X, click.Y-req.TargetSequence[i].Y) > 35.0 {
					all = false
					break
				}
			}
			success = all
		}
		if success {
			msg = "顺序点选验证通过！"
		}
		logrus.Infof("[沙盒校验] text - 点击次数: %d → %v", len(req.ClickedSequence), success)

	case "math":
		success = req.MathInput == req.MathAnswer
		if success {
			msg = "算术验证通过！"
		}
		logrus.Infof("[沙盒校验] math - 提交: %d, 正确: %d → %v", req.MathInput, req.MathAnswer, success)

	case "smallest":
		if len(req.ClickedSequence) > 0 && len(req.TargetSequence) > 0 {
			click := req.ClickedSequence[0]
			target := req.TargetSequence[0]
			success = math.Hypot(click.X-target.X, click.Y-target.Y) <= 35.0
		}
		if success {
			msg = "最小图形击中！"
		}
		logrus.Infof("[沙盒校验] smallest → %v", success)

	case "cf":
		success = req.Checked
		if success {
			msg = "验证成功！拟人行为通过"
		}
		logrus.Infof("[沙盒校验] CF Turnstile - checked: %v → %v", req.Checked, success)
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(VerifyResponse{Success: success, Message: msg})
}
