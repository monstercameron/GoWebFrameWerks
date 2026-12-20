package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	_ "image/gif"  // register the decoders image.Decode needs for a dropped picture
	_ "image/jpeg" // see above
	_ "image/png"  // see above
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/monstercameron/GoWebFrameWerks/anim"
	"github.com/monstercameron/GoWebFrameWerks/app"
	"github.com/monstercameron/GoWebFrameWerks/css"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/rx"
	"github.com/monstercameron/GoWebFrameWerks/web/device"
	"github.com/monstercameron/GoWebFrameWerks/web/observers"
)

// -----------------------------------------------------------------------------
// Demo 15: input and gestures. Pointer capture with a drag spring, wheel and
// keyboard zoom, file drop and paste, IME-safe text entry, and the window and
// tab events that need no element at all.
// -----------------------------------------------------------------------------

var (
	gTrackStyle   = sx("position: relative; height: 56px; border: 1px solid var(--fw-border-strong); border-radius: 28px; background: var(--fw-surface-alt); touch-action: none; user-select: none; box-shadow: inset 0 2px 5px rgba(20, 26, 30, 0.12)")
	gRailStyle    = sx("position: absolute; top: 3px; bottom: 3px; left: 3px; right: 53px")
	gDetentsStyle = sx("position: absolute; top: 0; bottom: 0; left: 27px; right: 29px; pointer-events: none")
	gDetentStyle  = sx("position: absolute; top: 50%; width: 2px; height: 26px; margin: -13px 0 0 -1px; background: var(--fw-fg-soft)")
	gTickStyle    = sx("position: absolute; bottom: 7px; width: 1px; height: 7px; margin-left: -0.5px; background: var(--fw-steel)")
	gTickTopStyle = sx("position: absolute; top: 7px; width: 1px; height: 7px; margin-left: -0.5px; background: var(--fw-steel)")
	gTickMidStyle = sx("height: 11px", gTickStyle)
	gHandleStyle  = sx("position: absolute; top: 0; bottom: 0; left: var(--x, 0%); width: 48px; border-radius: 24px; background: var(--fw-fg); color: var(--fw-bg); display: grid; place-items: center; cursor: grab; touch-action: none; font-size: 1rem; letter-spacing: 0.08em; border: 2px solid var(--fw-bg); box-shadow: 0 0 0 1px var(--fw-fg), 0 2px 6px rgba(20, 26, 30, 0.3)",
		focusRing, attr(`[data-dragging="true"]`, "cursor: grabbing; box-shadow: 0 0 0 1px var(--fw-fg), 0 6px 16px rgba(20, 26, 30, 0.34)"), motionOK("transition: box-shadow 140ms ease"))
	gReadRowStyle = sx("display: flex; align-items: flex-end; justify-content: space-between; gap: 1rem; flex-wrap: wrap")
	gCapStyle     = sx("font-family: var(--fw-font-code); font-size: 0.6875rem; letter-spacing: 0.12em; text-transform: uppercase; color: var(--fw-muted)")
	gValueStyle   = sx("font-size: 2.25rem; font-weight: 600; line-height: 1; min-width: 4.4ch; display: inline-block", tNum)
	gUnitStyle    = sx("font-size: 0.875rem; color: var(--fw-muted); margin-inline-start: 0.2rem; font-family: var(--fw-font-code)")
	gLabelsStyle  = sx("position: relative; height: 2.6rem; margin: 0.15rem 29px 0 27px")
	gLabelStyle   = sx("position: absolute; top: 0; transform: translateX(-50%); display: flex; flex-direction: column; align-items: center; gap: 0.1rem; color: var(--fw-muted); white-space: nowrap",
		attr(`[data-active="true"]`, "color: var(--fw-fg)"), motionOK("transition: color 140ms ease"))
	gStatsStyle     = sx("display: grid; grid-template-columns: repeat(auto-fit, minmax(5.5rem, 1fr)); gap: 0.6rem; padding-top: 0.7rem; border-top: 1px solid var(--fw-border)")
	gStatStyle      = sx("font-size: 0.875rem; font-weight: 600", tNum)
	gLabelNumStyle  = sx("font-size: 0.8125rem; font-weight: 600", tNum)
	gLabelNameStyle = sx("font-family: var(--fw-font-code); font-size: 0.625rem; letter-spacing: 0.14em; text-transform: uppercase")
	gLabelDotStyle  = sx("width: 6px; height: 6px; border-radius: 50%; background: var(--fw-border-strong)", attr(`[data-active="true"]`, "background: var(--fw-blue)"))

	gViewStyle = sx("position: relative; width: 100%; aspect-ratio: 2 / 1; overflow: hidden; overscroll-behavior: contain; border: 1px solid var(--fw-border-strong); border-radius: 4px; cursor: zoom-in; touch-action: none; background-color: var(--fw-surface-alt); background-image: linear-gradient(var(--fw-border) 1px, transparent 1px), linear-gradient(90deg, var(--fw-border) 1px, transparent 1px); background-size: 16px 16px", focusRing)
	gChipStyle = sx("position: absolute; padding: 0.15rem 0.45rem; background: var(--fw-bg); border: 1px solid var(--fw-border-strong); border-radius: 3px; font-size: 0.75rem; color: var(--fw-fg); pointer-events: none", tNum)
	gZoomChip  = sx("top: 0.5rem; left: 0.5rem", gChipStyle)
	gScaleBox  = sx("position: absolute; left: 0.5rem; bottom: 0.5rem; display: flex; flex-direction: column; gap: 2px; padding: 0.2rem 0.4rem 0.25rem; background: var(--fw-bg); border: 1px solid var(--fw-border-strong); border-radius: 3px; font-size: 0.6875rem; color: var(--fw-fg-soft); pointer-events: none", tNum)
	gScaleBar  = sx("width: var(--sb, 10%); min-width: 12px; height: 5px; border: 1.5px solid var(--fw-fg); border-top: none")
	gMiniStyle = sx("position: absolute; right: 0.5rem; top: 0.5rem; width: 18%; min-width: 64px; aspect-ratio: 2 / 1; background: var(--fw-bg); border: 1px solid var(--fw-border-strong); border-radius: 3px; pointer-events: none; overflow: hidden")

	gDropStyle = sx("display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 0.3rem; min-height: 124px; padding: 1rem; text-align: center; border: 2px dashed var(--fw-border-strong); border-radius: 4px; background: var(--fw-surface-alt); color: var(--fw-fg-soft); font-size: 0.875rem; cursor: copy",
		focusRing, attr(`[data-over="true"]`, "border-color: var(--fw-blue); background: var(--fw-accent-tint); color: var(--fw-fg)"), motionOK("transition: background-color 140ms ease, border-color 140ms ease"))
	gCardsStyle    = sx("display: flex; flex-direction: column; gap: 0.5rem")
	gFileStyle     = sx("display: grid; grid-template-columns: 88px minmax(0, 1fr); gap: 0.8rem; align-items: center; padding: 0.55rem; border: 1px solid var(--fw-border); border-radius: 4px; background: var(--fw-bg)")
	gBadFileStyle  = sx("border-color: var(--fw-red); background: var(--fw-rose-tint)", gFileStyle)
	gFrameStyle    = sx("width: 88px; height: 66px; display: grid; place-items: center; background: var(--fw-surface-alt); border: 1px solid var(--fw-border-strong); border-radius: 3px; padding: 4px; overflow: hidden; box-shadow: inset 0 0 0 2px var(--fw-bg)")
	gPicStyle      = sx("display: block; width: 100%; height: 100%")
	gNameRowStyle  = sx("display: flex; align-items: center; justify-content: space-between; gap: 0.5rem; min-width: 0")
	gNameStyle     = sx("min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-weight: 600")
	gMetaStyle     = sx("display: flex; flex-wrap: wrap; gap: 0.2rem 0.6rem; font-size: 0.8125rem; color: var(--fw-muted)", tNum)
	gStateStyle    = sx("flex-shrink: 0; font-size: 0.6875rem; letter-spacing: 0.1em; text-transform: uppercase; padding: 0.05rem 0.4rem", badgeEmeraldStyle)
	gBadStateStyle = sx("background: var(--fw-rose-tint); color: var(--fw-rose-hi)", gStateStyle)
	gWhyStyle      = sx("font-size: 0.8125rem; font-weight: 600; color: var(--fw-rose-hi)")
	gSnipStyle     = sx("margin: 0.15rem 0 0; padding: 0.25rem 0.5rem; border-inline-start: 2px solid var(--fw-steel); font-family: var(--fw-font-code); font-size: 0.75rem; color: var(--fw-fg-soft); white-space: pre-wrap; overflow-wrap: anywhere; max-height: 3.6em; overflow: hidden")
)

