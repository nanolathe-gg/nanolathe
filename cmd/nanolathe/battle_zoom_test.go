package main

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/camera"
	"github.com/nanolathe-gg/nanolathe/internal/gameplay"
	"github.com/nanolathe-gg/nanolathe/internal/input"
	"github.com/nanolathe-gg/nanolathe/internal/modlibrary"
	"github.com/nanolathe-gg/nanolathe/internal/session"
	"github.com/nanolathe-gg/nanolathe/internal/settings"
	"github.com/nanolathe-gg/nanolathe/internal/ui"
)

func TestBattleCameraModeBoundary(t *testing.T) {
	for _, mode := range []gameplay.Mode{gameplay.Modern, gameplay.Community39, gameplay.Strict31} {
		for _, zoom := range []int{settings.ZoomDefault, settings.ZoomSmooth, settings.ZoomStepped, settings.ZoomNone} {
			for _, overview := range []int{settings.OverviewZoom, settings.OverviewMegamap} {
				b := zoomTestBattle()
				b.sess = &session.Session{Gameplay: mode}
				p := settings.DefaultPresentation()
				p.ZoomStyle, p.Overview = zoom, overview
				b.hostPresentation = &p
				b.syncCameraControls()
				mega := overview == settings.OverviewMegamap && mode != gameplay.Modern
				want := battleZoomSmooth
				switch {
				case mode == gameplay.Strict31 && zoom == settings.ZoomDefault:
					want = battleZoomLegacy
				case mega:
					want = battleZoomDisabled
				case zoom == settings.ZoomStepped:
					want = battleZoomStepped
				case zoom == settings.ZoomNone:
					want = battleZoomNone
				}
				if b.cameraControlStyle() != want || b.megamapMode() != mega || b.cam.ViewportZoomFloor == want.modern() {
					t.Fatalf("mode=%s zoom=%d overview=%d: style=%d megamap=%v viewport floor=%v", mode, zoom, overview, b.cameraControlStyle(), b.megamapMode(), b.cam.ViewportZoomFloor)
				}
			}
		}
	}
}

// The content's gameplay floor does not select its presentation controls.
// Escalation declares no camera preference; ProTA recommends its separate
// megamap (DESIGN_INTERFACE_HUD_INPUT §3.15, DESIGN_MODS_MUTATORS §4.2).
func TestCommunityContentCameraPreferences(t *testing.T) {
	for _, tc := range []struct {
		dir     string
		megamap bool
	}{{"escalation-10.2.0", false}, {"prota-4.8", true}} {
		t.Run(tc.dir, func(t *testing.T) {
			meta, err := modlibrary.ReadConfigFile(shippedConfigPath(t, tc.dir))
			if err != nil {
				t.Fatal(err)
			}
			file := settings.Defaults()
			if err := meta.Config.ApplySettings(&file); err != nil {
				t.Fatal(err)
			}
			b := zoomTestBattle()
			b.sess = &session.Session{Gameplay: meta.Config.Rules.Gameplay}
			b.hostPresentation = &file.Presentation
			if b.sess.Gameplay != gameplay.Community39 || meta.Config.Rules.MinimumGameplay != gameplay.Community39 {
				t.Fatal("fixture no longer requires Community gameplay")
			}
			applyEntryZoom(Options{Renderer: "modern", Zoom: camera.ZoomMax}, b)
			want := camera.ZoomMax
			if tc.megamap {
				want = camera.ZoomUnit
			}
			if b.cam.EffectiveZoom() != want || b.megamapMode() != tc.megamap {
				t.Fatalf("entry zoom=%d megamap=%v, want %d/%v", b.cam.EffectiveZoom(), b.megamapMode(), want, tc.megamap)
			}
			// The recommended megamap remains a host preference the player
			// can change without changing the content's gameplay floor.
			b.hostPresentation.Overview = settings.OverviewZoom
			b.syncCameraControls()
			b.cam.SetZoomAbout(400, 250, camera.ZoomUnit)
			b.wheelZoom(400, 250, 1)
			if b.zoom.Target(b.cam) != camera.ZoomUnit*5/4 || b.megamapMode() || b.sess.Gameplay != gameplay.Community39 {
				t.Fatal("Community content could not enable camera zoom independently")
			}
		})
	}
}

