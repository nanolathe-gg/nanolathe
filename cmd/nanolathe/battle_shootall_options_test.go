package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/input"
	"github.com/nanolathe-gg/nanolathe/internal/session"
)

func TestBattleShootAllOptions(t *testing.T) {
	g, b, cl := retailBattleOptionsShell(t)
	t.Cleanup(g.closeRetailOptionsScreen)
	b.openBattleMenu()
	b.activateBattleMenuButton("PREFS", cl)
	click := func(name string) {
		t.Helper()
		index := optionsPanel.Index(name)
		if index < 0 {
			t.Fatalf("%s missing from the battle options", name)
		}
		r := optionsPanel.Window.PlacedRect(index)
		mouse := cl.Input().Mouse
		mouse.ResetEdges()
		mouse.SetPosition(float32(r.X+r.W/2), float32(r.Y+r.H/2))
		mouse.SetButton(input.MouseButtonLeft, true)
		b.handleBattleMenuInput(cl.Input(), cl)
		mouse.ResetEdges()
		mouse.SetButton(input.MouseButtonLeft, false)
		b.handleBattleMenuInput(cl.Input(), cl)
	}
	stage := func(want int) {
		t.Helper()
		if index := optionsPanel.Index("NSHOOTALL"); index < 0 || optionsPanel.StageAt(index) != want {
			t.Fatalf("ShootAll did not show stage %d", want)
		}
	}
	click("BUILDERS")
	stage(0)
	if dir := os.Getenv("NANOLATHE_OPTIONS_SHOT"); dir != "" {
		writeShellShot(t, cl, filepath.Join(dir, "battle-shootall-options.png"))
	}
	click("NSHOOTALL")
	stage(1)
	if b.sess.HasPendingHumanCommand(session.HumanShootAll) {
		t.Fatal("changing the option sent a command before OK")
	}
	click("UNDO")
	stage(0)
	click("NSHOOTALL")
	click("CANCEL")
	if b.sess.HasPendingHumanCommand(session.HumanShootAll) {
		t.Fatal("Cancel accepted the staged edit")
	}

	b.dispatchLocalCommand("+ShootAll")
	b.sess.Step(0)
	b.openBattlePrefs()
	click("BUILDERS")
	stage(1)
	click("RESTORE")
	stage(0)
	click("PREV")
	if !b.sess.HasPendingHumanCommand(session.HumanShootAll) {
		t.Fatal("OK did not queue the existing ShootAll command")
	}
	tick := b.sess.Clock.GlobalTick
	b.sess.Step(0)
	if f, ok := b.currentSnapshot(); !ok || f.ShootAll || b.sess.Clock.GlobalTick != tick {
		t.Fatal("ShootAll did not apply once at the paused boundary")
	}
}
