package client

import (
	"encoding/binary"
	"time"

	"github.com/nanolathe-gg/nanolathe/internal/drawlist"
	"github.com/nanolathe-gg/nanolathe/internal/frame"
	"github.com/nanolathe-gg/nanolathe/internal/render"
	"github.com/nanolathe-gg/nanolathe/internal/visibility"
)

// SetFrameTiming enables the +fps overlay's presentation-only blend timer.
// Call after JoinPreRecord so a worker cannot read this flag concurrently.
func (c *Client) SetFrameTiming(enabled bool) {
	if c != nil {
		if c.frameTiming != enabled {
			c.blendNanos = 0
		}
		c.frameTiming = enabled
	}
}

// FrameBlendNanos is the last completed record's frame interpolation time.
// Call after JoinPreRecord when the record ran on the pipeline worker.
func (c *Client) FrameBlendNanos() int64 {
	if c == nil {
		return 0
	}
	return c.blendNanos
}

// visibilityGridSize validates a published mask before a projected cell is
// used. A malformed publication cannot be interpreted as visible data [03
// §3.1][03 §5.4].
func visibilityGridSize(w, h int32, length int) (int, bool) {
	if w <= 0 || h <= 0 {
		return 0, false
	}
	n := int64(w) * int64(h)
	maxInt := int64(^uint(0) >> 1)
	if n <= 0 || n > maxInt || int(n) != length {
		return 0, false
	}
	return int(n), true
}

// projectileVisible is the one-point projectile gate from the immutable
// local-player coverage grid [03 §3.2][03 §5.4]. The published mode selects
// current byte coverage or the history word mask; an invalid/missing source
// rejects the projectile rather than exposing it.
// The frame path supplies the committed local-player slot explicitly.
func projectileVisible(v frame.VisibilityView, localPlayer uint8) func(frame.ProjectileView) bool {
	mode := uint8(0)
	if v.CoverageBytes {
		mode = ProjectileVisibilityModeBytes
	}
	return func(p frame.ProjectileView) bool {
		// The local player table has exactly ten usable slots [03 §3.1].
		// Keep the wrapper's contract narrower than the generic uint16 mask
		// helper, which also serves contexts that address reserved bits.
		if localPlayer >= 10 {
			return false
		}
		return ProjectileVisible(v, p, mode, localPlayer)
	}
}

// unitVisibleForFrame is the enemy-visibility predicate for the painter [03 §3.2] C8.
// Own units always pass (owner bypass) [03 §3.2] step1; invalid visibility
// rejects foreign units; otherwise it delegates to SnapshotVisible, preserving
// the hidden/cloaked early-out before the selected visibility source.
func unitVisibleForFrame(frame *frame.Frame, u frame.UnitView, viewer uint8) bool {
	if frame == nil {
		return false
	}
	if viewer >= 10 {
		return false
	}
	if u.Owner == viewer {
		return true
	}
	if !frame.Visibility.Valid {
		return false
	}
	return SnapshotVisible(frame, u, viewer)
}

// Frame draws one frame from the currently committed tick; it never mutates
// simulation state and never interpolates between publications (I6).
//
// Framebuffer path:
//  1. Compose into own []uint8 indexed framebuffer at logical size.
//  2. Convert every indexed pixel through Logical→Base (C7). GUI semantic
//     colors are translated before they are written by the menu layer; image
//     bytes are never treated as GUIPAL source colors.
//  3. The backend (backend_ebiten.go) uploads the RGBA bytes and presents them.
func (c *Client) Frame() {
	c.classicFrame(false)
}

// PresentBelowCursor returns the Classic surface and its detached cursor for
// composition around a native-resolution overlay. Like Present, its pixels
// are borrowed until the next frame.
func (c *Client) PresentBelowCursor() ([]byte, drawlist.Cursor) {
	if c == nil {
		return nil, drawlist.Cursor{}
	}
	cursor := c.classicFrame(true)
	return c.rgba, cursor
}

