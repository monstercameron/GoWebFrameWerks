package devserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/cdp"
	"github.com/monstercameron/GoWebFrameWerks/cmd/fw/internal/mcpserver"
)

// mouseButton returns the CDP button name and its bit in the buttons mask.
func mouseButton(name string) (string, int, error) {
	switch strings.ToLower(name) {
	case "", "left":
		return "left", 1, nil
	case "right":
		return "right", 2, nil
	case "middle":
		return "middle", 4, nil
	}
	return "", 0, fmt.Errorf("unknown button %q (use left, right or middle)", name)
}

// pointerAction runs click, doubleClick, hover and tap: aim at the target, check
// what is on top there, then send the pointer input.
func (d *driver) pointerAction(ctx context.Context, act mcpserver.DriveAction) (string, *mcpserver.DriveHit, error) {
	button, mask, err := mouseButton(act.Button)
	if err != nil {
		return "", nil, err
	}
	r, err := d.aim(ctx, act, true)
	if err != nil {
		return "", nil, err
	}
	if r.hit != nil && r.hit.Covered && !act.Force {
		return "", r.hit, coveredError(act, r.hit)
	}
	switch act.Type {
	case "hover":
		err = d.page.DispatchMouse(ctx, cdp.MouseEvent{Type: "mouseMoved", X: r.x, Y: r.y})
	case "tap":
		err = d.tap(ctx, r.x, r.y)
	case "doubleClick":
		err = d.mouseClick(ctx, r.x, r.y, button, mask, 2)
	default:
		err = d.mouseClick(ctx, r.x, r.y, button, mask, 1)
	}
	return "at " + describePoint(r.x, r.y), r.hit, err
}

// mouseClick moves the pointer to the point and presses and releases count times.
func (d *driver) mouseClick(ctx context.Context, x, y float64, button string, mask, count int) error {
	if err := d.page.DispatchMouse(ctx, cdp.MouseEvent{Type: "mouseMoved", X: x, Y: y}); err != nil {
		return err
	}
	for n := 1; n <= count; n++ {
		if err := d.page.DispatchMouse(ctx, cdp.MouseEvent{Type: "mousePressed", X: x, Y: y, Button: button, Buttons: mask, ClickCount: n}); err != nil {
			return err
		}
		if err := d.page.DispatchMouse(ctx, cdp.MouseEvent{Type: "mouseReleased", X: x, Y: y, Button: button, ClickCount: n}); err != nil {
			return err
		}
	}
	return nil
}

// withTouch runs fn with touch emulation on and turns it off again, so later
// mouse steps behave like a desktop pointer.
func (d *driver) withTouch(ctx context.Context, fn func() error) error {
	if err := d.page.SetTouchEmulation(ctx, true, 1); err != nil {
		return err
	}
	err := fn()
	if d.keepTouch {
		return err // fw_emulate turned touch on: leave it on
	}
	if offErr := d.page.SetTouchEmulation(ctx, false, 0); offErr != nil && err == nil {
		err = offErr
	}
	return err
}

func (d *driver) tap(ctx context.Context, x, y float64) error {
	return d.withTouch(ctx, func() error {
		pt := []cdp.TouchPoint{{X: x, Y: y}}
		if err := d.page.DispatchTouch(ctx, "touchStart", pt); err != nil {
			return err
		}
		return d.page.DispatchTouch(ctx, "touchEnd", nil)
	})
}

// linePoints returns steps+1 points from (x0,y0) to (x1,y1), excluding the start.
func linePoints(x0, y0, x1, y1 float64, steps int) [][2]float64 {
	pts := make([][2]float64, 0, steps)
	for i := 1; i <= steps; i++ {
		f := float64(i) / float64(steps)
		pts = append(pts, [2]float64{x0 + (x1-x0)*f, y0 + (y1-y0)*f})
	}
	return pts
}

