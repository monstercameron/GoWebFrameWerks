//go:build !js || !wasm

package restaurant

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/monstercameron/GoWebFrameWerks/examples/15-restaurant/pos"
	"github.com/monstercameron/GoWebFrameWerks/h"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/web/device"
)

func TestSeatCheck(t *testing.T) {
	free := func(seats int) TableView { return TableView{Table: pos.Table{Status: pos.Free, Seats: seats}} }
	tests := []struct {
		name  string
		tb    TableView
		party int
		want  seatVerdict
	}{
		{"fits exactly", free(4), 4, seatOK},
		{"smaller party", free(4), 2, seatOK},
		{"too small", free(2), 3, seatSmall},
		{"occupied", TableView{Table: pos.Table{Status: pos.Seated, Seats: 6}}, 2, seatBusy},
		{"needs cleaning", TableView{Table: pos.Table{Status: pos.NeedsCleaning, Seats: 6}}, 2, seatBusy},
		{"reserved", TableView{Table: pos.Table{Status: pos.Reserved, Seats: 6}}, 2, seatBusy},
		{"merged away", TableView{Table: pos.Table{Status: pos.Free, Seats: 6, MergedInto: 3}}, 2, seatBusy},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := seatCheck(tc.tb, tc.party); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDropSeatsTheWaitlistParty(t *testing.T) {
	st, hub := newTabs(t)
	w := testStore(t, st, hub).W
	e, err := w.AddWait("Okafor", 3, 10)
	if err != nil {
		t.Fatal(err)
	}
	var small, free pos.Table
	for _, tb := range w.Tables {
		if tb.Status == pos.Free && tb.Seats < 3 && small.ID == 0 {
			small = tb
		}
		if tb.Status == pos.Free && tb.Seats >= 3 && free.ID == 0 {
			free = tb
		}
	}
	if small.ID == 0 || free.ID == 0 {
		t.Skip("the opening evening has no free table of each size")
	}
	if got := seatCheck(TableView{Table: small}, e.Size); got != seatSmall {
		t.Fatalf("small table: got %v, want %v", got, seatSmall)
	}
	if got := seatCheck(TableView{Table: free}, e.Size); got != seatOK {
		t.Fatalf("free table: got %v, want %v", got, seatOK)
	}
	if _, err := w.SeatWait(e.ID, free.ID, "s1"); err != nil {
		t.Fatal(err)
	}
	tb, _ := w.TableByID(free.ID)
	if tb.Status == pos.Free || tb.Covers != 3 {
		t.Errorf("table after the drop: got status %v covers %d, want seated with 3", tb.Status, tb.Covers)
	}
	for _, x := range w.Wait {
		if x.ID == e.ID {
			t.Errorf("party %d is still on the waitlist after it was seated", e.ID)
		}
	}
	if got := seatCheck(TableView{Table: tb}, 1); got != seatBusy {
		t.Errorf("seated table: got %v, want %v", got, seatBusy)
	}
}

func TestShortcutAllowed(t *testing.T) {
	tests := []struct {
		name                         string
		editable, composing, dialogs bool
		want                         bool
	}{
		{"plain page", false, false, false, true},
		{"typing in a field", true, false, false, false},
		{"input method composing", false, true, false, false},
		{"dialog open", false, false, true, false},
		{"typing with a dialog open", true, false, true, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := shortcutAllowed(tc.editable, tc.composing, tc.dialogs); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// fileProvider hands a native event the files a drop carries.
type fileProvider []view.EventFileData

func (p fileProvider) EventFileList() []view.EventFileData { return p }

func dropOf(files ...view.EventFileData) h.Event {
	return h.NewEvent(view.EventData{Type: "drop", RawVal: fileProvider(files)})
}

func TestPickPhoto(t *testing.T) {
	file := func(name, typ string, size int64) view.EventFileData {
		return view.EventFileData{Name: name, Type: typ, Size: size, Data: []byte("x")}
	}
	tests := []struct {
		name   string
		drop   []view.EventFileData
		want   string
		wantFn string
	}{
		{"png", []view.EventFileData{file("a.png", "image/png", 1000)}, photoNone, "a.png"},
		{"jpeg upper case type", []view.EventFileData{file("a.jpg", "IMAGE/JPEG", 1000)}, photoNone, "a.jpg"},
		{"exactly at the limit", []view.EventFileData{file("a.png", "image/png", 2<<20)}, photoNone, "a.png"},
		{"one byte over", []view.EventFileData{file("big.png", "image/png", 2<<20+1)}, photoSize, ""},
		{"a pdf", []view.EventFileData{file("menu.pdf", "application/pdf", 1000)}, photoType, ""},
		{"no type", []view.EventFileData{file("mystery", "", 1000)}, photoType, ""},
		{"nothing dropped", nil, photoEmpty, ""},
		{"two files keep the first", []view.EventFileData{file("a.png", "image/png", 10), file("b.png", "image/png", 10)}, photoMany, "a.png"},
		{"oversize first, small second", []view.EventFileData{file("big.png", "image/png", 3<<20), file("b.png", "image/png", 10)}, photoSize, "b.png"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			files, err := device.FilesFromDropWith(dropOf(tc.drop...), photoLimits)
			f, got := pickPhoto(files, err)
			if got != tc.want {
				t.Errorf("reason: got %q, want %q", got, tc.want)
			}
			if f.Name != tc.wantFn {
				t.Errorf("file: got %q, want %q", f.Name, tc.wantFn)
			}
		})
	}
}

func TestDecodeMosaic(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 28, 28))
	for y := 0; y < 28; y++ {
		for x := 0; x < 28; x++ {
			img.Set(x, y, color.NRGBA{R: 255, A: 255})
			if x >= 14 {
				img.Set(x, y, color.NRGBA{B: 255, A: 255})
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	m, err := decodeMosaic(buf.Bytes(), "split.png")
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Cells[0]; got != "#ff0000" {
		t.Errorf("left cell: got %s, want #ff0000", got)
	}
	if got := m.Cells[mosaicSide-1]; got != "#0000ff" {
		t.Errorf("right cell: got %s, want #0000ff", got)
	}
	if _, err := decodeMosaic([]byte("not an image"), "x"); err == nil {
		t.Error("got no error for bytes that are not an image, want one")
	}
}

func TestNeighbourAndHit(t *testing.T) {
	// Two rows of three tiles, 100 wide and 50 tall, with the middle of row two missing.
	rects := []tileRect{
		{1, 0, 0, 100, 50}, {2, 110, 0, 100, 50}, {3, 220, 0, 100, 50},
		{4, 0, 60, 100, 50}, {6, 220, 60, 100, 50},
	}
	tests := []struct {
		name string
		cur  int
		key  string
		want int
	}{
		{"right along a row", 1, "ArrowRight", 2},
		{"left along a row", 3, "ArrowLeft", 2},
		{"down a column", 1, "ArrowDown", 4},
		{"up a column", 6, "ArrowUp", 3},
		{"right skips the gap", 4, "ArrowRight", 6},
		{"edge stays put", 1, "ArrowLeft", 1},
		{"top edge stays put", 2, "ArrowUp", 2},
		{"other keys do nothing", 1, "a", 1},
		{"unknown tile", 99, "ArrowRight", 99},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := neighbour(rects, tc.cur, tc.key); got != tc.want {
				t.Errorf("got %d, want %d", got, tc.want)
			}
		})
	}
	if got := hitTile(rects, 150, 20); got != 2 {
		t.Errorf("hit inside: got %d, want 2", got)
	}
	if got := hitTile(rects, 150, 55); got != 0 {
		t.Errorf("hit in the gutter: got %d, want 0", got)
	}
}

func TestParsePastedList(t *testing.T) {
	tests := []struct {
		name, in string
		want     []string
	}{
		{"bullets", "- no nuts\n* extra napkins\n• high chair", []string{"no nuts", "extra napkins", "high chair"}},
		{"numbers", "1. soup\n2) bread\r\n3. wine", []string{"soup", "bread", "wine"}},
		{"commas", "soup, bread; wine", []string{"soup", "bread", "wine"}},
		{"blank lines", "\n a \n\n b \n", []string{"a", "b"}},
		{"empty", "  ", []string{}},
		{"a figure is not numbering", "12 oysters", []string{"12 oysters"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := parsePastedList(tc.in)
			if len(got) != len(tc.want) {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("item %d: got %q, want %q", i, got[i], tc.want[i])
				}
			}
		})
	}
	if got := appendNote("hi", []string{"a", "b"}, 6); got != "hi, a," {
		t.Errorf("appendNote at the limit: got %q, want %q", got, "hi, a,")
	}
}

func TestPickInputFile(t *testing.T) {
	png := device.NewMemoryFile("a.png", "image/png", []byte{1})
	big := device.NewMemoryFile("big.png", "image/png", make([]byte, photoLimits.MaxFileSize+1))
	txt := device.NewMemoryFile("a.txt", "text/plain", []byte{1})
	for _, tc := range []struct {
		name  string
		files []device.File
		want  string
	}{
		{"none", nil, photoEmpty},
		{"png", []device.File{png}, photoNone},
		{"too big", []device.File{big}, photoSize},
		{"wrong type", []device.File{txt}, photoType},
		{"several keep the first", []device.File{png, png}, photoMany},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, got := pickInputFile(tc.files); got != tc.want {
				t.Errorf("pickInputFile reason = %q, want %q", got, tc.want)
			}
		})
	}
}