func (c *Client) classicFrame(detachCursor bool) drawlist.Cursor {
	if c == nil {
		return drawlist.Cursor{}
	}
	// The recording pass fills c.list with the whole frame — Clear, all draws,
	// Cursor, Expand — without touching c.indexed. The single classic Replay is
	// where every byte is finally written and where indexed pixels become RGBA at
	// present time (C7). This is the only place indexed pixels become RGBA, so
	// palette animation stays possible in later phases
	// (docs/DESIGN_GPU_RENDERER.md §2.2, C-G1, C-G8).
	wasRecordingGeometry := c.recordModelGeometry
	wasGeometryOnly := c.geometryOnlyModels
	c.recordModelGeometry = false
	c.geometryOnlyModels = false
	c.recordFrame()
	c.recordModelGeometry = wasRecordingGeometry
	c.geometryOnlyModels = wasGeometryOnly
	var cursor drawlist.Cursor
	if detachCursor {
		cursor = c.list.TakeCursor()
	}
	c.list.Replay(c.classicSink())
	return cursor
}

// recordFrame advances presentation and runs the committed-frame recording pass
// — the shared front half of both executors — leaving c.list holding the frame
// in record order (Clear, all draws, Cursor, Expand) and c.indexed untouched.
// It is record-only: no byte is written until a Sink replays the list, so the
// classic and modern executors record identically and diverge only at replay
// (docs/DESIGN_GPU_RENDERER.md §2.2, §2.4, C-G1).
func (c *Client) recordFrame() {
	if c == nil {
		return
	}
	c.BeginPresentationFrame()
	c.recordFrameNoAudio()
}

// TickPresentationAudio is the once-per-presented-frame audio step: the camera
// viewport update and the queue drain [03 §8.3] C18. It is separated from the
// recording pass so the record/submit pipeline can keep it on the game
// goroutine and on its present cadence while the recording itself runs ahead
// (docs/DESIGN_GPU_RENDERER.md §13.10). Presentation-only; uses the CRT stream
// [03 §8.3] C19 [I4]; never touches Sim RNG.
//
// Reading the presentation frame moved into recordFrameNoAudio with the rest of
// the recording: neither the viewport update nor the drain consults it — the
// first reads the camera and the terrain, the second the committed buffer — so
// the pass composes exactly the frame it composed when the blend was resolved
// first.
func (c *Client) TickPresentationAudio() {
	if c == nil {
		return
	}
	// Keep audio viewport in sync with camera for positional pan/attenuation [03 §8.3].
	if c.cam != nil {
		c.UpdateAudioViewportFromCamera()
	}
	c.TickAudio()
}

// recordFrameNoAudio is the recording pass on its own — everything recordFrame
// does after the host presentation advance. The pipeline's pre-record worker
// runs exactly this (§13.10).
func (c *Client) recordFrameNoAudio() {
	if c == nil {
		return
	}
	// The recorder reads the committed frame, or — when the Enhanced path has
	// enabled interpolation and a previous committed tick exists — the blended
	// view of the two most recent committed ticks. Classic and `--shot` never
	// enable it, so they still record exactly the committed tick
	// (docs/DESIGN_GPU_RENDERER.md §13.5) [I6].
	var blendStarted time.Time
	if c.frameTiming {
		blendStarted = time.Now()
	}
	// ENDMSN replaces the battle picture. Its UI needs the frozen committed
	// result, so avoid blending a large final battle that will not be drawn.
	committed := c.committedFrame()
	cur := committed
	if !c.screenOnly(committed) {
		cur = c.presentationFrame()
	}
	ok := cur != nil
	// blending is true when presentationFrame returned the interpolator's view
	// rather than the committed frame itself.
	blending := ok && cur != committed
	if c.frameTiming {
		c.blendNanos = 0
		if blending {
			c.blendNanos = int64(time.Since(blendStarted))
		}
	}

	// C9: read the committed frame only; intermediate ticks are not drawn
	// (PLAN_03 C15). A paused simulation simply presents the same frame.
	// composeIndexed records the clear and every world/interface draw without
	// touching c.indexed; drawCursor records the software cursor after them, so it
	// sits above world, HUD and modal overlays [07 §8]; the expansion marker is
	// recorded last (docs/DESIGN_GPU_RENDERER.md §2.2, C-G1, C-G8).
	//
	// The camera origin is blended for exactly the length of this recording and
	// put back immediately after, so the audio viewport above, hit testing,
	// orders and the next step all see the origin the 30 Hz step left
	// (docs/DESIGN_GPU_RENDERER.md §13.5) [I6].
	blendedCamera := false
	if blending {
		blendedCamera = c.beginCameraBlend()
	}
	c.composeIndexed(cur, ok)
	if c.pausedLayer != pausedWorldLayer {
		c.drawCursor()
	}
	c.list.RecordExpand()
	c.endCameraBlend(blendedCamera)
}