func TestCommunityMegamapDisablesCameraZoom(t *testing.T) {
	for _, size := range [][4]int32{{640, 480, 8192, 8192}, {1920, 1080, 1600, 3968}} {
		b := zoomTestBattle()
		b.cam.ViewW, b.cam.ViewH, b.cam.MapW, b.cam.MapH = size[0], size[1], size[2], size[3]
		b.sess = &session.Session{Gameplay: gameplay.Community39}
		p := settings.DefaultPresentation()
		p.Overview = settings.OverviewMegamap
		b.hostPresentation = &p
		applyEntryZoom(Options{Renderer: "modern", Zoom: camera.ZoomMax}, b)
		b.wheelZoom(400, 250, -8)
		b.applyTrackpadGestures(&input.MouseState{Pinches: []input.PinchEvent{{Began: true, Delta: 2, Ended: true}}}, true, 400, 250)
		b.toggleViewScale(true)
		b.toggleViewScale(false)
		if b.cam.EffectiveZoom() != camera.ZoomUnit || b.zoom.Active(b.cam) || !b.megamapMode() {
			t.Fatal("Community megamap admitted camera zoom")
		}
	}
}

func TestExplicitCameraZoomIgnoresBattleRules(t *testing.T) {
	for _, mode := range []gameplay.Mode{gameplay.Strict31, gameplay.Community39, gameplay.Modern} {
		for _, style := range []int{settings.ZoomSmooth, settings.ZoomStepped} {
			b := zoomTestBattle()
			b.sess = &session.Session{Gameplay: mode}
			p := settings.DefaultPresentation()
			p.ZoomStyle, p.ZoomLockPercent = style, 120
			b.hostPresentation = &p
			applyEntryZoom(Options{Renderer: "modern", Zoom: camera.ZoomUnit / 2}, b)
			if b.cam.EffectiveZoom() != camera.ZoomUnit/2 || b.zoomLock() != 1229 {
				t.Fatalf("%s style=%d: entry framing or the preferred zoom lock was ignored", mode, style)
			}
			b.cam.SetZoomAbout(400, 250, b.zoomLock())
			want := camera.ZoomMax
			if style == settings.ZoomSmooth {
				want = b.zoomLock() * 5 / 4
			}
			b.wheelZoom(400, 250, 1)
			if got := b.zoom.Target(b.cam); got != want {
				t.Fatalf("%s style=%d: wheel zoom target = %d, want %d", mode, style, got, want)
			}
			b.zoom.Reset()
			b.applyTrackpadGestures(&input.MouseState{Pinches: []input.PinchEvent{{Began: true, Delta: .2, Ended: true}}}, true, 400, 250)
			for range 100 {
				b.zoom.Step(b.cam)
			}
			view, factor := b.cam.PresentationView(), b.cam.EffectiveZoom()
			if factor <= b.zoomLock() {
				t.Fatalf("%s style=%d: pinch did not magnify the camera", mode, style)
			}
			b.toggleViewScale(true)
			if b.cam.EffectiveZoom() != b.cam.MinZoom() || b.megamapShown() {
				t.Fatalf("%s style=%d: F9 did not use the camera overview", mode, style)
			}
			b.toggleViewScale(true)
			if b.cam.EffectiveZoom() != factor || b.cam.PresentationView() != view || b.sess.Gameplay != mode {
				t.Fatalf("%s style=%d: F9 did not restore the combat view", mode, style)
			}
		}
	}
}

func TestModernNoZoomDisablesOnlyCameraZoom(t *testing.T) {
	for _, size := range [][4]int32{{640, 480, 8192, 8192}, {1920, 1080, 1600, 3968}} {
		b := zoomTestBattle()
		b.cam.ViewW, b.cam.ViewH, b.cam.MapW, b.cam.MapH = size[0], size[1], size[2], size[3]
		p := settings.DefaultPresentation()
		p.ZoomStyle, p.StrategicIconStyle, p.Overview = settings.ZoomNone, settings.StrategicIconsCommunity, settings.OverviewMegamap
		b.hostPresentation = &p
		b.cam.SetZoomAbout(400, 250, camera.ZoomMax)
		b.zoom.SetTarget(b.cam, 400, 250, camera.ZoomUnit/4)
		b.gestures.pinchActive = true
		b.zoomReturn.factor = camera.ZoomMax
		applyEntryZoom(Options{Renderer: "modern", Zoom: camera.ZoomMax}, b)
		b.wheelZoom(400, 250, -8)
		b.applyTrackpadGestures(&input.MouseState{Pinches: []input.PinchEvent{{Began: true, Delta: 2, Ended: true}}}, true, 400, 250)
		b.toggleViewScale(true)
		b.toggleViewScale(false)
		if b.cam.EffectiveZoom() != camera.ZoomUnit || b.zoom.Active(b.cam) || b.gestures.pinchActive || b.zoomReturn.factor != 0 || b.megamapMode() {
			t.Fatal("No zoom retained camera zoom or enabled the community megamap")
		}
		if !b.cameraControlStyle().modern() || b.hostPreferences().StrategicIconStyle != settings.StrategicIconsCommunity {
			t.Fatal("No zoom lost Modern presentation policy or the independent icon preference")
		}
	}
	b := zoomTestBattle()
	p := settings.DefaultPresentation()
	p.ZoomStyle = settings.ZoomNone
	b.hostPresentation = &p
	b.syncCameraControls()
	b.cam.X, b.cam.Z = 1000, 1000
	b.applyTrackpadGestures(&input.MouseState{PanX: 12, PanY: 8}, true, 400, 250)
	if b.cam.X != 988 || b.cam.Z != 992 {
		t.Fatal("No zoom disabled ordinary trackpad panning")
	}
	p.ZoomStyle = settings.ZoomSmooth
	b.wheelZoom(400, 250, 1)
	if b.zoom.Target(b.cam) != camera.ZoomUnit*5/4 {
		t.Fatal("enabling zoom retained the disabled input state")
	}
}

