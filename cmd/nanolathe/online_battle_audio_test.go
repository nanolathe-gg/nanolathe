package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/audio"
	"github.com/nanolathe-gg/nanolathe/internal/client"
	"github.com/nanolathe-gg/nanolathe/internal/frame"
	"github.com/nanolathe-gg/nanolathe/internal/session"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/ui"
	"github.com/nanolathe-gg/nanolathe/vfs"
)

// grantedTickDriver stands in for the paced online driver: each Pump runs one
// granted tick, which here advances the global tick and publishes that tick's
// committed frame carrying the events the test raised for it, as
// Session.StepGranted's publication does.
type grantedTickDriver struct {
	sess   *session.Session
	events map[uint32][]frame.EventView
}

func (d *grantedTickDriver) Pump() (bool, error) {
	tick := d.sess.Clock.GlobalTick + 1
	staging := d.sess.Snapshot.BeginWrite()
	staging.Events = append(staging.Events[:0], d.events[tick]...)
	if err := d.sess.Snapshot.Publish(tick); err != nil {
		return false, err
	}
	d.sess.Clock.GlobalTick = tick
	return true, nil
}
func (d *grantedTickDriver) Submit(session.HumanCommand) (uint64, error) { return 0, nil }
func (d *grantedTickDriver) Close() error                                { return nil }

// voiceFS authors one raw 8-bit mono PCM sample per name under sounds/
// [fmt wav][03 R-AUD-01 §1]; the bytes are ours, not retail's.
func voiceFS(t *testing.T, names ...string) *vfs.FS {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "sounds"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(root, "sounds", name+".wav"), bytes.Repeat([]byte{0x80}, 64), 0644); err != nil {
			t.Fatal(err)
		}
	}
	fs := vfs.New()
	if err := fs.MountDirectory(root, 1); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fs.Close() })
	return fs
}

// An online battle keeps its ticks in the host step, while the modern window's
// Draw leaves audio to the host step whenever the client runs asynchronously
// (Client.BeginPresentationFrame). The host step must therefore drain the
// battle's committed sound events and pop its voice queue itself, so the local
// seat hears its weapon, explosion and build sounds and its acknowledgements as
// a single-player battle does. Before #242 only the single-player join drained
// audio there: an online battle played music and interface cues and nothing
// else.
func TestOnlineBattleHostStepPlaysBattleSoundsInTheAsynchronousWindow(t *testing.T) {
	prev := audio.GlobalOutput()
	t.Cleanup(func() { audio.SetGlobalOutput(prev) })
	rec := &compositionAudioSpy{}
	audio.SetGlobalOutput(rec)

	cat := testCatalogON05()
	authorTestSoundCategory(cat, "armcons")
	b := newTestBattle(cat, testWorldON05(40, 40))
	commander := placeUnit(b, "armcons", numeric.Fixed(200*65536), numeric.Fixed(120*65536))
	// The positional cue Session.emitPositional admits for an audible point
	// of the local seat's view, raised on the battle's fifth granted tick.
	const boomTick = 5
	driver := &grantedTickDriver{sess: b.sess, events: map[uint32][]frame.EventView{
		boomTick: {{Tick: boomTick, Kind: frame.EventKindAudio, Sound: "boom", AudioPositional: true, AudioAudible: true,
			X: numeric.Fixed(200 * 65536), Z: numeric.Fixed(120 * 65536)}},
	}}
	b.multiplayer = &battleMultiplayer{driver: driver}
	g := &gameShell{frontend: ui.NewFrontend(modeBattle), battle: b}
	b.shell = g

	var cl *client.Client
	cl, err := client.New(client.Options{Buffer: b.sess.Snapshot, Width: 640, Height: 480,
		Step:             func(delta float64) { g.step(delta, cl) },
		PresentationTick: b.presentationAt,
		JoinSimulation:   func() { b.stopSimulation(cl) },
	})
	if err != nil {
		t.Fatal(err)
	}
	b.cl = cl
	cl.SetTerrain(b.sess.World)
	cl.SetCamera(b.cam)
	attachBattleAudio(cl, b.sess, voiceFS(t, "boom", "ok1"))
	// The modern window's switch (ebitenapp), made at its first Draw.
	cl.SetAsyncSimulation(true)
	defer cl.SetAsyncSimulation(false)

	// One window update and the Draw that follows it.
	update := func() {
		cl.Step(1.0 / 30)
		cl.PinPresentation()
		cl.BeginPresentationFrame()
	}
	for b.sess.Clock.GlobalTick < boomTick {
		update()
	}
	if b.sim != nil {
		t.Fatal("the online battle started the wall-clock simulation goroutine")
	}
	if !slices.Contains(rec.aliases, "boom") {
		t.Fatalf("the granted tick's positional sound never reached the backend; played %v, %d events still retained",
			rec.aliases, b.sess.Snapshot.PendingCommittedEvents())
	}
	if n := b.sess.Snapshot.PendingCommittedEvents(); n != 0 {
		t.Fatalf("%d committed events were left undrained after the host step", n)
	}

	// The voice queue admits one audible voice per 30 global ticks [03 §8.3]
	// C18, so let the opening window pass on an empty queue before the
	// acknowledgement, as TestAttachBattleAudio_CueReachesBackend does.
	for b.sess.Clock.GlobalTick <= drainWindowFrames+boomTick {
		update()
	}
	if !b.sess.EmitOK(commander.Handle) {
		t.Fatal("the queue refused an ordinary acknowledgement")
	}
	update()
	if got := rec.aliases; got[len(got)-1] != "ok1" {
		t.Fatalf("the local seat's acknowledgement was never voiced; played %v, queue holds %d", got, b.sess.Audio.Queue.Count)
	}
}