// RecordFrame records one committed frame and returns the frame's draw list for
// the modern (GPU) executor to replay through its own Sink
// (docs/DESIGN_GPU_RENDERER.md §2.4, C-G1). It advances presentation and records
// as Frame does, without classic Replay, so c.indexed is left untouched: the
// modern path never composes bytes, it expands the recorded list on the device.
//
// The returned list is same-frame use only. Its backing arrays are reused by the
// next RecordFrame or Frame (c.list.Reset), so the caller must replay it before
// the next frame is recorded and must not retain it (ComposeFrameSnapshot's
// List.Clone owns its arrays, cameras and classic model planes).
func (c *Client) RecordFrame() *drawlist.List {
	if c == nil {
		return nil
	}
	c.BeginPresentationFrame()
	return c.RecordModernFrame()
}

// RecordModernFrame omits the presentation advance. It is the recording pass
// the record/submit pipeline drives, on the game goroutine when the frame must
// be recorded synchronously and on the pipeline goroutine when it runs ahead
// (docs/DESIGN_GPU_RENDERER.md §13.10). A caller that uses it owns the presentation
// cadence itself and must call BeginPresentationFrame once per presented frame.
func (c *Client) RecordModernFrame() *drawlist.List {
	if c == nil {
		return nil
	}
	wasRecordingGeometry := c.recordModelGeometry
	wasGeometryOnly := c.geometryOnlyModels
	wasParallel := c.parallelRecord
	c.recordModelGeometry = true
	c.geometryOnlyModels = true
	// The two-stage unit record is the modern recorder's geometry lane only
	// (docs/DESIGN_GPU_RENDERER.md §13.9). Frame's classic replay leaves it off.
	c.parallelRecord = true
	c.recordFrameNoAudio()
	c.recordModelGeometry = wasRecordingGeometry
	c.geometryOnlyModels = wasGeometryOnly
	c.parallelRecord = wasParallel
	return &c.list
}

// composeIndexed runs the one concrete committed-frame ordering and leaves the
// indexed surface ready for cursor and palette presentation [03 §1][I6].
func (c *Client) composeIndexed(cur *frame.Frame, ok bool) {
	if c == nil {
		return
	}
	// Reset the draw list before recording so it holds exactly this frame's
	// commands after drawCommittedFrame records them; the emit helpers record only
	// and the caller replays the list once (WU-1.8). Reset before the surface-size
	// guard so a degenerate surface, which skips drawCommittedFrame, leaves an
	// empty list rather than replaying the previous frame's commands.
	c.list.Reset()
	c.cursorPinned = false
	c.effectStats = EffectDrawStats{}
	c.stripStats = StripDrawStats{}
	c.modelScratch.reset()
	c.modelScratch.active = true
	c.modelFrameSerial++
	defer func() { c.modelScratch.active = false }()
	// Retained model-local bodies are client presentation state. Prune them at
	// the composed-frame boundary from the immutable publication, so an old
	// unit cannot retain an image after it leaves the published live set [I6].
	if c.pausedLayer != pausedForegroundLayer {
		c.pruneCachedModelBodies(cur)
	}
	// The point arena backs this frame's Points batches; it is truncated in
	// lockstep with the list so a batch recorded as a sub-slice of it lines up
	// with fresh data and no batch survives into the next frame (WU-1.8).
	c.pointArena = c.pointArena[:0]
	c.surfaceArena = c.surfaceArena[:0]
	if len(c.indexed) != c.width*c.height {
		return
	}
	c.selectionChrome = c.selectionChrome[:0]
	c.drawCommittedFrame(cur, ok)
}