func TestModernNoZoomTabKeepsOptions(t *testing.T) {
	b, cl := megamapTestBattle(t, settings.OverviewMegamap)
	b.sess.Gameplay = gameplay.Modern
	p := settings.DefaultPresentation()
	p.ZoomStyle = settings.ZoomNone
	b.hostPresentation = &p
	cl.SetEnhanced(true)
	cl.Input().Mouse.SetPosition(300, 200)
	megamapStep(b, cl, func(in *input.State) { in.Kbd.SetKey(input.KeyTab, true) })
	if b.battleState().Modal() != ui.BattleModalOptions || b.zoomReturn.factor != 0 || b.megamapShown() {
		t.Fatal("No zoom took Tab away from Options")
	}
}

func TestModernOverviewReturnsToCombatView(t *testing.T) {
	b := zoomTestBattle()
	b.cam.SetZoomAbout(600, 400, camera.ZoomUnit*3/2)
	view, factor := b.cam.PresentationView(), b.cam.EffectiveZoom()
	b.toggleViewScale(true)
	if b.cam.EffectiveZoom() != b.cam.MinZoom() || !b.cam.TacticalAtFloor() || b.megamapShown() {
		t.Fatal("Modern overview did not fit the map")
	}
	b.toggleViewScale(true)
	if b.cam.EffectiveZoom() != factor || b.cam.PresentationView() != view || b.zoomReturn.factor != 0 {
		t.Fatalf("return lost the previous factor/origin: %v (%d,%d)", b.cam.EffectiveZoom(), b.cam.X, b.cam.Z)
	}
}

func TestSteppedPinchRetiresWheelFractionsAtBegin(t *testing.T) {
	b := zoomTestBattle()
	p := settings.DefaultPresentation()
	p.ZoomStyle = settings.ZoomStepped
	b.hostPresentation = &p
	b.millisSource = &fakeMillisSource{}
	b.wheelZoom(400, 250, 0.7)
	b.applyTrackpadGestures(&input.MouseState{Pinches: []input.PinchEvent{{Began: true, Delta: 0.05, Ended: true}}}, true, 400, 250)
	b.wheelZoom(400, 250, 0.3)
	if b.zoom.Target(b.cam) != camera.ZoomUnit {
		t.Fatal("a new pinch retained the previous wheel remainder")
	}
}

func TestModernTabUsesZoomAndF2KeepsOptions(t *testing.T) {
	b, cl := megamapTestBattle(t, settings.OverviewMegamap)
	b.sess.Gameplay = gameplay.Modern
	cl.SetEnhanced(true)
	cl.Input().Mouse.SetPosition(300, 200)
	megamapStep(b, cl, func(in *input.State) { in.Kbd.SetKey(input.KeyTab, true) })
	if b.zoomReturn.factor != 0 || b.battleState().Modal() != ui.BattleModalClosed {
		t.Fatal("Tab acted before its release")
	}
	megamapStep(b, cl, func(in *input.State) { in.Kbd.SetKey(input.KeyTab, false) })
	if b.cam.EffectiveZoom() != b.cam.MinZoom() || b.zoomReturn.factor == 0 || b.megamapShown() {
		t.Fatal("Tab release did not enter Modern overview")
	}
	megamapStep(b, cl, func(in *input.State) { in.Kbd.SetKey(input.KeyTab, true) })
	megamapStep(b, cl, func(in *input.State) { in.Kbd.SetKey(input.KeyTab, false) })
	if b.cam.EffectiveZoom() != camera.ZoomUnit || b.zoomReturn.factor != 0 {
		t.Fatal("second Tab did not return")
	}
	megamapStep(b, cl, func(in *input.State) { in.Kbd.SetKey(input.KeyF2, true) })
	if b.battleState().Modal() != ui.BattleModalOptions {
		t.Fatal("F2 no longer opens Options")
	}
}