func stepsOr(n, fallback int) int {
	if n <= 0 {
		return fallback
	}
	if n > 200 {
		return 200
	}
	return n
}

// destination resolves where a drag ends: a target element, an explicit point
// or an offset from the start.
func (d *driver) destination(ctx context.Context, act mcpserver.DriveAction, x0, y0 float64) (float64, float64, error) {
	switch {
	case act.ToRef != "" || act.ToSelector != "":
		obj, err := d.findElement(ctx, act.ToRef, act.ToSelector)
		if err != nil {
			return 0, 0, err
		}
		return d.centerOf(ctx, obj)
	case act.ToX != nil && act.ToY != nil:
		return float64(*act.ToX), float64(*act.ToY), nil
	case act.DX != nil || act.DY != nil:
		return x0 + float64(intOr(act.DX)), y0 + float64(intOr(act.DY)), nil
	}
	return 0, 0, errors.New("the action needs toRef, toSelector, toX and toY, or dx and dy")
}

func intOr(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

// drag presses at the target, moves along a path with the button held and
// releases at the destination, the way a person drags.
func (d *driver) drag(ctx context.Context, act mcpserver.DriveAction) (string, *mcpserver.DriveHit, error) {
	button, mask, err := mouseButton(act.Button)
	if err != nil {
		return "", nil, err
	}
	r, err := d.aim(ctx, act, true)
	if err != nil {
		return "", nil, err
	}
	if r.hit != nil && r.hit.Covered && !act.Force {
		return "", r.hit, coveredError(act, r.hit)
	}
	x1, y1, err := d.destination(ctx, act, r.x, r.y)
	if err != nil {
		return "", r.hit, err
	}
	detail := "from " + describePoint(r.x, r.y) + " to " + describePoint(x1, y1)
	if err := d.page.DispatchMouse(ctx, cdp.MouseEvent{Type: "mouseMoved", X: r.x, Y: r.y}); err != nil {
		return detail, r.hit, err
	}
	if err := d.page.DispatchMouse(ctx, cdp.MouseEvent{Type: "mousePressed", X: r.x, Y: r.y, Button: button, Buttons: mask, ClickCount: 1}); err != nil {
		return detail, r.hit, err
	}
	for _, p := range linePoints(r.x, r.y, x1, y1, stepsOr(act.Steps, 10)) {
		if err := d.page.DispatchMouse(ctx, cdp.MouseEvent{Type: "mouseMoved", X: p[0], Y: p[1], Button: button, Buttons: mask}); err != nil {
			return detail, r.hit, err
		}
	}
	err = d.page.DispatchMouse(ctx, cdp.MouseEvent{Type: "mouseReleased", X: x1, Y: y1, Button: button, ClickCount: 1})
	return detail, r.hit, err
}

// swipe puts a finger down at the target and drags it by dx and dy.
func (d *driver) swipe(ctx context.Context, act mcpserver.DriveAction) (string, *mcpserver.DriveHit, error) {
	if intOr(act.DX) == 0 && intOr(act.DY) == 0 {
		return "", nil, errors.New("swipe needs dx or dy, the distance in CSS pixels")
	}
	r, err := d.aim(ctx, act, false)
	if err != nil {
		return "", nil, err
	}
	if r.hit != nil && r.hit.Covered && !act.Force {
		return "", r.hit, coveredError(act, r.hit)
	}
	x1, y1 := r.x+float64(intOr(act.DX)), r.y+float64(intOr(act.DY))
	detail := "from " + describePoint(r.x, r.y) + " to " + describePoint(x1, y1)
	err = d.withTouch(ctx, func() error {
		if err := d.page.DispatchTouch(ctx, "touchStart", []cdp.TouchPoint{{X: r.x, Y: r.y}}); err != nil {
			return err
		}
		for _, p := range linePoints(r.x, r.y, x1, y1, stepsOr(act.Steps, 8)) {
			if err := d.page.DispatchTouch(ctx, "touchMove", []cdp.TouchPoint{{X: p[0], Y: p[1]}}); err != nil {
				return err
			}
		}
		return d.page.DispatchTouch(ctx, "touchEnd", nil)
	})
	return detail, r.hit, err
}

// wheel scrolls with the mouse wheel over the target, a point, or the middle of the viewport.
func (d *driver) wheel(ctx context.Context, act mcpserver.DriveAction) (string, *mcpserver.DriveHit, error) {
	if intOr(act.DX) == 0 && intOr(act.DY) == 0 {
		return "", nil, errors.New("wheel needs dx or dy, the scroll distance in CSS pixels")
	}
	r, err := d.aim(ctx, act, false)
	if err != nil {
		return "", nil, err
	}
	if err := d.page.DispatchMouse(ctx, cdp.MouseEvent{Type: "mouseMoved", X: r.x, Y: r.y}); err != nil {
		return "", r.hit, err
	}
	err = d.page.DispatchWheel(ctx, r.x, r.y, float64(intOr(act.DX)), float64(intOr(act.DY)))
	return "at " + describePoint(r.x, r.y), r.hit, err
}

// editable focuses the target and selects its value (or puts the caret at the
// end when appending), so that what follows replaces or extends it.
func (d *driver) editable(ctx context.Context, act mcpserver.DriveAction, appendText bool) error {
	obj, err := d.element(ctx, act)
	if err != nil {
		return err
	}
	if err := d.focus(ctx, obj, act); err != nil {
		return err
	}
	fn := selectFn
	if appendText {
		fn = caretEndFn
	}
	res, err := d.page.CallFunctionOn(ctx, obj, fn, false)
	if err != nil {
		return err
	}
	if res.Exception != "" {
		return errors.New(res.Exception)
	}
	var ok bool
	if json.Unmarshal(res.Value, &ok) != nil || !ok {
		return fmt.Errorf("%s is not a text field or contenteditable element", targetLabel(act))
	}
	return nil
}

// typeText types into the target. By default it inserts the text in one
// insertText input; perKey sends a key event per character and ime goes
// through composition updates and a commit.
func (d *driver) typeText(ctx context.Context, act mcpserver.DriveAction) (string, *mcpserver.DriveHit, error) {
	text := act.Text
	if text == "" {
		text = act.Value
	}
	if err := d.editable(ctx, act, act.Append); err != nil {
		return "", nil, err
	}
	var err error
	mode := "insertText"
	switch {
	case act.IME:
		mode = "ime"
		err = d.typeIME(ctx, text)
	case act.PerKey:
		mode = "per key"
		err = d.typeKeys(ctx, text)
	case text != "":
		err = d.page.InsertText(ctx, text)
	}
	return fmt.Sprintf("typed %d chars (%s)", len([]rune(text)), mode), nil, err
}

// typeKeys presses the key of each character, and inserts as text a
// character no US-layout key types.
func (d *driver) typeKeys(ctx context.Context, text string) error {
	for _, r := range text {
		def, ok := keyForRune(r)
		if !ok {
			if err := d.page.InsertText(ctx, string(r)); err != nil {
				return err
			}
			continue
		}
		if err := d.sendChord(ctx, chord{main: def}); err != nil {
			return err
		}
	}
	return nil
}

// typeIME updates the composition once per character and then commits the text.
func (d *driver) typeIME(ctx context.Context, text string) error {
	runes := []rune(text)
	for i := 1; i <= len(runes); i++ {
		if err := d.page.SetIMEComposition(ctx, string(runes[:i]), i, i); err != nil {
			return err
		}
	}
	return d.page.InsertText(ctx, text)
}

// clear empties the target with a Backspace over its selected value.
func (d *driver) clear(ctx context.Context, act mcpserver.DriveAction) (string, *mcpserver.DriveHit, error) {
	if err := d.editable(ctx, act, false); err != nil {
		return "", nil, err
	}
	return "", nil, d.sendChord(ctx, chord{main: namedKeys["backspace"]})
}

// pressKey presses a key or key combination, after focusing the target when one is given.
func (d *driver) pressKey(ctx context.Context, act mcpserver.DriveAction) (string, *mcpserver.DriveHit, error) {
	spec := act.Key
	if spec == "" {
		spec = act.Value
	}
	c, err := parseChord(spec)
	if err != nil {
		return "", nil, err
	}
	if act.Ref != "" || act.Selector != "" {
		obj, err := d.element(ctx, act)
		if err != nil {
			return "", nil, err
		}
		if err := d.focus(ctx, obj, act); err != nil {
			return "", nil, err
		}
	}
	return "key=" + spec, nil, d.sendChord(ctx, c)
}

// sendChord holds the modifiers, presses and releases the main key, then
// releases the modifiers, with the key codes a real keyboard sends.
func (d *driver) sendChord(ctx context.Context, c chord, commands ...string) error {
	mods := 0
	for _, h := range c.held {
		mods |= h.mask
		if err := d.page.DispatchKey(ctx, cdp.KeyEvent{Type: "rawKeyDown", Key: h.def.key, Code: h.def.code, WindowsVirtualKeyCode: h.def.vk, Modifiers: mods}); err != nil {
			return err
		}
	}
	down := cdp.KeyEvent{Type: "rawKeyDown", Key: c.main.key, Code: c.main.code, WindowsVirtualKeyCode: c.main.vk, Modifiers: c.mods, Commands: commands}
	if c.types() {
		down.Type, down.Text = "keyDown", c.main.text
	}
	if err := d.page.DispatchKey(ctx, down); err != nil {
		return err
	}
	if err := d.page.DispatchKey(ctx, cdp.KeyEvent{Type: "keyUp", Key: c.main.key, Code: c.main.code, WindowsVirtualKeyCode: c.main.vk, Modifiers: c.mods}); err != nil {
		return err
	}
	for i := len(c.held) - 1; i >= 0; i-- {
		mods &^= c.held[i].mask
		if err := d.page.DispatchKey(ctx, cdp.KeyEvent{Type: "keyUp", Key: c.held[i].def.key, Code: c.held[i].def.code, WindowsVirtualKeyCode: c.held[i].def.vk, Modifiers: mods}); err != nil {
			return err
		}
	}
	return nil
}

// paste puts text on the clipboard (granting the page clipboard access first)
// and presses the paste shortcut in the target, so the page sees a trusted
// paste event and beforeinput insertFromPaste.
func (d *driver) paste(ctx context.Context, act mcpserver.DriveAction) (string, *mcpserver.DriveHit, error) {
	text := act.Text
	if text == "" {
		text = act.Value
	}
	if text == "" {
		return "", nil, errors.New("paste needs text")
	}
	p, err := d.probe(ctx)
	if err != nil {
		return "", nil, err
	}
	err = d.client.GrantPermissions(ctx, p.Origin, []string{"clipboardReadWrite", "clipboardSanitizedWrite"})
	if err != nil {
		return "", nil, fmt.Errorf("grant clipboard access: %w", err)
	}
	quoted, _ := json.Marshal(text)
	ev, err := d.page.Evaluate(ctx, "navigator.clipboard.writeText("+string(quoted)+")", true)
	if err != nil {
		return "", nil, err
	}
	if ev.Exception != "" {
		return "", nil, fmt.Errorf("write the clipboard: %s", ev.Exception)
	}
	if act.Ref != "" || act.Selector != "" {
		obj, err := d.element(ctx, act)
		if err != nil {
			return "", nil, err
		}
		if err := d.focus(ctx, obj, act); err != nil {
			return "", nil, err
		}
	}
	c, err := parseChord("CmdOrCtrl+V")
	if err != nil {
		return "", nil, err
	}
	return fmt.Sprintf("pasted %d chars", len([]rune(text))), nil, d.sendChord(ctx, c)
}