// selectionChrome is the frame's record of which units the two unit passes
// actually presented, in paint order. It no longer carries a draw of its own:
// the health bar it used to feed is now the label walk of [03 R-FX-01 §6],
// which runs before the fog composite and derives its own geometry.
type selectionChrome struct {
	view    frame.UnitView
	screenX int32
	screenY int32
}

func (c *Client) drawTerrainPrep() {
	if c == nil || len(c.indexed) != c.width*c.height {
		return
	}
	recW, recH := c.recordExtent()
	if c.cam != nil && c.terrain != nil {
		// OriginX/OriginY describe the record from the shell viewport origin 0,0
		// (a tile at world pixel px lands at px-camX): the classic sink projects
		// through Cam, and a later unit's GPU sink uses these fields instead.
		// Scale and Detail are the detail view's operands: the record carries the
		// scale it was projected at and the 2x tile set when one is installed, so
		// an executor that cannot reach client state builds the same picture
		// (DESIGN_GPU_RENDERER §14.2, §14.3).
		t := drawlist.Terrain{
			Water:   c.waterSurfaceMetadata(),
			Terrain: c.terrain,
			Cam:     c.cam,
			OriginX: c.cam.X,
			OriginY: c.cam.Z,
			DstW:    int32(recW),
			DstH:    int32(recH),
			Scale:   c.viewScale(),
			Detail:  c.detailTiles(),
		}
		// The strategic view offers the map at the density it is seen
		// (DESIGN_GPU_RENDERER §16.15).
		if c.strategicLayersApply() {
			t.Level = strategicTerrainLevel(c.liveZoom())
		}
		c.emitTerrain(t)
	}
	// A frontend without terrain remains the cleared indexed surface. Retail
	// does not define a synthetic gradient fallback [I9].
}

// waterSurfaceMetadata records the authored Enhanced water phase (GPU design
// §26.1). Raw wind remains committed; only its visual response is filtered [I6].
// With every water switch off (§30) no phase is recorded, so no water pass
// opens in the executor and water-motion history stays empty. Any water
// switch records the phase, because every water treatment reads it. Land wash
// alone enables the shared wet/dry mask with no phase or motion history.
func (c *Client) waterSurfaceMetadata() drawlist.WaterSurface {
	if c == nil || !c.enhanced || (!c.effects.WaterPhase() && !c.effects.HovercraftLandWash) || c.strategicView() || c.buffer == nil {
		return drawlist.WaterSurface{}
	}
	cur := c.committedFrame()
	if cur == nil {
		return drawlist.WaterSurface{}
	}
	// Dry wash needs the static wet/dry mask, without observing dynamic water
	// history when all water treatments are off (§26.3, §30).
	if !c.effects.WaterPhase() {
		return drawlist.WaterSurface{Enabled: true}
	}
	if !c.observesInOrder() {
		c.observeWaterMotion(cur)
	}
	water := drawlist.WaterSurface{
		Enabled: true, Tick: cur.Tick,
		WindHeading: cur.Wind.Heading, WindStrength: cur.Wind.Strength,
	}
	if c.interpolation {
		// Reuse the recording's resolved fraction. Sampling again could move
		// the phase within one record; the host holds this fraction on pause.
		// Non-interpolated captures retain their exact committed tick [I6].
		water.Fraction16 = c.tickFraction16
	}
	st := &c.waterMotion
	water.DriftX, water.DriftZ, water.Energy = st.x, st.z, st.energy
	water.TidalDriftX, water.TidalDriftZ = st.tidalX, st.tidalZ
	if c.interpolation {
		f := float32(water.Fraction16) / 65536
		water.DriftX = st.prevX + (st.x-st.prevX)*f
		water.DriftZ = st.prevZ + (st.z-st.prevZ)*f
		water.Energy = st.prevEnergy + (st.energy-st.prevEnergy)*f
		water.TidalDriftX = st.prevTidalX + (st.tidalX-st.prevTidalX)*f
		water.TidalDriftZ = st.prevTidalZ + (st.tidalZ-st.prevTidalZ)*f
	}
	return water
}