func TestModernTabOptionsPreference(t *testing.T) {
	for _, tc := range []struct {
		name  string
		style int
	}{{"continuous", settings.ZoomSmooth}, {"steps", settings.ZoomStepped}} {
		t.Run(tc.name, func(t *testing.T) {
			b, cl := megamapTestBattle(t, settings.OverviewZoom)
			b.sess.Gameplay = gameplay.Modern
			b.hostPresentation.ZoomStyle = tc.style
			cl.SetEnhanced(true)
			cl.Input().Mouse.SetPosition(300, 200)
			view, factor := b.cam.PresentationView(), b.cam.EffectiveZoom()
			pressTab := func(in *input.State) {
				in.Kbd.SetKey(input.KeyTab, true)
				in.EnqueueToken(input.Token{Kind: input.TokenEdit, Key: input.KeyTab})
			}
			releaseTab := func(in *input.State) { in.Kbd.SetKey(input.KeyTab, false) }
			megamapStep(b, cl, pressTab)
			if b.battleState().Modal() != ui.BattleModalOptions || !b.sess.Clock.Paused {
				t.Fatal("Tab ignored the Options preference")
			}
			megamapStep(b, cl, releaseTab)
			megamapStep(b, cl, pressTab)
			megamapStep(b, cl, releaseTab)
			if b.battleState().Modal() != ui.BattleModalClosed || b.sess.Clock.Paused {
				t.Fatal("second Tab did not close Options and resume")
			}
			if b.cam.PresentationView() != view || b.cam.EffectiveZoom() != factor || b.zoomReturn.factor != 0 || b.megamapShown() {
				t.Fatal("Tab changed the camera with Options selected")
			}
			megamapStep(b, cl, func(in *input.State) {
				in.Kbd.SetKey(input.KeyF9, true)
				in.EnqueueToken(input.Token{Kind: input.TokenEdit, Key: input.KeyF9})
			})
			if b.cam.EffectiveZoom() != b.cam.MinZoom() || b.zoomReturn.factor == 0 {
				t.Fatal("Options preference disabled F9 overview")
			}
		})
	}
}

func TestModernTabOptionsCancelsPendingOverview(t *testing.T) {
	b, cl := megamapTestBattle(t, settings.OverviewMegamap)
	b.sess.Gameplay = gameplay.Modern
	cl.SetEnhanced(true)
	cl.Input().Mouse.SetPosition(300, 200)
	megamapStep(b, cl, func(in *input.State) { in.Kbd.SetKey(input.KeyTab, true) })
	if !b.zoomTabPending {
		t.Fatal("Overview did not retain the Tab press until release")
	}
	view, factor := b.cam.PresentationView(), b.cam.EffectiveZoom()
	b.hostPresentation.Overview = settings.OverviewZoom
	megamapStep(b, cl, func(in *input.State) { in.Kbd.SetKey(input.KeyTab, false) })
	if b.zoomTabPending || b.zoomReturn.factor != 0 || b.cam.PresentationView() != view || b.cam.EffectiveZoom() != factor {
		t.Fatal("changing Tab to Options left a pending overview release")
	}
}

func TestChangingZoomPolicyCancelsOldInput(t *testing.T) {
	b := zoomTestBattle()
	b.sess = &session.Session{Gameplay: gameplay.Modern}
	b.wheelZoom(400, 250, 2)
	b.gestures.pinchActive = true
	b.toggleViewScale(true)
	b.sess.Gameplay = gameplay.Community39
	p := settings.DefaultPresentation()
	p.Overview = settings.OverviewMegamap
	b.hostPresentation = &p
	b.syncCameraControls()
	if b.cam.EffectiveZoom() != camera.ZoomUnit || b.zoom.Active(b.cam) || b.gestures.pinchActive || b.zoomReturn.factor != 0 {
		t.Fatal("Community inherited Modern's gesture or overview return")
	}
	p.Overview = settings.OverviewZoom
	b.syncCameraControls()
	b.wheelZoom(400, 250, 1)
	if b.zoom.Target(b.cam) != camera.ZoomUnit*5/4 {
		t.Fatal("switching back left the Community camera wheel blocked")
	}
}

func TestZoomAndIconControlsEditIndependentPreferences(t *testing.T) {
	s := &nlScreen{}
	d := nlDraft{pres: settings.DefaultPresentation()}
	found := 0
	for _, c := range s.controlRows() {
		if c.key == "zoomstyle" || c.key == "iconstyle" {
			stage := 1
			if c.key == "zoomstyle" {
				stage = cameraZoomStage(settings.ZoomStepped)
			}
			c.set(&d, stage)
			if c.get(&d) != stage {
				t.Fatalf("%s did not retain its choice", c.key)
			}
			found++
		}
	}
	if found != 2 || d.pres.ZoomStyle != settings.ZoomStepped || d.pres.StrategicIconStyle != settings.StrategicIconsCommunity {
		t.Fatal("missing Modern zoom/icon controls")
	}
}
