package main

import (
	"context"
	"flag"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/sirupsen/logrus"
	"github.com/xpzouying/headless_browser"
)

func main() {
	var (
		headlessMode bool
		runs         int
		port         string
		providerName string
		modelName    string
		apiKey       string
		baseURLArg   string
		modeArg      string
		serveMode    bool
		csvLog       string
	)

	flag.BoolVar(&headlessMode, "headless", false, "无头浏览器模式")
	flag.IntVar(&runs, "runs", 3, "每个验证码模式的测试轮数")
	flag.StringVar(&port, "port", ":18061", "HTTP 服务端口")
	flag.StringVar(&providerName, "provider", "gemini", "AI 驱动类型: gemini 或 openai")
	flag.StringVar(&modelName, "model", "", "模型名称 (如 gemini-3.5-flash 或 gpt-4o)")
	flag.StringVar(&apiKey, "api-key", "", "API Key (针对 OpenAI 必填或设置环境变量 OPENAI_API_KEY)")
	flag.StringVar(&baseURLArg, "base-url", "", "自定义 Base URL (支持中转接口代理)")
	flag.StringVar(&modeArg, "mode", "all", "验证码模式: slider/decoy/grid/text/math/smallest/cf/all")
	flag.BoolVar(&serveMode, "serve", false, "常驻服务模式 (仅启动 HTTP 服务, 不运行 CLI 评测)")
	flag.StringVar(&csvLog, "csv", "", "CSV 结果日志路径 (留空不写文件)")
	flag.Parse()

	ctx := context.Background()

	// 1. 初始化 AI Provider
	var provider AIProvider
	var err error

	if providerName == "openai" {
		if modelName == "" {
			modelName = "gpt-4o"
		}
		provider, err = NewOpenAIProvider(apiKey, baseURLArg, modelName)
	} else {
		// 自动注入本地 ADC 凭据
		appData := os.Getenv("APPDATA")
		if appData != "" {
			adcPath := filepath.Join(appData, "gcloud", "application_default_credentials.json")
			if _, errStat := os.Stat(adcPath); errStat == nil {
				os.Setenv("GOOGLE_APPLICATION_CREDENTIALS", adcPath)
			}
		}
		if modelName == "" {
			modelName = "gemini-3.5-flash"
		}
		provider, err = NewGeminiProvider(ctx, modelName)
	}

	if err != nil {
		logrus.Fatalf("初始化 AI 引擎 %q 失败: %v", providerName, err)
	}

	logrus.Infof("成功加载 AI 视觉引擎: %s", provider.Name())

	// 2. 初始化结果存储
	if err := InitStore(csvLog); err != nil {
		logrus.Warnf("结果日志初始化失败: %v (将使用纯内存模式)", err)
	}
	defer globalStore.Close()

	// 3. 启动 HTTP 服务 (沙盒 + REST API)
	srv := startServer(port, "./static", provider)
	defer func() {
		ctxClose, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctxClose)
	}()
	time.Sleep(800 * time.Millisecond)

	// ==================== 常驻服务模式 ====================
	if serveMode {
		logrus.Infof("===================================================")
		logrus.Infof("  🚀 OmniCaptcha-AI 以服务模式运行")
		logrus.Infof("  AI 驱动引擎: %s", provider.Name())
		logrus.Infof("===================================================")
		logrus.Infof("REST API 调用示例 (Python):")
		logrus.Infof(`  import requests, base64`)
		logrus.Infof(`  img = base64.b64encode(open("captcha.png","rb").read()).decode()`)
		logrus.Infof(`  r = requests.post("http://localhost%s/api/solve",`, port)
		logrus.Infof(`      json={"image_b64": img})`)
		logrus.Infof(`  res = r.json()  # {"captcha_type":"puzzle_slider", "action":{"type":"drag",...}}`)
		logrus.Infof("===================================================")
		logrus.Infof("按 Ctrl+C 停止服务...")

		quit := make(chan os.Signal, 1)
		signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
		<-quit
		logrus.Infof("服务关闭中...")
		return
	}

	// ==================== CLI 评测模式 ====================
	logrus.Infof("启动沙盒浏览器 (无头: %v)...", headlessMode)
	browser := headless_browser.New(headless_browser.WithHeadless(headlessMode))
	defer browser.Close()
	page := browser.NewPage()
	defer page.Close()

	baseURL := "http://localhost" + port + "/index.html"

	var modesToRun []string
	if modeArg == "all" {
		modesToRun = []string{"slider", "decoy", "grid", "text", "math", "smallest", "cf"}
	} else {
		modesToRun = []string{modeArg}
	}

	logrus.Infof("=========================================================================")
	logrus.Infof("       🔥 全维度验证码基准测试 | 驱动: %s 🔥", provider.Name())
	logrus.Infof("=========================================================================")

	totalSuccess, totalTests := 0, 0

	for _, mode := range modesToRun {
		logrus.Infof("\n---------------------------------------------------------")
		logrus.Infof(" >>> [%s] 专项测试 (共 %d 轮)", mode, runs)
		logrus.Infof("---------------------------------------------------------")

		for r := 1; r <= runs; r++ {
			totalTests++
			logrus.Infof("[%s] 第 %d/%d 轮...", mode, r, runs)
			start := time.Now()

			success, _, latency, err := solveCaptcha(ctx, provider, page, baseURL, mode)
			if err != nil {
				logrus.Errorf("[%s] 系统错误: %v", mode, err)
				globalStore.Record(provider.Name(), mode, false, time.Since(start).Milliseconds())
				continue
			}

			if success {
				totalSuccess++
			}
			globalStore.Record(provider.Name(), mode, success, latency.Milliseconds())
			time.Sleep(1200 * time.Millisecond)
		}
	}

	// ==================== 最终统计报告 ====================
	logrus.Infof("\n=========================================================================")
	logrus.Infof("                    🏆 全维度验证码评测总结报告 🏆")
	logrus.Infof("=========================================================================")
	logrus.Infof("测试驱动: %s", provider.Name())
	logrus.Infof("总测试次数: %d | 总成功: %d", totalTests, totalSuccess)
	if totalTests > 0 {
		logrus.Infof("⭐ 整体综合成功率: %.2f%%", float64(totalSuccess)/float64(totalTests)*100.0)
	}
	logrus.Infof("-------------------------------------------------------------------------")

	stats := globalStore.Stats()
	for _, mode := range modesToRun {
		if s, ok := stats[mode]; ok {
			logrus.Infof("  📌 [%-10s]: %d/%d (%.2f%%) 平均耗时 %.0fms",
				mode, s.Success, s.Total, s.SuccessRate, s.AvgLatency)
		}
	}
	logrus.Infof("=========================================================================")
	if csvLog != "" {
		logrus.Infof("📄 完整测试记录已保存至: %s", csvLog)
	}
}