func (c *Client) drawInterface(cur *frame.Frame) {
	if c == nil || len(c.indexed) != c.width*c.height {
		return
	}
	resources := c.displayedResources
	if c.recordNextResources {
		resources = c.nextDisplayedResources()
	}
	presented := UIFrame{Committed: cur, Resources: resources}
	// The battle composer owns the column, including paused frames. Menus
	// and briefings have no committed battle frame; ENDMSN owns a separate
	// result surface after the battle ends [07 R-HUD-03 §14.3].
	c.messageColumnPending = cur != nil && !cur.Result.Ended
	if c.uiStage != nil {
		c.uiStage.DrawUI(c, presented)
	}
	// A stage that composes no battle windows leaves the column to this
	// fallback, above its pixels.
	c.DrawMessageColumn()
	if overlay, ok := c.uiStage.(UIOverlayStage); ok {
		overlay.DrawUIOverlay(c, presented)
	}
}

func (c *Client) drawProjectiles(cur *frame.Frame) {
	if c == nil || cur == nil || c.cam == nil || len(cur.Projectiles) == 0 {
		return
	}
	// Below the strategic cut projectiles are not recorded at all, and there is
	// no projectile marker: a shot is an event, not a thing on the map
	// (DESIGN_GPU_RENDERER §16.10, §16.11).
	if c.strategicView() {
		return
	}
	// Sprite families use authored metadata; the generated lens supplies its
	// own inclusive viewport admission and ordered abort [03 R-FX-01 §4].
	c.DrawProjectileViews(cur.Projectiles, cur.Tick, projectileVisible(cur.Visibility, cur.ViewingPlayer), func(frame.ProjectileView) bool { return true }, c.projectileDispatchOptions())
}

func (c *Client) drawEffects(cur *frame.Frame) {
	if c == nil || cur == nil || c.cam == nil {
		return
	}
	// Strip 6 is the construction/reclaim barrier. The event route remains for
	// unrelated consumers; nanolathe pixels themselves come from the committed
	// strip particles which follow it at this barrier [03 §1][03 §5.5][I6].
	c.drawStripSlot(cur, int8(frame.StripBeam))
}

// fogFillSolid, fogFillGray and fogFillChecker are the fog composite's three
// direct writers. Their rectangle is already clipped to the surface by the
// caller: x0 and y0 are inclusive, x1 and y1 exclusive.
//
// Each takes the row as a slice rather than indexing the framebuffer per pixel,
// so a full-screen fog composite pays one bounds check per row instead of one
// per pixel. That is the whole of the difference — the pixels covered and the
// bytes written are the ones the per-pixel walk wrote [03 §3.3].
//
// They are methods rather than inline loops so the test that compares them
// against that per-pixel walk drives the composer's own code instead of a copy
// of it that can drift.
func (c *Client) fogFillSolid(x0, y0, x1, y1 int32) {
	w := c.width
	for py := y0; py < y1; py++ {
		base := int(py) * w
		row := c.indexed[base+int(x0) : base+int(x1)]
		for i := range row {
			row[i] = render.FogDarkPaletteIndex
		}
	}
}

// fogFillGray remaps what is already on the surface through the GRAY TABLE. The
// table is addressed through a pointer so its 256 bytes are not copied out of
// the palette on every pixel.
func (c *Client) fogFillGray(x0, y0, x1, y1 int32) {
	if c.pal == nil {
		return
	}
	w := c.width
	gray := &c.pal.Gray
	for py := y0; py < y1; py++ {
		base := int(py) * w
		row := c.indexed[base+int(x0) : base+int(x1)]
		for i := range row {
			row[i] = gray[row[i]]
		}
	}
}