// rejectedFile is a file the limits turned away, kept to show a clear card.
type rejectedFile struct {
	ID         int
	Name, Type string
	Size       int64
	Why        string
}

// droppedFile is one file that came in by drop or paste. Name, Type and Size
// come from the event at once; the preview is filled in after the bytes are read.
type droppedFile struct {
	ID         int
	Name, Type string
	Size       int64
	State      string
	Text       string
	Cols, Rows int
	Pix        string
}

// dropLimits is the cap FilesFromDropWith enforces. A rejected file is named
// with its reason, never dropped silently.
var dropLimits = device.FileLimits{MaxFiles: 4, MaxFileSize: 1 << 20, MaxTotalSize: 2 << 20}

// gestureHint is one detent of the spring slider.
var detentNames = []string{"Left detent", "Centre detent", "Right detent"}

func nearestDetent(p float64) int {
	switch {
	case p < 25:
		return 0
	case p < 75:
		return 1
	}
	return 2
}

func renderDemo15Gestures(ctx context.Context) h.Node {
	visible := h.ActivityVisible(ctx)
	sheet := rx.New(false)
	partRef := &h.ElRef{}
	rootRef := &h.ElRef{}

	// ---- 1. Pointer capture and a drag spring ------------------------------
	snaps := []float64{0, 50, 100}
	ds := anim.NewDragSpring(ctx, 0, anim.DragConfig{Min: 0, Max: 100, HasBounds: true, RubberBand: 0.3, SnapPoints: snaps, Spring: anim.SpringBouncy, VelocityProjection: 0.25})
	railRef, handleRef := &h.ElRef{}, &h.ElRef{}
	dragging := rx.New(false)
	grabbed := 0
	toPct := func(x float64) float64 {
		if w := railRef.BoundingRect().Width; w > 0 {
			return x / w * 100
		}
		return 0
	}
	onDown := func(e h.Event) {
		if !e.IsPrimaryButton() || dragging.Peek() {
			return
		}
		grabbed = e.PointerID()
		handleRef.SetPointerCapture(grabbed)
		dragging.Set(true)
		ds.Start(toPct(e.ClientX()), time.Now())
	}
	onMove := func(e h.Event) {
		if dragging.Peek() && e.PointerID() == grabbed {
			ds.Move(toPct(e.ClientX()), time.Now())
		}
	}
	onUp := func(e h.Event) {
		if !dragging.Peek() || e.PointerID() != grabbed {
			return
		}
		handleRef.ReleasePointerCapture(grabbed)
		dragging.Set(false)
		ds.End()
	}
	stepDetent := func(dir int) {
		i := nearestDetent(ds.Position(rx.Untracked())) + dir
		ds.SnapTo(snaps[max(0, min(len(snaps)-1, i))])
	}
	// Graduations: a tick every 5%, longer at the quarters, and a tall mark at each detent.
	detentMarks := make([]h.Item, 0, 3*21+len(snaps)+1)
	detentMarks = append(detentMarks, gDetentsStyle)
	for p := 0; p <= 100; p += 5 {
		cls := gTickStyle
		if p%25 == 0 {
			cls = gTickMidStyle
		}
		at := "left: " + strconv.Itoa(p) + "%"
		detentMarks = append(detentMarks, h.Div(sx(at, cls)), h.Div(sx(at, gTickTopStyle)))
	}
	for _, p := range snaps {
		detentMarks = append(detentMarks, h.Div(sx("left: "+strconv.Itoa(int(p))+"%", gDetentStyle), h.Attr("data-at", strconv.Itoa(int(p)))))
	}
	labelNames := []string{"Left", "Centre", "Right"}
	labels := make([]h.Item, 0, len(snaps)+1)
	labels = append(labels, gLabelsStyle, h.Aria("hidden", "true"))
	for i, p := range snaps {
		labels = append(labels, h.Div(sx("left: "+strconv.Itoa(int(p))+"%", gLabelStyle),
			h.BindAttr("data-active", func(t *rx.Track) string { return strconv.FormatBool(nearestDetent(ds.Position(t)) == i) }),
			h.Span(gLabelDotStyle, h.BindAttr("data-active", func(t *rx.Track) string { return strconv.FormatBool(nearestDetent(ds.Position(t)) == i) })),
			h.Span(gLabelNumStyle, h.T(strconv.Itoa(int(p)))),
			h.Span(gLabelNameStyle, h.T(labelNames[i]))))
	}
	dragPlate := plate("Drag with a spring", "The handle takes the pointer with ElRef.SetPointerCapture, so the drag follows you outside it. anim.NewDragSpring rubber-bands past the ends and settles on the nearest detent with your release velocity.",
		h.Div(gReadRowStyle,
			h.Div(colTightStyle,
				h.Span(gCapStyle, h.T("Position")),
				h.Div(h.Span(gValueStyle, h.TestID("g-drag-value"), text(func(t *rx.Track) string { return padValue(ds.Position(t)) })), h.Span(gUnitStyle, h.T("%")))),
			h.Span(badgeEmeraldStyle, css.When(dragging.Get, badgeAmberStyle), text(func(t *rx.Track) string {
				if dragging.Get(t) {
					return "Dragging"
				}
				return "Settled"
			}))),
		h.Div(gTrackStyle,
			h.Div(detentMarks...),
			h.Div(gRailStyle, h.Ref(railRef), css.BindPercent("--x", ds.Position),
				h.Div(gHandleStyle, h.Ref(handleRef), h.TestID("g-handle"), h.TabIndex(0), h.Role("slider"), h.Aria("label", "Detent slider"),
					h.Aria("valuemin", "0"), h.Aria("valuemax", "100"),
					h.BindAttr("aria-valuenow", func(t *rx.Track) string { return strconv.Itoa(int(math.Round(ds.Position(t)))) }),
					h.BindAttr("aria-valuetext", func(t *rx.Track) string { return detentNames[nearestDetent(ds.Position(t))] }),
					h.BindAttr("data-dragging", func(t *rx.Track) string { return strconv.FormatBool(dragging.Get(t)) }),
					h.OnPointerDown(onDown), h.OnPointerMove(onMove), h.OnPointerUp(onUp), h.OnPointerCancel(onUp),
					h.OnKeyDown(func(e h.Event) {
						switch e.Key() {
						case "ArrowRight", "ArrowUp":
							stepDetent(1)
						case "ArrowLeft", "ArrowDown":
							stepDetent(-1)
						case "Home":
							ds.SnapTo(snaps[0])
						case "End":
							ds.SnapTo(snaps[len(snaps)-1])
						default:
							return
						}
						e.PreventDefault()
					}),
					h.T("↔")))),
		h.Div(labels...),
		h.Div(gStatsStyle,
			h.Div(colTightStyle, h.Span(gCapStyle, h.T("Spring")), h.Span(gStatStyle, h.T("Bouncy"))),
			h.Div(colTightStyle, h.Span(gCapStyle, h.T("Rubber band")), h.Span(gStatStyle, h.T("0.30"))),
			h.Div(colTightStyle, h.Span(gCapStyle, h.T("Projection")), h.Span(gStatStyle, h.T("0.25"))),
			h.Div(colTightStyle, h.Span(gCapStyle, h.T("Detents")), h.Span(gStatStyle, h.T("0 / 50 / 100")))),
		h.P(statusStyle, h.TestID("g-drag-status"), h.Role("status"), text(func(t *rx.Track) string {
			state := "settled on"
			if dragging.Get(t) {
				state = "dragging near"
			}
			return "Position " + strconv.Itoa(int(math.Round(ds.Position(t)))) + ", " + state + " the " + strings.ToLower(detentNames[nearestDetent(ds.Position(t))]) + ". Arrow keys step between detents."
		})),
	)

	// ---- 2. Wheel and keyboard zoom ----------------------------------------
	// The view is the drawing's viewBox. A zoom keeps one drawing point under one
	// place in the view (the pointer for the wheel, the centre for the keys), so
	// the spring animates the zoom about that anchor.
	zoom := rx.New(1.0)
	zoomSpring := anim.NewSpringSignal(ctx, anim.SpringSnappy, zoom.Get)
	anchor := rx.New(zoomAnchor{px: drawW / 2, py: drawH / 2, fx: 0.5, fy: 0.5})
	viewRef := &h.ElRef{}
	zoomAt := func(fx, fy, target float64) {
		ox, oy, w, hh := viewWindow(zoomSpring.Get(rx.Untracked()), anchor.Peek())
		anchor.Set(zoomAnchor{px: ox + fx*w, py: oy + fy*hh, fx: fx, fy: fy})
		zoom.Set(math.Max(0.5, math.Min(8, target)))
	}
	box := func(t *rx.Track) (ox, oy, w, hh float64) { return viewWindow(zoomSpring.Get(t), anchor.Get(t)) }
	drawing := h.Svg(append([]h.Item{aDrawing, h.Attr("preserveAspectRatio", "xMidYMid meet"),
		h.BindAttr("viewBox", func(t *rx.Track) string {
			ox, oy, w, hh := box(t)
			return num(ox) + " " + num(oy) + " " + num(w) + " " + num(hh)
		})}, shaftDrawing()...)...)
	zoomPlate := plate("Wheel to zoom", "h.OnWheel turns the wheel into a scale about the pointer while overscroll-behavior keeps the page still; h.OnKeyDown takes + - and 0 about the centre and h.OnDblClick resets. The zoom runs through a spring, and reduced motion lands on the value at once.",
		h.Div(gViewStyle, h.Ref(viewRef), h.TestID("g-zoom"), h.TabIndex(0), h.Role("img"), h.Aria("label", "Zoomable dimensioned drawing of a turned shaft"),
			h.OnWheel(func(e h.Event) {
				r := viewRef.BoundingRect()
				fx, fy := 0.5, 0.5
				if r.Width > 0 && r.Height > 0 {
					fx, fy = math.Max(0, math.Min(1, (e.ClientX()-r.Left)/r.Width)), math.Max(0, math.Min(1, (e.ClientY()-r.Top)/r.Height))
				}
				zoomAt(fx, fy, zoom.Peek()*math.Exp(-e.DeltaY()*0.0016))
			}),
			h.OnDblClick(func(h.Event) { zoomAt(0.5, 0.5, 1) }),
			h.OnKeyDown(func(e h.Event) {
				switch e.Key() {
				case "+", "=":
					zoomAt(0.5, 0.5, zoom.Peek()*1.25)
				case "-", "_":
					zoomAt(0.5, 0.5, zoom.Peek()/1.25)
				case "0":
					zoomAt(0.5, 0.5, 1)
				default:
					return
				}
				e.PreventDefault()
			}),
			drawing,
			h.Span(gZoomChip, text(func(t *rx.Track) string { return "ZOOM " + strconv.FormatFloat(zoomSpring.Get(t), 'f', 2, 64) + "×" })),
			h.Div(gScaleBox, css.BindProp("--sb", func(t *rx.Track) string {
				_, pct := scaleBar(zoomSpring.Get(t))
				return strconv.FormatFloat(pct, 'f', 2, 64) + "%"
			}),
				h.Span(text(func(t *rx.Track) string { mm, _ := scaleBar(zoomSpring.Get(t)); return trimFloat(mm) + " mm" })),
				h.Div(gScaleBar)),
			h.Div(gMiniStyle,
				h.Svg(h.Attr("viewBox", "0 0 400 200"), aDrawing, h.Aria("hidden", "true"),
					shaftMini(),
					h.SVGRect(aMiniView,
						h.BindAttr("x", func(t *rx.Track) string { ox, _, _, _ := box(t); return num(ox) }),
						h.BindAttr("y", func(t *rx.Track) string { _, oy, _, _ := box(t); return num(oy) }),
						h.BindAttr("width", func(t *rx.Track) string { _, _, w, _ := box(t); return num(w) }),
						h.BindAttr("height", func(t *rx.Track) string { _, _, _, hh := box(t); return num(hh) }))))),
		h.Div(rowBetweenStyle,
			h.Span(tNum, h.TestID("g-zoom-value"), text(func(t *rx.Track) string { return strconv.FormatFloat(zoom.Get(t), 'f', 2, 64) + "×" })),
			h.Span(mutedStyle, h.T("Wheel zooms at the pointer. + - 0 zoom about the centre. Double-click resets."))),
	)

	// ---- 3. Drop or paste a file -------------------------------------------
	files := rx.NewKeyedList([]droppedFile{}, func(f droppedFile) int { return f.ID })
	turnedAway := rx.NewKeyedList([]rejectedFile{}, func(f rejectedFile) int { return f.ID })
	nextFile := 0
	over := rx.New(false)
	depth := 0
	dropNote := rx.New("Drop files here, or focus the box and paste one.")
	intake := func(e h.Event) {
		seen := e.Files()
		accepted, err := device.FilesFromDropWith(e, dropLimits)
		if len(seen) == 0 {
			if txt := e.DataText(); txt != "" {
				dropNote.Set("Pasted " + strconv.Itoa(len([]rune(txt))) + " characters of text. There was no file in it.")
			}
			return
		}
		note := strconv.Itoa(len(accepted)) + " of " + strconv.Itoa(len(seen)) + " accepted."
		var lim *device.FileLimitError
		turnedAway.Clear()
		if errors.As(err, &lim) {
			parts := make([]string, 0, len(lim.Rejected))
			for _, r := range lim.Rejected {
				parts = append(parts, r.File.Name+" ("+rejectText(r.Reason)+")")
				nextFile++
				turnedAway.Append(rejectedFile{ID: nextFile, Name: r.File.Name, Type: orUnknown(r.File.Type), Size: r.File.Size, Why: rejectText(r.Reason)})
			}
			note += " Rejected: " + strings.Join(parts, ", ") + "."
		}
		dropNote.Set(note)
		for _, f := range accepted {
			nextFile++
			id := nextFile
			files.Append(droppedFile{ID: id, Name: f.Name, Type: orUnknown(f.Type), Size: f.Size, State: "reading"})
			f := f
			// The bytes are read after the handler returns: the browser forbids
			// reading them inside it.
			app.Go(ctx, func(c context.Context) {
				b, rerr := f.Bytes(c)
				files.UpdateKey(id, func(d *droppedFile) {
					if rerr != nil {
						d.State = "unreadable"
						return
					}
					fillPreview(d, b)
				})
			})
		}
	}
	dropPlate := plate("Drop or paste a file", "OnDragEnter, OnDragOver and OnDrop take a drop; OnPaste takes a pasted image. Event.Files() names each file at once, and device.FilesFromDropWith reads them within a size limit.",
		h.Div(gDropStyle, h.TestID("g-drop"), h.TabIndex(0), h.Role("group"), h.Aria("label", "File drop zone. Paste a file here, or drop one."),
			h.BindAttr("data-over", func(t *rx.Track) string { return strconv.FormatBool(over.Get(t)) }),
			h.OnDragEnter(func(h.Event) { depth++; over.Set(true) }, h.Prevent()),
			h.OnDragOver(func(e h.Event) { setDropEffect(e, "copy") }, h.Prevent()),
			h.OnDragLeave(func(h.Event) {
				if depth--; depth <= 0 {
					depth = 0
					over.Set(false)
				}
			}),
			h.OnDrop(func(e h.Event) { depth = 0; over.Set(false); intake(e) }, h.Prevent()),
			h.OnPaste(func(e h.Event) { intake(e) }),
			trayIcon(),
			el("strong", strongStyle, "Drop files here"),
			el("span", mutedStyle, "up to 4 files, 1 MB each, 2 MB together")),
		h.P(statusStyle, h.TestID("g-drop-note"), h.Role("status"), text(dropNote.Get)),
		h.Div(gCardsStyle,
			flipList(turnedAway, siteFlipOpts, func(_ context.Context, item rx.Read[rejectedFile], _ rx.Read[int]) h.Node {
				f := item.Peek()
				kind, ext := fileKind(f.Name, f.Type)
				return h.Div(gBadFileStyle, h.TestID("g-rejected"), h.Role("alert"),
					h.Div(gFrameStyle, fileIcon(kind, ext, true)),
					h.Div(colTightStyle,
						h.Div(gNameRowStyle, h.Span(gNameStyle, h.Attr("title", f.Name), h.T(f.Name)), h.Span(gBadStateStyle, h.T("Rejected"))),
						h.Span(gWhyStyle, h.T("Not added: "+f.Why)),
						h.Span(gMetaStyle, h.Span(h.T(f.Type)), h.Span(h.T(formatBytes(f.Size))))))
			}),
			flipList(files, siteFlipOpts, func(_ context.Context, item rx.Read[droppedFile], _ rx.Read[int]) h.Node {
				f := func(t *rx.Track) droppedFile { return item.Get(t) }
				kind, ext := fileKind(item.Peek().Name, item.Peek().Type)
				return h.Div(gFileStyle, h.TestID("g-file"),
					h.Div(gFrameStyle,
						h.If(func(t *rx.Track) bool { return f(t).Cols > 0 }, func(context.Context) h.Node { return mosaicSVG(f(rx.Untracked())) }),
						h.If(func(t *rx.Track) bool { return f(t).Cols == 0 }, func(context.Context) h.Node { return fileIcon(kind, ext, false) })),
					h.Div(colTightStyle,
						h.Div(gNameRowStyle,
							h.Span(gNameStyle, h.Attr("title", item.Peek().Name), h.T(item.Peek().Name)),
							h.Span(gStateStyle, css.When(func(t *rx.Track) bool { s := f(t).State; return s != "image" && s != "text" }, badgeAmberStyle),
								text(func(t *rx.Track) string { return f(t).State }))),
						h.Span(gMetaStyle, h.Span(text(func(t *rx.Track) string { return f(t).Type })), h.Span(text(func(t *rx.Track) string { return formatBytes(f(t).Size) }))),
						h.If(func(t *rx.Track) bool { return f(t).Text != "" }, func(context.Context) h.Node {
							return h.Pre(gSnipStyle, text(func(t *rx.Track) string { return f(t).Text }))
						})))
			})),
	)

	// ---- 4. Text entry that survives an IME --------------------------------
	part := rx.New("")
	composing := rx.New(false)
	composeText := rx.New("")
	inputNote := rx.New("Letters, digits and hyphens only. Paste is cleaned up, and an IME can compose freely.")
	selNote := rx.New("Caret at 0")
	inserts := rx.New(0)
	refreshSel := func() {
		sel, ok := partRef.Selection()
		switch {
		case !ok:
			selNote.Set("No selection")
		case sel.Start == sel.End:
			selNote.Set("Caret at " + strconv.Itoa(sel.Start))
		default:
			selNote.Set("Selected " + strconv.Itoa(sel.End-sel.Start) + " characters, " + strconv.Itoa(sel.Start) + " to " + strconv.Itoa(sel.End))
		}
	}
	textPlate := plate("Text that survives an IME", "OnBeforeInput refuses characters before they land, but never while a composition is running. OnPaste cleans pasted text, OnCopy counts, and OnSelectionChange reads the range through ElRef.Selection.",
		field("Part number", h.Input(inputDarkStyle, h.Ref(partRef), h.TestID("g-part"), h.Type("text"), h.Aria("label", "Part number"), h.Attr("autocomplete", "off"), h.Attr("spellcheck", "false"),
			h.BindValue(part),
			h.OnBeforeInput(func(e h.Event) {
				data, _ := beforeInputData(e)
				if composing.Peek() || e.IsComposing() || data == "" {
					return
				}
				if bad := firstBadRune(data); bad != 0 {
					e.PreventDefault()
					inputNote.Set("Blocked “" + string(bad) + "”: a part number takes letters, digits and hyphens.")
					return
				}
				inserts.Update(func(n int) int { return n + 1 })
			}),
			h.OnCompositionStart(func(h.Event) { composing.Set(true); composeText.Set("") }),
			h.OnCompositionUpdate(func(e h.Event) { composeText.Set(e.Value()) }),
			h.OnCompositionEnd(func(h.Event) {
				composing.Set(false)
				inputNote.Set("Composition committed. It was never filtered.")
			}),
			h.OnPaste(func(e h.Event) {
				clean := cleanPart(e.DataText())
				if clean == "" {
					return
				}
				e.PreventDefault()
				v := part.Peek()
				sel, ok := partRef.Selection()
				if !ok || sel.Start > len(v) || sel.End > len(v) {
					sel = h.TextSelection{Start: len(v), End: len(v)}
				}
				part.Set(v[:sel.Start] + clean + v[sel.End:])
				inputNote.Set("Pasted and cleaned: " + strconv.Itoa(len(clean)) + " characters kept.")
			}),
			h.OnCopy(func(h.Event) {
				if sel, ok := partRef.Selection(); ok && sel.End > sel.Start {
					inputNote.Set("Copied " + strconv.Itoa(sel.End-sel.Start) + " characters.")
				}
			}),
			h.OnSelectionChange(func(h.Event) { refreshSel() }),
			h.OnKeyUp(func(h.Event) { refreshSel() }),
			h.OnDocument("selectionchange", func(h.Event) {
				if partRef.IsConnected() {
					refreshSel()
				}
			}),
		)),
		h.P(statusStyle, h.TestID("g-part-note"), h.Role("status"), text(inputNote.Get)),
		h.Div(rowBetweenStyle,
			h.Span(tNum, h.TestID("g-selection"), text(selNote.Get)),
			h.Span(mutedStyle, h.TestID("g-composing"), text(func(t *rx.Track) string {
				if composing.Get(t) {
					return "Composing “" + composeText.Get(t) + "”"
				}
				return "Accepted " + strconv.Itoa(inserts.Get(t)) + " insertions"
			}))),
	)

	// ---- 5. Window and tab events -------------------------------------------
	pageVisible := observers.PageVisibility(ctx)
	resizes := rx.New(0)
	panelW := rx.New(0.0)
	tabChanges := rx.New(0)
	lastTab := rx.New("never changed")
	windowPlate := plate("Window and tab", "h.OnWindow(\"resize\") and h.OnDocument(\"visibilitychange\") attach to the browser itself and are removed with the demo. Resize this window, or switch tabs and come back.",
		h.Div(rowBetweenStyle,
			h.Span(tNum, h.TestID("g-width"), text(func(t *rx.Track) string {
				w := panelW.Get(t)
				size := "Wide"
				if w < 700 {
					size = "Narrow"
				} else if w < 1000 {
					size = "Medium"
				}
				return size + ", " + strconv.Itoa(int(w)) + " px"
			})),
			h.Span(mutedStyle, h.TestID("g-resizes"), text(func(t *rx.Track) string { return strconv.Itoa(resizes.Get(t)) + " resizes seen" }))),
		h.Div(rowBetweenStyle,
			h.Span(badgeEmeraldStyle, css.When(func(t *rx.Track) bool { return !pageVisible(t) }, badgeAmberStyle),
				h.TestID("g-visible"), text(func(t *rx.Track) string {
					if pageVisible(t) {
						return "Tab visible"
					}
					return "Tab hidden"
				})),
			h.Span(mutedStyle, h.TestID("g-tabs"), text(func(t *rx.Track) string { return strconv.Itoa(tabChanges.Get(t)) + " changes, " + lastTab.Get(t) }))),
	)

	return h.Div(studioGridStyle, h.Ref(rootRef), h.TestID("demo15"),
		h.OnWindow("resize", func(h.Event) {
			resizes.Update(func(n int) int { return n + 1 })
			panelW.Set(rootRef.BoundingRect().Width)
		}, h.Throttle(60*time.Millisecond)),
		h.OnDocument("visibilitychange", func(h.Event) {
			tabChanges.Update(func(n int) int { return n + 1 })
			lastTab.Set("last at " + time.Now().Format("15:04:05"))
		}),
		h.OnMount(func(_ context.Context, el *h.ElRef) { panelW.Set(el.BoundingRect().Width) }),
		shortcutOn(visible, "/", func() { partRef.Focus() }),
		shortcutOn(visible, "?", func() { sheet.Update(func(v bool) bool { return !v }) }),
		h.Div(hintRowFullStyle,
			kbdHint(ctx, "/", "focus the part number"),
			kbdHint(ctx, "?", "keyboard shortcuts"),
			kbdHint(ctx, "Arrow keys", "move the slider"),
			shortcutsButton(ctx, sheet)),
		dragPlate, zoomPlate, dropPlate, textPlate, windowPlate,
		shortcutSheet(ctx, sheet, visible, "Input and gestures", []shortcutEntry{
			{"/", "Focus the part number"}, {"?", "Show or hide this sheet"}, {"Escape", "Close this sheet"},
			{"ArrowLeft", "Previous detent"}, {"ArrowRight", "Next detent"}, {"+ - 0", "Zoom the grid"}}),
	)
}

