package restaurant

import (
	"bytes"
	"errors"
	"image"
	_ "image/gif"  // register the GIF decoder for dish photos
	_ "image/jpeg" // register the JPEG decoder for dish photos
	_ "image/png"  // register the PNG decoder for dish photos
	"math"
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/web/device"
)

// This file holds the decisions behind the terminal's pointer, keyboard and
// file interactions as plain functions, so each rule is tested without a
// browser and the screens only wire events to them.

// seatVerdict is the answer to "may this party sit at this table?".
type seatVerdict int

const (
	seatOK    seatVerdict = iota
	seatBusy              // not free, merged into another table or reserved
	seatSmall             // the party is larger than the table's seats
)

// seatCheck decides a drop of a waitlist party onto a table. Unlike the seat
// dialog, which allows two extra chairs, a drop only seats a party the table
// holds without squeezing.
func seatCheck(tb TableView, party int) seatVerdict {
	switch {
	case tb.MergedInto != 0 || tb.Status != pos.Free:
		return seatBusy
	case party > tb.Seats:
		return seatSmall
	}
	return seatOK
}

// shortcutAllowed is the rule every single-key shortcut follows: it stays out
// of the way while a person types, composes text with an input method, or has
// a dialog open.
func shortcutAllowed(editable, composing, dialogOpen bool) bool {
	return !editable && !composing && !dialogOpen
}

// tileRect is a table tile's box on the page, in CSS pixels.
type tileRect struct {
	ID         int
	X, Y, W, H float64
}

func (r tileRect) centre() (float64, float64) { return r.X + r.W/2, r.Y + r.H/2 }

// hitTile returns the tile under a point, or 0 when the point is over none.
func hitTile(rects []tileRect, x, y float64) int {
	for _, r := range rects {
		if x >= r.X && x <= r.X+r.W && y >= r.Y && y <= r.Y+r.H {
			return r.ID
		}
	}
	return 0
}

// neighbour returns the tile an arrow key moves to from cur: the nearest tile
// in that direction, with a sideways miss costing three times a straight one,
// so the arrow follows rows and columns. It returns cur when there is none.
func neighbour(rects []tileRect, cur int, key string) int {
	var from *tileRect
	for i := range rects {
		if rects[i].ID == cur {
			from = &rects[i]
		}
	}
	if from == nil {
		return cur
	}
	cx, cy := from.centre()
	best, bestScore := cur, math.Inf(1)
	for _, r := range rects {
		if r.ID == cur {
			continue
		}
		x, y := r.centre()
		dx, dy := x-cx, y-cy
		var along, across float64
		switch key {
		case "ArrowRight":
			along, across = dx, dy
		case "ArrowLeft":
			along, across = -dx, dy
		case "ArrowDown":
			along, across = dy, dx
		case "ArrowUp":
			along, across = -dy, dx
		default:
			return cur
		}
		if along < 1 {
			continue
		}
		if score := along + 3*math.Abs(across); score < bestScore {
			best, bestScore = r.ID, score
		}
	}
	return best
}

// ---- dish photos ----

// photoLimits caps a dropped dish photo: one file of at most 2 MiB.
var photoLimits = device.FileLimits{MaxFiles: 1, MaxFileSize: 2 << 20}

// photoTypes are the image types the terminal accepts.
var photoTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true}

// Photo refusal reasons, which double as message-key suffixes (photo.no_type ...).
const (
	photoNone  = ""       // the file was accepted
	photoType  = "type"   // not a PNG, JPEG or GIF
	photoSize  = "size"   // over the size limit
	photoMany  = "many"   // more than one file
	photoEmpty = "nofile" // the drop carried no file
	photoRead  = "unreadable"
)

// pickPhoto chooses the dish photo out of what FilesFromDropWith returned and
// says why a drop is refused. A reason other than photoNone means the photo
// must not be applied, even when a file comes back with it. The reasons are a
// file over the size limit, a second file, and a type that is not an image the
// terminal can draw.
func pickPhoto(files []device.File, err error) (device.File, string) {
	reason := photoNone
	var limit *device.FileLimitError
	if errors.As(err, &limit) {
		reason = photoMany
		for _, r := range limit.Rejected {
			if r.Reason == device.RejectTooLarge {
				reason = photoSize
				break
			}
		}
	}
	if len(files) == 0 {
		if reason == photoNone {
			reason = photoEmpty
		}
		return device.File{}, reason
	}
	if !photoTypes[strings.ToLower(files[0].Type)] {
		return device.File{}, photoType
	}
	return files[0], reason
}

// pickInputFile is pickPhoto for the files of a file input, which device.BindFiles
// hands over without the limit check that device.FilesFromDropWith makes for a
// drop, so the same limits are applied here.
func pickInputFile(files []device.File) (device.File, string) {
	if len(files) == 0 {
		return device.File{}, photoEmpty
	}
	f := files[0]
	switch {
	case f.Size > photoLimits.MaxFileSize:
		return device.File{}, photoSize
	case !photoTypes[strings.ToLower(f.Type)]:
		return device.File{}, photoType
	case len(files) > photoLimits.MaxFiles:
		return f, photoMany
	}
	return f, photoNone
}

// checkPhoto reports whether data is a PNG, JPEG or GIF with pixels. It reads
// only the header: the browser decodes and draws the picture itself, through a
// preview URL, so a file it cannot show is refused before it replaces a dish's art.
func checkPhoto(data []byte) error {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return err
	}
	if cfg.Width < 1 || cfg.Height < 1 {
		return errors.New("empty image")
	}
	return nil
}

// ---- pasted lists and the plain-text bill ----

// parsePastedList turns pasted text into list items: one per line, with
// bullets, dashes, numbering and surrounding space removed, and empty lines
// dropped. A single line with commas or semicolons splits at them.
func parsePastedList(s string) []string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(s, "\n")
	if len(lines) == 1 {
		lines = strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' })
	}
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		l = strings.TrimSpace(l)
		l = strings.TrimLeft(l, "-*•·–— \t")
		if i := strings.IndexAny(l, ".)"); i > 0 && i <= 2 && isDigits(l[:i]) {
			l = strings.TrimSpace(l[i+1:])
		}
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// appendNote adds items to a note, separated by commas, never beyond max runes.
func appendNote(note string, items []string, limit int) string {
	if len(items) == 0 {
		return note
	}
	add := strings.Join(items, ", ")
	if note != "" {
		add = note + ", " + add
	}
	if r := []rune(add); len(r) > limit {
		add = string(r[:limit])
	}
	return add
}