// fogFillChecker writes the dark index at the checker positions of
// [R-RR16-A §2]: screen column x and row y are written when
// (x + y + parity) & 1 == 0.
//
// The row is stepped two columns at a time from the first column that satisfies
// that test instead of testing every column. Column x0+i is written when
// (x0 + i + py + parity) & 1 == 0, so the run starts at i = 0 when
// (x0 + py + parity) is already even and at i = 1 otherwise. The phase is taken
// from the absolute screen column x0, not from the offset inside the row, so
// abutting fog cells share one continuous checker rather than restarting it at
// every cell boundary.
func (c *Client) fogFillChecker(x0, y0, x1, y1, parity int32) {
	w := c.width
	for py := y0; py < y1; py++ {
		base := int(py) * w
		row := c.indexed[base+int(x0) : base+int(x1)]
		first := 0
		if (x0+py+parity)&1 != 0 {
			first = 1
		}
		for i := first; i < len(row); i += 2 {
			row[i] = render.FogDarkPaletteIndex
		}
	}
}

func (c *Client) drawFog(cur *frame.Frame) {
	ok := cur != nil
	if len(c.indexed) != c.width*c.height {
		return
	}
	// The fog window is the RECORD extent, not the framebuffer: the ops are
	// built in record space and the modern executor shrinks them on the way in
	// (DESIGN_GPU_RENDERER §16.3). At a rest factor the two are the same number.
	w, h := c.recordExtent()
	// Fog presentation [03 §3.3] C13 — reads snapshot fog cache copied from visibility.Service.Fog() each tick (I6).
	// The cache is presentation-only and never writes sim state. Fog uses hard 32-pixel tiles [03 §3.3][03 §3.3].
	if ok && cur != nil && cur.Fog.Valid && c.cam != nil {
		if _, valid0 := visibilityGridSize(cur.Fog.W, cur.Fog.H, len(cur.Fog.Ch0)); !valid0 {
			return
		}
		if _, valid1 := visibilityGridSize(cur.Fog.W, cur.Fog.H, len(cur.Fog.Ch1)); !valid1 {
			return
		}
		unchanged := c.fogCache != nil && cur.Fog.Source != 0 && cur.Fog.Version != 0 && c.fogSource == cur.Fog.Source && c.fogVersion == cur.Fog.Version
		if c.fogCache == nil {
			c.fogCache = visibility.NewFogCacheFromChannelsAt(cur.Fog.W, cur.Fog.H, cur.Fog.OriginX, cur.Fog.OriginZ, cur.Fog.Ch0, cur.Fog.Ch1)
			c.fogVersion = cur.Fog.Version
			c.fogSource = cur.Fog.Source
		} else if !unchanged && !c.fogCache.ReplaceChannelsAt(cur.Fog.W, cur.Fog.H, cur.Fog.OriginX, cur.Fog.OriginZ, cur.Fog.Ch0, cur.Fog.Ch1) {
			return
		} else if !unchanged {
			c.fogVersion = cur.Fog.Version
			c.fogSource = cur.Fog.Source
		}
		c.ensureFogGAF()
		// The window is the composed surface, which is what the per-operation
		// clip below measures against, expanded by authored fog leaf extents
		// so an offscreen cell can still paint its overhang [03 R-RR16-A §3].
		c.fogOps = render.BuildFogOpsWindowWithArtInto(c.fogOps, c.fogCache, c.cam, int32(w), int32(h), c.pal, c.ditheredFog, c.fogGray, c.fogBlack)
		// The op-list execution — the per-op clip, the three fog fills and the
		// fog GAF blit — moved to classicSink.Fog; building the ops stays here. The
		// resolved fog GAF variant families ride the record so an executor that
		// cannot reach the client's fog cache (the GPU executor) resolves the same
		// frame the classic sink does; the classic sink ignores them [03 §3.3].
		c.emitFog(drawlist.Fog{Ops: c.fogOps, Gray: c.fogGray, Black: c.fogBlack})
	}
	// No world stage has work outside the explicit adapters above.
}