// zoomAnchor pins drawing point (px, py) to the fraction (fx, fy) of the view.
type zoomAnchor struct{ px, py, fx, fy float64 }

// viewWindow is the part of the drawing a zoom shows: its origin and size in
// drawing units. Zoomed in, the window stays on the sheet; zoomed out, the
// sheet sits in the middle of the view.
func viewWindow(z float64, a zoomAnchor) (ox, oy, w, hh float64) {
	w, hh = drawW/z, drawH/z
	return clampOrigin(a.px-a.fx*w, w, drawW), clampOrigin(a.py-a.fy*hh, hh, drawH), w, hh
}

func clampOrigin(o, size, total float64) float64 {
	if size >= total {
		return (total - size) / 2
	}
	return math.Max(0, math.Min(total-size, o))
}

// scaleBar picks the round length in mm whose bar fits the view at zoom z, and
// its width as a percentage of the view (the drawing is 200 mm across).
func scaleBar(z float64) (mm, pct float64) {
	for _, m := range []float64{100, 50, 20, 10, 5, 2, 1, 0.5, 0.2, 0.1} {
		if p := m / 200 * 100 * z; p <= 24 {
			return m, p
		}
	}
	return 0.1, 0.1 / 2 * z
}

// padValue writes a position as a fixed-width instrument reading, 050.0.
func padValue(v float64) string {
	s := strconv.FormatFloat(math.Abs(v), 'f', 1, 64)
	for len(s) < 5 {
		s = "0" + s
	}
	if v < -0.05 {
		return "-" + s
	}
	return s
}

