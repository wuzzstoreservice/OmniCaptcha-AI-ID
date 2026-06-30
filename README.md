<div align="center">

# 🔥 Captcha-Solver (Universal AI Captcha Solver)
### 基于 Gemini GenAI 的全维度、全场景、零预设自动验证码解决引擎

[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)
[![Go Version](https://img.shields.io/badge/Go-1.22+-00ADD8?style=flat&logo=go)](https://golang.org/)
[![AI Model](https://img.shields.io/badge/Powered%20By-Gemini%203.5%20Flash-blue?logo=googlecloud)](https://cloud.google.com/vertex-ai)
[![Success Rate](https://img.shields.io/badge/Sandbox%20Accuracy-100%25-brightgreen.svg)]()

<p align="center">
  通过大语言视觉模型 (VLM) 实现<b>「看图即解」</b>，自动识别验证码形态并一键返回标准化的物理拖拽/点击动作指令。
</p>

</div>

---

## 🎥 实战演练演示 (Demo Video)

系统通过 AI 全自动通过 7 大复杂验证码场景的实况录屏：

<p align="center">
  <video src="https://github.com/xilib/OmniCaptcha-AI/raw/main/%E7%A4%BA%E4%BE%8B.mp4" controls="controls" width="80%" style="max-width: 720px; border-radius: 8px; box-shadow: 0 4px 12px rgba(0,0,0,0.15);">
    您的浏览器不支持 HTML5 video 播放标签，请点击链接下载观看：<a href="./示例.mp4">下载 示例.mp4</a>
  </video>
</p>

> 💡 **提示**：如果在国内网络或移动端无法直接加载上方播放框，可以 [点击此处下载并观看 示例.mp4](./示例.mp4)。

---

## ✨ 为什么选择 Captcha-Solver？

传统的验证码破解工具往往依赖硬编码规则、脆弱的 OpenCV 轮廓定位或针对单一类型单独训练的小模型，一旦网页更换验证码 UI 样式就瞬间失效。

本项目彻底推翻旧范式，具备核心工程特性：

* 🧠 **全自动化类型自适应 (Universal AI Engine)**：客户端**不需要明确传参告之验证码类型**。API 接收截图后，AI 自动鉴别滑块、干扰缺口、九宫格、字序点选、算术或 CF 选框，并直接给出结构化坐标方案。
* 🔌 **完全解耦服务架构**：服务端无需持有用户的浏览器！生产模式下只充当“纯计算大脑” `POST /api/solve` 吐出通用坐标行为（`drag`, `click_sequence`, `input`），由开发者自身框架（Playwright/Selenium/Appium）自行驱动。
* 🐭 **拟人贝塞尔轨迹算法**：针对反爬风控（如 Cloudflare Turnstile），沙盒和代码内嵌正弦微扰与三阶贝塞尔滑动轨迹，完美伪装人类真实力学行为。
* 🏆 **满分准确率覆盖**：内置本地高保真物理沙盒，提供从页面渲染、AI识别到力学仿真的全链路闭环评测基准工具。

---

## 🏛️ 系统设计与调用流程

```
 你的爬虫 / 业务浏览器                      Captcha-Solver HTTP 服务
┌─────────────────────┐                   ┌─────────────────────────┐
│ 1. 网页遇到未知的验证码  │                   │                         │
│ 2. 局部元素截图 Base64 │──(POST /api/solve)─▶│ 3. Gemini VLM 智能读图图解 │
│                     │                   │    自动识别形态 + 计算点位   │
│ 5. 按照 Action 控制鼠标 │◀─返回动作 JSON数据──│ 4. 组装标准通用力学坐标行为 │
└─────────────────────┘                   └─────────────────────────┘
```

---

## 🛠️ 快速上手

### 1. 环境准备
项目基于 Google GenAI SDK 开发，强烈推荐配置 GCP 本地环境应用默认凭证 (ADC)：
```bash
gcloud auth application-default login
```

### 2. 源码编译
```bash
git clone https://github.com/YourUsername/captcha-solver.git
cd captcha-solver
go build -o captcha-solver.exe .
```

### 3. 启动 REST API 后台服务

你可以自由选择底层使用 **Google Gemini** 或 **OpenAI (GPT-4o)** 视觉模型引擎：

```powershell
# 1. 使用 Google Gemini 引擎 (默认推荐: gemini-3.5-flash)
.\captcha-solver.exe -provider gemini -model "gemini-3.5-flash" -serve -port :18061

# 2. 使用 OpenAI 官方或兼容 API 引擎 (如 gpt-4o 或第三方中转站)
.\captcha-solver.exe -provider openai -model "gpt-4o" -api-key "sk-xxxxxx" -serve -port :18061

# 注：也支持通过 -base-url 参数指向代理或 OneAPI 中转系统
# .\captcha-solver.exe -provider openai -model "gpt-4o" -api-key "sk-xxx" -base-url "https://api.your-proxy.com/v1" -serve
```
启动成功后，即可向 `http://localhost:18061/api/solve` 发送解析请求。

---

## 💻 极简对接调用范例

在你的应用（Python、Node.js、Go、Java 等）中，遇到任何验证码截图，仅需发一条 POST：

```python
import requests
import base64

# 1. 读取网页验证码截图
with open("captcha.png", "rb") as f:
    img_b64 = base64.b64encode(f.read()).decode("utf-8")

# 2. 调用 Captcha-Solver 智能接口（完全无需传 mode！）
res = requests.post("http://localhost:18061/api/solve", json={
    "image_b64": img_b64,
    "prompt_hint": "请依次点击：春、夏、秋"  # 如果有标题提示文字可传入辅助
}).json()

if res["success"]:
    action = res["action"]
    print(f"👉 AI 自动识别验证码类型为: {res['captcha_type']}")
    print(f"👉 返回动作协议: {action}")
    
    # 根据具体的 action["type"] 执行鼠标拖拽或按键即可
```

---

## 🧪 自带沙盒与基准回归测试

为了验证当前模型的空间几何感知力，本项目内嵌了完整的 HTML5 Canvas 本地验证码拟真演练沙盒。运行以下命令即可看 AI 现场表演破阵：

```powershell
# 跑通全部 7 大场景测试并记录日志至 CSV
.\captcha-solver.exe -model "gemini-3.5-flash" -mode "all" -runs 2 -csv test_report.csv
```

---

## 📄 开源协议 (License)
本项目采用 [MIT License](./LICENSE) 授权开源。您可以自由修改、集成至商业化爬虫或自动测试体系中。