// drawSelectionStage emits the drag-selection rectangle, which the composer
// draws after the fog presentation together with the rest of the interface
// work [03 §1].
//
// Correction: this comment previously said the stage "emits unit selection and
// health chrome after fog" and that health pixels had to stay "visible above
// the fog overlay as required by the frame contract". No frame contract
// requires that. [03 §1] item 9 puts the unit labels — the health bar and the
// group digit — between the strip-8 and strip-9 walks, and item 10 puts fog
// after all ten strips, so retail's bars are drawn *under* the fog composite,
// not over it. The bar this stage used to draw was invented besides: it took
// its geometry from the footprint box, drew for any owner, and gated on
// "selected or damaged". It is deleted; [03 R-FX-01 §6]'s raster replaces it
// in drawUnitLabels, at the barrier the composer actually uses.
//
// The per-unit footprint quad is not part of this stage either: it belongs to
// the unit's own depth slot in the world pass, before the fog composite
// [03 R-WATER-01 §1].
func (c *Client) drawSelectionStage() {
	if c == nil {
		return
	}
	c.drawSelectionDrag()
}

// convertIndexedToRGBA converts the indexed framebuffer to RGBA at present
// time only. The indexed framebuffer contains active PALETTE.PAL indices:
// GAF, PCX, TNT, FNT, and direct primitive writers all follow the same route.
// GUI semantic colors are resolved through the logical→physical map by the
// caller before FNT/primitives write, and "no GUI lookup is performed again
// during indexed-to-RGB presentation" [03 §4.3][07 "Retail palette contract"].
//
// It runs over every pixel of the screen on every presented frame, so the
// per-pixel work is what matters: four separately bounds-checked byte stores
// plus an alpha re-read and test. The palette is 256 entries, so folding the
// opaque-alpha rule into a packed lookup built once per call turns the inner
// loop into a single 32-bit store while writing exactly the same bytes. The
// table is rebuilt per call rather than cached, so a palette swap needs no
// invalidation and 256 iterations cost nothing against a full screen.
func (c *Client) convertIndexedToRGBA() {
	if len(c.indexed)*4 != len(c.rgba) {
		return
	}
	// Little-endian packing puts byte 0 (red) in the low bits, so the packed
	// store lands the four components in the order the explicit stores did.
	var lut [256]uint32
	for i := range lut {
		e := c.base[i]
		// Ensure opaque; PALETTE.PAL's fourth byte is reserved zero.
		a := e[3]
		if a == 0 {
			a = 255
		}
		lut[i] = uint32(e[0]) | uint32(e[1])<<8 | uint32(e[2])<<16 | uint32(a)<<24
	}
	// Four source pixels are packed into two 64-bit stores per iteration, with
	// both slices walked rather than indexed, so the loop halves the store count
	// and drops the bounds check and the index multiply from every pixel. Under
	// little-endian packing a 64-bit store of a | b<<32 lays down exactly the
	// bytes the two 32-bit stores did, in the same order; the tail runs the
	// single-pixel form for a surface whose pixel count is not a multiple of
	// four. This is the only full-screen pass on every presented frame, so it is
	// worth the shape.
	dst := c.rgba
	src := c.indexed
	for len(src) >= 4 && len(dst) >= 16 {
		binary.LittleEndian.PutUint64(dst[0:8:8], uint64(lut[src[0]])|uint64(lut[src[1]])<<32)
		binary.LittleEndian.PutUint64(dst[8:16:16], uint64(lut[src[2]])|uint64(lut[src[3]])<<32)
		src = src[4:]
		dst = dst[16:]
	}
	for i, idx := range src {
		binary.LittleEndian.PutUint32(dst[i*4:i*4+4:i*4+4], lut[idx])
	}
}