func rejectText(r device.RejectReason) string {
	switch r {
	case device.RejectTooLarge:
		return "over 1 MB"
	case device.RejectTooMany:
		return "more than 4 files"
	case device.RejectTotalTooLarge:
		return "over 2 MB together"
	}
	return string(r)
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown type"
	}
	return s
}

// firstBadRune returns the first rune a part number may not hold, or 0.
func firstBadRune(s string) rune {
	for _, r := range s {
		if !partRune(r) {
			return r
		}
	}
	return 0
}

func partRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-'
}

// cleanPart keeps the runes a part number may hold, upper-cased.
func cleanPart(s string) string {
	var b strings.Builder
	for _, r := range s {
		if partRune(r) {
			b.WriteRune(r)
		}
	}
	return strings.ToUpper(b.String())
}

// fillPreview turns the bytes of a dropped file into a preview: a pixel
// mosaic for a picture, the first characters for text, nothing for the rest.
func fillPreview(d *droppedFile, b []byte) {
	switch {
	case strings.HasPrefix(d.Type, "image/"):
		if cols, rows, pix, ok := mosaic(b); ok {
			d.Cols, d.Rows, d.Pix, d.State = cols, rows, pix, "image"
			return
		}
		d.State = "no preview"
	case strings.HasPrefix(d.Type, "text/") || strings.HasSuffix(d.Name, ".csv") || strings.HasSuffix(d.Name, ".json"):
		s := strings.TrimSpace(string(b[:min(len(b), 240)]))
		d.Text, d.State = strings.ToValidUTF8(s, "•"), "text"
	default:
		d.State = "no preview"
	}
}

