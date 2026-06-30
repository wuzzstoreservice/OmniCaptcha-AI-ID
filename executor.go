package main

import (
	"math"
	"math/rand"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
	"github.com/sirupsen/logrus"
)

// ExecuteAction drives the browser (go-rod) to perform the AI-derived Action
// on the given captcha element. elemLeft/Top/W/H describe the element's screen bounds.
func ExecuteAction(page *rod.Page, action Action, mode string, elemLeft, elemTop, elemW, elemH float64) error {
	mouse := page.Mouse

	switch action.Type {
	case ActionDrag:
		return executeDrag(page, mouse, action, elemW)

	case ActionClickSequence:
		// Scale canvas-pixel coordinates to actual screen coordinates
		scaleX := elemW / 320.0
		scaleY := elemH / 200.0
		for i, pt := range action.Points {
			physX := elemLeft + pt.X*scaleX + (rand.Float64()*6 - 3)
			physY := elemTop + pt.Y*scaleY + (rand.Float64()*6 - 3)
			logrus.Infof("   -> [%d] 点击 canvas(%.0f,%.0f) → screen(%.0f,%.0f)", i+1, pt.X, pt.Y, physX, physY)
			mouse.MustMoveTo(physX, physY)
			mouse.MustClick(proto.InputMouseButtonLeft)
			time.Sleep(280 * time.Millisecond)
		}

	case ActionInput:
		inputEl, err := page.Element("#math-input")
		if err != nil {
			return err
		}
		inputEl.MustClick()
		inputEl.MustInput(action.Text)
		time.Sleep(150 * time.Millisecond)
		// submit button click is handled in solver.go post-action step

	case ActionClick:
		if action.Point == nil {
			return nil
		}
		if mode == "cf" {
			return executeCFClick(page, mouse, action, elemLeft, elemTop, elemW, elemH)
		}
		scaleX := elemW / 320.0
		scaleY := elemH / 200.0
		physX := elemLeft + action.Point.X*scaleX
		physY := elemTop + action.Point.Y*scaleY
		logrus.Infof("   -> 单点点击 canvas(%.0f,%.0f) → screen(%.0f,%.0f)", action.Point.X, action.Point.Y, physX, physY)
		mouse.MustMoveTo(physX, physY)
		mouse.MustClick(proto.InputMouseButtonLeft)
	}

	return nil
}

// executeDrag handles the easing-curve drag motion for slider/decoy modes.
func executeDrag(page *rod.Page, mouse *rod.Mouse, action Action, elemW float64) error {
	btn, err := page.Element("#slider-btn")
	if err != nil {
		return err
	}
	btnShape, err := btn.Shape()
	if err != nil {
		return err
	}

	// Scale from canvas-pixel space (320px wide) to actual screen pixels
	scaleX := elemW / 320.0
	physOffset := action.OffsetPx * scaleX

	startX := btnShape.Quads[0][0] + 22
	startY := btnShape.Quads[0][1] + 22

	logrus.Infof("   -> 拖拽: 偏移 %.1f canvas-px → %.1f screen-px", action.OffsetPx, physOffset)

	mouse.MustMoveTo(startX, startY)
	mouse.MustDown(proto.InputMouseButtonLeft)
	time.Sleep(50 * time.Millisecond)

	// Smooth easing curve (ease-in-out cubic)
	steps := 32
	for i := 1; i <= steps; i++ {
		t := float64(i) / float64(steps)
		easeT := t * t * (3 - 2*t)
		jitter := (rand.Float64()*2 - 1)
		mouse.MustMoveTo(startX+physOffset*easeT, startY+jitter)
		time.Sleep(time.Duration(7+rand.Intn(11)) * time.Millisecond)
	}
	mouse.MustMoveTo(startX+physOffset, startY)
	time.Sleep(80 * time.Millisecond)
	mouse.MustUp(proto.InputMouseButtonLeft)
	return nil
}

// executeCFClick simulates a human-like bezier trajectory to reach the CF checkbox.
func executeCFClick(page *rod.Page, mouse *rod.Mouse, action Action, elemLeft, elemTop, elemW, elemH float64) error {
	// Try to find the checkbox element directly for precise targeting
	checkbox, err := page.Element(".cf-checkbox")
	if err != nil {
		return err
	}
	cbShape, err := checkbox.Shape()
	if err != nil {
		return err
	}

	targetX := cbShape.Quads[0][0] + 14
	targetY := cbShape.Quads[0][1] + 14

	logrus.Infof("   -> CF拟人轨迹点击选框 screen(%.0f,%.0f)", targetX, targetY)

	// Start from a random position above-right of the element (simulating cursor arrival)
	curX := elemLeft + elemW/2.0 + rand.Float64()*80
	curY := elemTop - 60 - rand.Float64()*40
	mouse.MustMoveTo(curX, curY)
	time.Sleep(120 * time.Millisecond)

	// Non-linear bezier-like movement with sinusoidal perturbation
	steps := 38
	for i := 1; i <= steps; i++ {
		t := float64(i) / float64(steps)
		// Ease-in curve: slow start, fast approach
		easeT := t * t
		jx := math.Sin(t*math.Pi) * 10.0 * (1 - t)
		jy := math.Cos(t*math.Pi*1.5) * 5.0 * (1 - t)
		mouse.MustMoveTo(curX+(targetX-curX)*easeT+jx, curY+(targetY-curY)*easeT+jy)
		time.Sleep(time.Duration(9+rand.Intn(14)) * time.Millisecond)
	}

	// Final precise positioning + click
	mouse.MustMoveTo(targetX, targetY)
	time.Sleep(200 * time.Millisecond)
	mouse.MustClick(proto.InputMouseButtonLeft)
	return nil
}
