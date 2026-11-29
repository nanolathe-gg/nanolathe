package ebitenapp

import (
	"bytes"
	"testing"

	"github.com/nanolathe-gg/nanolathe/formats"
)

// The device-pixel cursor maps back onto the authored canvas through the same
// transform the canvas was scaled with, so pointer input stays in logical
// pixels while the native overlay owns the layout.
func TestLogicalPointerMapsDeviceCursorToCanvas(t *testing.T) {
	a := &app{overlayScale: 2, overlayOffsetX: 40, overlayOffsetY: 20}
	if x, y := a.logicalPointer(40+2*100, 20+2*50); x != 100 || y != 50 {
		t.Fatalf("logical = %d,%d", x, y)
	}
	// Without an overlay the cursor passes through untouched.
	plain := &app{}
	if x, y := plain.logicalPointer(123, 45); x != 123 || y != 45 {
		t.Fatalf("passthrough = %d,%d", x, y)
	}
}

func TestOverlayCursorPaletteExpansionKeepsTransparentPixels(t *testing.T) {
	f := &formats.GAFFrame{
		Width: 2, Height: 2,
		Pixels: []byte{7, 8, 9}, Transparent: []bool{false, true},
	}
	pal := [256][4]byte{7: {31, 37, 41, 0}, 8: {255, 255, 255, 255}, 9: {45, 47, 49, 255}}
	scratch := bytes.Repeat([]byte{255}, 16)
	want := []byte{31, 37, 41, 255, 0, 0, 0, 0, 45, 47, 49, 255, 0, 0, 0, 0}
	if got := expandOverlayCursor(scratch, f, pal); !bytes.Equal(got, want) {
		t.Fatalf("cursor pixels = %v, want %v", got, want)
	}
}