const mosaicCols = 36

// mosaic averages a picture into a small grid of colours. The sanitizer keeps
// data: and blob: addresses out of img elements, so the preview is drawn from
// the decoded pixels instead.
func mosaic(b []byte) (cols, rows int, pix string, ok bool) {
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return 0, 0, "", false
	}
	bd := img.Bounds()
	w, hgt := bd.Dx(), bd.Dy()
	if w <= 0 || hgt <= 0 {
		return 0, 0, "", false
	}
	cols = mosaicCols
	rows = max(1, min(mosaicCols, int(math.Round(float64(hgt)*float64(cols)/float64(w)))))
	buf := make([]byte, 0, cols*rows*3)
	for cy := 0; cy < rows; cy++ {
		y0, y1 := bd.Min.Y+cy*hgt/rows, bd.Min.Y+(cy+1)*hgt/rows
		for cx := 0; cx < cols; cx++ {
			x0, x1 := bd.Min.X+cx*w/cols, bd.Min.X+(cx+1)*w/cols
			var r, g, bl, n uint64
			for y := y0; y < max(y1, y0+1); y++ {
				for x := x0; x < max(x1, x0+1); x++ {
					cr, cg, cb, _ := img.At(x, y).RGBA()
					r, g, bl, n = r+uint64(cr>>8), g+uint64(cg>>8), bl+uint64(cb>>8), n+1
				}
			}
			buf = append(buf, byte(r/n), byte(g/n), byte(bl/n))
		}
	}
	return cols, rows, string(buf), true
}

// mosaicSVG draws the grid as one rectangle per cell.
func mosaicSVG(d droppedFile) h.Node {
	cells := make([]h.Item, 0, d.Cols*d.Rows+4)
	cells = append(cells, h.Attr("viewBox", "0 0 "+strconv.Itoa(d.Cols)+" "+strconv.Itoa(d.Rows)), aDrawing,
		h.Attr("preserveAspectRatio", "xMidYMid meet"), h.Attr("shape-rendering", "crispEdges"), h.Aria("hidden", "true"))
	for i := 0; i+2 < len(d.Pix); i += 3 {
		n := i / 3
		cells = append(cells, h.Elem("rect",
			h.Attr("x", strconv.Itoa(n%d.Cols)), h.Attr("y", strconv.Itoa(n/d.Cols)), h.Attr("width", "1"), h.Attr("height", "1"),
			h.Attr("fill", "rgb("+strconv.Itoa(int(d.Pix[i]))+" "+strconv.Itoa(int(d.Pix[i+1]))+" "+strconv.Itoa(int(d.Pix[i+2]))+")")))
	}
	return h.Elem("svg", cells...)
}
