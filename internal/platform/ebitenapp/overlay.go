package ebitenapp

import (
	"image"
	"image/color"
	"math"
	"slices"
	"time"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/nanolathe-gg/nanolathe/formats"
	"github.com/nanolathe-gg/nanolathe/internal/drawlist"
)

// NativeOverlay is a host-owned layer drawn at the display's own pixel size
// above the authored canvas: the map browser's minimap preview keeps its full
// detail at larger windows while the retail menu stays 640×480. While the
// overlay is active the app lays the window out at the device resolution,
// scales the authored canvas into it itself, and hands the overlay the same
// transform, so a logical rectangle lands on its device pixels. A full screen
// supersedes the overlay. The software cursor is presented above the overlay.
type NativeOverlay interface {
	// Active reports whether the overlay owns a layer this frame.
	Active() bool
	// Draw paints the overlay into the device-resolution screen. scale and the
	// offsets are the transform the authored canvas was drawn with.
	Draw(screen *ebiten.Image, scale, offsetX, offsetY float64)
}

// overlayActive reports whether the native overlay draws this frame.
func (a *app) overlayActive() bool {
	return a.options.NativeOverlay != nil && !a.screenActive() && a.options.NativeOverlay.Active()
}

// layoutOverlay lays the window out at the display resolution and records the
// canvas transform, mirroring a full screen's own layout.
func (a *app) layoutOverlay(outsideWidth, outsideHeight int) (int, int) {
	scale := a.screenScale.get(outsideWidth, outsideHeight, time.Now())
	deviceW := max(1, int(float64(outsideWidth)*scale))
	deviceH := max(1, int(float64(outsideHeight)*scale))
	if w, h := a.c.Size(); w > 0 && h > 0 {
		a.overlayScale = math.Min(float64(deviceW)/float64(w), float64(deviceH)/float64(h))
		a.overlayOffsetX = (float64(deviceW) - float64(w)*a.overlayScale) / 2
		a.overlayOffsetY = (float64(deviceH) - float64(h)*a.overlayScale) / 2
	}
	nativeScroll.viewport(deviceW, deviceH, outsideWidth, outsideHeight)
	a.layoutW, a.layoutH = deviceW, deviceH
	return deviceW, deviceH
}

// logicalPointer maps a device-pixel cursor back to the authored canvas while
// the overlay owns the layout.
func (a *app) logicalPointer(x, y int) (int, int) {
	if a.overlayScale <= 0 {
		return x, y
	}
	return int((float64(x) - a.overlayOffsetX) / a.overlayScale), int((float64(y) - a.overlayOffsetY) / a.overlayScale)
}

// drawOverlayCanvas presents the authored canvas into the device-resolution
// screen: the letterbox is filled, the canvas is scaled with the recorded
// transform, followed by the overlay and then the software cursor.
func (a *app) drawOverlayCanvas(screen, img *ebiten.Image, cursor drawlist.Cursor) {
	screen.Fill(color.Black)
	opts := &ebiten.DrawImageOptions{}
	opts.GeoM.Scale(a.overlayScale, a.overlayScale)
	opts.GeoM.Translate(a.overlayOffsetX, a.overlayOffsetY)
	opts.Filter = ebiten.FilterLinear
	screen.DrawImage(img, opts)
	if a.options.NativeOverlay != nil {
		a.options.NativeOverlay.Draw(screen, a.overlayScale, a.overlayOffsetX, a.overlayOffsetY)
	}
	a.drawOverlayCursor(screen, img.Bounds(), cursor)
}

// overlayCursor caches the expanded GAF frame. The ordinary framebuffer
// executors own the cursor everywhere outside a native overlay.
type overlayCursor struct {
	frame   *formats.GAFFrame
	palette [256][4]byte
	image   *ebiten.Image
	pixels  []byte
}

func (a *app) drawOverlayCursor(screen *ebiten.Image, bounds image.Rectangle, cursor drawlist.Cursor) {
	f := cursor.Frame
	if f == nil || f.Width == 0 || f.Height == 0 {
		return
	}
	origin := image.Pt(int(cursor.HotX), int(cursor.HotY))
	size := image.Pt(int(f.Width), int(f.Height))
	rect := (image.Rectangle{Min: origin, Max: origin.Add(size)}).Intersect(bounds)
	if rect.Empty() {
		return
	}
	layer := &a.overlayCursor
	palette := a.c.DisplayPalette()
	if f != layer.frame || palette != layer.palette {
		if layer.image == nil || layer.image.Bounds().Size() != size {
			layer.image = ebiten.NewImage(size.X, size.Y)
		}
		layer.pixels = expandOverlayCursor(layer.pixels, f, palette)
		layer.image.WritePixels(layer.pixels)
		layer.frame, layer.palette = f, palette
	}
	src := layer.image
	if crop := rect.Sub(origin); crop != src.Bounds() {
		src = src.SubImage(crop).(*ebiten.Image)
	}
	opts := &ebiten.DrawImageOptions{Filter: ebiten.FilterLinear}
	opts.GeoM.Scale(a.overlayScale, a.overlayScale)
	opts.GeoM.Translate(a.overlayOffsetX+float64(rect.Min.X)*a.overlayScale,
		a.overlayOffsetY+float64(rect.Min.Y)*a.overlayScale)
	screen.DrawImage(src, opts)
}

func expandOverlayCursor(buf []byte, f *formats.GAFFrame, palette [256][4]byte) []byte {
	size := int(f.Width) * int(f.Height)
	buf = slices.Grow(buf[:0], size*4)[:size*4]
	clear(buf)
	for i, index := range f.Pixels[:min(len(f.Pixels), size)] {
		if i < len(f.Transparent) && f.Transparent[i] {
			continue
		}
		c := palette[index]
		if c[3] == 0 {
			c[3] = 255
		}
		copy(buf[i*4:], c[:])
	}
	return buf
}
