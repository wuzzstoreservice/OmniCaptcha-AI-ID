# 智能验证码 AI 解析服务 (Captcha Solver) API 对接文档

本项目已经解耦重构为一个**无状态、智能识别、多语言通用**的 HTTP REST API 服务。通过接入强大的 Gemini AI 视觉大模型引擎，调用方只需发送验证码截图，无需手动指定验证码类型，服务即可完成一站式识别并吐出标准的鼠标/键盘操作指令。

---

## 启动服务

使用系统内置的 `-serve` 参数挂起服务监听（默认端口 `:18061`）：

```powershell
.\captcha-solver.exe -model "gemini-3.5-flash" -serve -port :18061
```

---

## 核心接口：一键智能解析

* **URL**: `http://localhost:18061/api/solve`
* **Method**: `POST`
* **Headers**: `Content-Type: application/json`

### 📥 请求体 (JSON Request)

| 参数名 | 类型 | 是否必填 | 描述 |
| :--- | :--- | :--- | :--- |
| **`image_b64`** | `string` | **必填** | 验证码目标元素截图的 Base64 字符串（参考参考宽高 320x200）。 |
| **`prompt_hint`** | `string` | 选填 | 如果验证码带有文字提示（如“请按顺序点击：苹果、香蕉”），建议把提取到的文字传入，提高命中率。 |
| **`mode_hint`** | `string` | 选填 | 验证码类型的软提示线索。不填完全不影响，AI 会自动看图检测。 |

### 📤 响应体 (JSON Response)

成功响应示例：
```json
{
  "success": true,
  "captcha_type": "puzzle_slider",
  "confidence": 0.98,
  "latency_ms": 1205,
  "action": {
    "type": "drag",
    "offset_px": 145.2
  }
}
```

返回的 `action` 对象说明：
根据不同类型的验证码，`action.type` 会返回以下四种基本行为之一：

1. **`drag` (水平滑动 - 适用于普通滑块/双缺口爱心滑块)**
   * 返回字段: `offset_px` (浮点数，表示向右拖曳的参考横向像素位移)
2. **`click_sequence` (按顺序多次按键点选 - 适用于九宫格/汉字点选)**
   * 返回字段: `points` (二维点数组：`[{"x": 120, "y": 80}, {"x": 200, "y": 150}]`)
3. **`click` (单点点击 - 适用于选最小面积/CF Turnstile选框打勾)**
   * 返回字段: `point` (坐标结构：`{"x": 80, "y": 45}`)
4. **`input` (直接打字填入 - 适用于算术式结果)**
   * 返回字段: `text` (字符串，例如 `"42"`)

---

## 📐 坐标映射与换算公式

由于网页端各种验证码实际分辨率不同，本 API **统一规范输出以 320x200 像素宽高的虚拟坐标空间** 为参考单位。
接入方在执行点击时，请通过自身真实的 `WebElement` 尺寸进行比例缩放：

$$X_{真实} = X_{API} \times \left( \frac{元素真实宽度W}{320.0} \right)$$
$$Y_{真实} = Y_{API} \times \left( \frac{元素真实高度H}{200.0} \right)$$

---

## 对接代码范例

### Python 接入调用示例

```python
import requests
import base64

# 1. 把抓取到的截图转成 Base64
with open("screenshot.png", "rb") as f:
    img_b64 = base64.b64encode(f.read()).decode("utf-8")

# 2. 请求 AI 解析
url = "http://localhost:18061/api/solve"
payload = {
    "image_b64": img_b64,
    "prompt_hint": "请按顺序点击图中的大中小"  # 如果没有可不写
}

response = requests.post(url, json=payload).json()

if response.get("success"):
    action = response["action"]
    print(f"验证码自动识别为: {response['captcha_type']}")
    
    if action["type"] == "drag":
        print(f"建议向右拖拽滑块 {action['offset_px']} 像素")
    elif action["type"] == "click_sequence":
        for idx, pt in enumerate(action["points"]):
            print(f"第 {idx+1} 步按顺序点击点位 X:{pt['x']}, Y:{pt['y']}")
```
