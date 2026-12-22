package main

import (
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"time"

	"github.com/nanolathe-gg/nanolathe/formats"
	"github.com/nanolathe-gg/nanolathe/internal/client"
	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/gui"
	"github.com/nanolathe-gg/nanolathe/internal/input"
	"github.com/nanolathe-gg/nanolathe/internal/render"
	"github.com/nanolathe-gg/nanolathe/internal/save"
	"github.com/nanolathe-gg/nanolathe/internal/session"
	"github.com/nanolathe-gg/nanolathe/internal/ui"
	"github.com/nanolathe-gg/nanolathe/vfs"
)

// The save and load dialogs live on the frontend panel stack as one authored
// window over whichever surface opened them [07 R-FE-01 §8]. The screen state
// is a process singleton for the same reason the client pointer is: there is
// exactly one shell, and the shell struct is owned by another unit's file.
var (
	saveLoadUI     *saveLoadScreen
	saveLoadPanel  *ui.Panel
	saveLoadAssets *retailPanelAssets
)

const (
	// The two verbatim diagnostics the load screen raises, at the authored
	// width 320 [08 R-SAVE-02 §2] [07 R-FE-01 §9].
	retailNoSavedGamesMessage = "There are no saved games to choose from"
	retailInvalidSaveMessage  = "Invalid savegame file"
)

// retailSaveLoadGUI is the one authored file both directions are built from
// [08 R-SAVE-02 §1].
const retailSaveLoadGUI = "guis/loadgame.gui"

// saveLoadDir is the directory this shell's screens address.
func (g *gameShell) saveLoadDir() string {
	if g == nil {
		return retailSaveDir("")
	}
	// The installer selects an exact per-user directory as sanctioned host
	// policy (DESIGN_SESSIONS_AI_SAVE §5); do not append SAVEGAME.
	if g.opts.SaveDir != "" {
		return g.opts.SaveDir
	}
	// Discovery resolves the install in contentSet without rewriting the
	// command-line options. Save beside that install, not the launch directory
	// [08 R-SAVE-02 §1]. An explicit save-root override still takes precedence.
	if g.opts.Root == "" && g.cs != nil {
		return retailSaveDir(g.cs.root)
	}
	return retailSaveDir(g.opts.Root)
}

// openSaveLoadScreen builds the authored window in the requested direction and
// pushes it over the current surface. The save direction creates `SAVEGAME\`
// first; the load direction refuses an empty list with the authored message
// and opens nothing [08 R-SAVE-02 §1] [08 R-SAVE-02 §2] [07 R-FE-01 §8].
func (g *gameShell) openSaveLoadScreen(mode saveLoadMode, source saveLoadSource) error {
	if g == nil || g.cs == nil {
		return fmt.Errorf("nanolathe: save/load screen: no mounted content: logical path %s, providers searched [], expected the authored save dialog", retailSaveLoadGUI)
	}
	dir := g.saveLoadDir()
	if mode == saveScreenMode {
		// Retail creates the directory when the save screen opens
		// [07 R-FE-01 §8]. A failure here is reported through the ordinary
		// message box rather than silently producing an empty list.
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	screen := newSaveLoadScreen(mode, dir, source)
	screen.hostSaveDir = g.opts.SaveDir != ""
	if mode == loadScreenMode && len(screen.Entries()) == 0 {
		// The load screen is closed again and the message shown; the save
		// screen shows no message for an empty list [08 R-SAVE-02 §2].
		return g.showRetailMessage(retailNoSavedGamesMessage)
	}
	if mode == loadScreenMode {
		// The newest save, usually the Autosave of an interrupted battle,
		// opens selected; the list stays sorted oldest first
		// [08 R-SAVE-02 §1] (DESIGN_SESSIONS_AI_SAVE §5, "Autosave, quick
		// save and quick load").
		screen.Select(len(screen.Entries()) - 1)
	}
	// Reuse the side compiler without constructing a battle catalog. The
	// dialog owns its display-name copy until it closes [08 R-SAVE-02 §3].
	sides, err := content.CompileSides(g.cs.fs)
	if err != nil {
		return retailFrontendAssetError(g.cs, "save dialog side table", "gamedata/sidedata.tdf", "the compiled side definitions", err)
	}
	panel, err := g.loadSaveLoadPanel(mode)
	if err != nil {
		return err
	}
	screen.sideNames = retailSideDisplayNames(sides)
	saveLoadUI = screen
	saveLoadPanel = panel
	g.frontend.Panels.Push(panel)
	flushWindowTokens(clPtr)
	g.refreshSaveLoadPanel()
	g.focusSaveLoadNameEditor()
	return nil
}

// focusSaveLoadNameEditor performs the save dialog's authored initial focus.
// The load direction has GAMENAME hidden and therefore owns no text capture
// [07 R-FE-01 §8][07 R-WGT-01 §6].
func (g *gameShell) focusSaveLoadNameEditor() {
	if !g.saveLoadPanelActive() || saveLoadUI.Mode() != saveScreenMode || saveLoadPanel.Window == nil {
		return
	}
	if i := saveLoadPanel.Window.GadgetIndex("GAMENAME"); i >= 0 && saveLoadPanel.Window.Gadgets[i].Kind == gui.KindTextBox {
		saveLoadPanel.FocusEditor(i)
	}
}

// openSaveLoadScreenReporting is the caller-facing form: a construction
// failure is surfaced through the ordinary message box rather than dropped.
func (g *gameShell) openSaveLoadScreenReporting(mode saveLoadMode, source saveLoadSource) {
	if err := g.openSaveLoadScreen(mode, source); err != nil {
		reportRetailMessageError(g.showRetailMessage(err.Error()))
	}
}

// loadSaveLoadPanel prefers LOADGAME.GUI [08 R-SAVE-02 §1]. The demo's
// restriction-list windows are reused only when that file is absent: this is
// Nanolathe presentation policy, not their retail purpose [08 R-SAVE-02 §5]
// (DESIGN_SESSIONS_AI_SAVE §5).
func (g *gameShell) loadSaveLoadPanel(mode saveLoadMode) (*ui.Panel, error) {
	guiPath := retailSaveLoadGUI
	window, err := g.cs.loadGUI(guiPath)
	if errors.Is(err, vfs.ErrNotFound) {
		guiPath = "guis/loadlist.gui"
		if mode == saveScreenMode {
			guiPath = "guis/savelist.gui"
		}
		window, err = g.cs.loadGUI(guiPath)
	}
	if err != nil {
		return nil, retailFrontendAssetError(g.cs, "save dialog GUI unavailable", guiPath, "the authored save/load window", err)
	}
	var background *formats.PCX
	if guiPath == retailSaveLoadGUI {
		background, err = formats.LoadPCXFile(g.cs.fs, mode.backdrop())
		if err != nil {
			return nil, retailFrontendAssetError(g.cs, "retail save dialog bitmap", mode.backdrop(), "the authored save/load backdrop", err)
		}
	}
	// The demo also lacks the game-save backdrops. With its smaller windows,
	// use the existing authored panel/common-art fill and gadget renderer.
	if guiPath != retailSaveLoadGUI {
		if i := window.GadgetIndex("DELETE"); i >= 0 {
			caption := "Delete Game"
			if g.cs.translations != nil {
				caption = g.cs.translations.Translate(caption)
			}
			window.Gadgets[i].Text = caption
			window.Gadgets[i].Labels = []string{caption}
		}
	}
	installSaveSidecarLine(window)
	// LOADGAME is a fresh authored open. Build before the panel captures its
	// runtime state [07 R-WGT-01 §3].
	g.installRetailWindowButtonArt(window, nil)
	g.initializeRetailLabels(window)
	panel := ui.NewPanel(window)
	if panel == nil {
		return nil, retailFrontendAssetError(g.cs, "save dialog GUI unavailable", guiPath, "the authored save/load window", nil)
	}
	saveLoadAssets = &retailPanelAssets{window: window, background: background}
	return panel, nil
}

// closeSaveLoadScreen pops the dialog and frees the name, description, side
// name and radar buffers, which is what `CANCEL` does [08 R-SAVE-02 §1].
func (g *gameShell) closeSaveLoadScreen() {
	if g != nil && saveLoadPanel != nil && g.frontend.Panels.Top() == saveLoadPanel {
		g.frontend.Panels.Pop()
	}
	saveLoadUI = nil
	saveLoadPanel = nil
	saveLoadAssets = nil
}

// saveLoadPanelActive reports whether the authored dialog is the active panel.
func (g *gameShell) saveLoadPanelActive() bool {
	return g != nil && saveLoadUI != nil && saveLoadPanel != nil && g.activePanel() == saveLoadPanel
}

// refreshSaveLoadPanel applies the hidden-gadget set, the slot list and the
// summary panel to the authored window [08 R-SAVE-02 §1] [08 R-SAVE-02 §3].
func (g *gameShell) refreshSaveLoadPanel() {
	if saveLoadUI == nil || saveLoadPanel == nil {
		return
	}
	panel := saveLoadPanel
	for _, name := range []string{"GAMES", "LOAD", "CANCEL", "GAMENAME", "DELETE", "SaveGame", "LoadGame", "TITLE"} {
		panel.SetActive(name, true)
	}
	for _, name := range saveLoadUI.HiddenControls() {
		panel.SetActive(name, false)
	}
	// The save screen's title is the literal `Save Game`; the stock authored
	// file carries no `TITLE` gadget, so the write is inert there
	// [08 R-SAVE-02 §1].
	if saveLoadUI.Mode() == saveScreenMode {
		panel.SetText("TITLE", "Save Game")
	}
	g.setListItems("GAMES", saveLoadUI.Descriptions(), saveLoadUI.Selected())
	// Filling a nonempty list selects row zero [07 R-FE-02 §5]. Keep the
	// dialog's file selection aligned with that widget selection: clicking
	// the already-highlighted first row emits no change callback.
	if list := panel.ListAt(panel.Index("GAMES")); list != nil && len(saveLoadUI.Entries()) != 0 && saveLoadUI.Selected() != list.Selected() {
		saveLoadUI.Select(list.Selected())
	}
	panel.SetText("GAMENAME", saveLoadUI.Name())
	summary, ok := save.Summary{}, false
	if entry, has := saveLoadUI.SelectedEntry(); has {
		summary, ok = entry.Summary, true
		summary.Difficulty = saveSummaryDifficulty(entry.Path, summary)
	}
	// `RADAR` is refreshed with the rest of the panel: the selected file's box
	// is read here, not while painting [08 R-SAVE-02 §3].
	saveLoadUI.loadRadarPreview()
	for name, value := range retailSummaryPanelFields(summary, ok, g.retailSideNames()) {
		panel.SetText(name, value)
	}
	line := ""
	if entry, has := saveLoadUI.SelectedEntry(); has {
		line = g.fitDetail(saveSidecarLine(entry.Path), saveSidecarLineWidth, 1)
	}
	panel.SetText(saveSidecarLineGadget, line)
}

// drawSaveLoadRadarPreview paints the selected file's `Radar Image` box into
// the authored `RADAR` surface. The panel shows it when the box is present; a
// short or absent box shows nothing, which is what an older save or a
// continuation (no box at all) produces [08 R-SAVE-02 §3] [08 "Summary"].
//
// TODO(question): retail's placement of the box inside the 121x113 `RADAR`
// rectangle is unestablished — whether the picture is stamped at the gadget
// origin and clipped, or resampled into the rectangle as the map-select
// preview is. Settle by tracing the summary panel's radar blit. Until then the
// picture is resampled with its own aspect preserved and centred, so no part
// of the saved battle is cut away.
func (g *gameShell) drawSaveLoadRadarPreview(c *client.Client, r gui.Rect) {
	if c == nil || saveLoadUI == nil || r.W <= 0 || r.H <= 0 {
		return
	}
	pixels, w, h, ok := saveLoadUI.radarPreview()
	if !ok {
		return
	}
	dstW, dstH := int(r.W), int(r.H)
	if int64(w)*int64(r.H) < int64(h)*int64(r.W) {
		dstW = int(int64(w) * int64(r.H) / int64(h))
	} else {
		dstH = int(int64(h) * int64(r.W) / int64(w))
	}
	if dstW <= 0 || dstH <= 0 {
		return
	}
	c.UIBlitIndexed(pixels, w, h, int(r.X)+(int(r.W)-dstW)/2, int(r.Y)+(int(r.H)-dstH)/2, dstW, dstH)
}

// battleRadarPreviewBox is the producer of the Summary's live-battle-only
// `Radar Image` box: the radar surface the side rail is already showing,
// encoded as a width, a height and its rows of palette bytes
// [08 "Summary"] [08 R-SAVE-02 §3].
//
// The raster belongs to presentation — the session owns no minimap surface and
// must not — so the host composes the box here and hands it to the writer
// through the Summary it already supplies [I6]. A battle whose radar has not
// been composed yet (no frame drawn) falls back to the source picture, and a
// battle with no radar at all writes no box.
//
// TODO(question): retail's written extent is unestablished — whether the box
// carries the aspect-fitted picture (what this writes), the whole 126x126
// canvas including its letterbox padding, and whether the contacts pass is
// included. The reader establishes only the header and the row bytes
// [08 R-SAVE-02 §3]. Settle by tracing the summary writer's radar dump.
func (g *gameShell) battleRadarPreviewBox() []byte {
	if g == nil || g.battle == nil || g.battle.hud == nil {
		return nil
	}
	h := g.battle.hud
	// A magnified rail draws its own radar, so rebuild the canonical FINAL.
	if h.radarDetailScale > 1 {
		if f, ok := g.battle.currentSnapshot(); ok {
			if layout, _, ok := g.battle.minimapLayout(); ok {
				h.rebuildRadar(g.battle, f, layout)
			}
		}
	}
	// FINAL as the rail last drew it — the fogged picture with its contacts —
	// is the image the player is looking at when the save screen opens.
	surface := &h.radarFinal
	if len(surface.Bits) == 0 {
		surface = h.radar.Picture()
	}
	if surface == nil || surface.W <= 0 || surface.H <= 0 {
		return nil
	}
	return save.EncodeRadarImage(surface.W, surface.H, surface.Bits, radarSurfaceRowPitch(surface))
}

// radarSurfaceRowPitch is the distance between radar-surface rows in its Bits
// slice. RadarSurface stores w*h bytes and indexes them by y*W+x; its Pitch
// field is the DWORD-aligned surface pitch, which the storage does not use.
func radarSurfaceRowPitch(s *render.RadarSurface) int {
	if s == nil {
		return 0
	}
	return s.W
}

// retailSideNames returns the dialog-owned display table [08 R-SAVE-02 §3].
func (g *gameShell) retailSideNames() []string {
	if saveLoadUI == nil {
		return nil
	}
	return saveLoadUI.sideNames
}

// retailSideDisplayNames preserves side ordinal and the first byte of each
// name, then adds 32 to each remaining byte with byte-width wrapping. This
// is not Unicode or conditional ASCII lowercasing [08 R-SAVE-02 §3].
// TODO(question): establish the packed-table index outcome when a suffix byte
// wraps to a terminator; the current host string retains that zero byte.
func retailSideDisplayNames(sides []*content.SideDef) []string {
	if len(sides) == 0 {
		return nil
	}
	names := make([]string, len(sides))
	for i, side := range sides {
		if side == nil || side.Name == "" {
			// TODO(question): empty compiled names make the retail packed-name
			// walk cross string boundaries. Establish the complete malformed
			// table outcome before replacing this host-policy empty entry.
			continue
		}
		name := []byte(side.Name)
		for j := 1; j < len(name); j++ {
			name[j] += 32
		}
		names[i] = string(name)
	}
	return names
}

// retailSummaryPanelFields renders the summary panel from the selected file's
// `Summary` account and nothing else. Every field defaults to the empty string
// when no entry is selected [08 R-SAVE-02 §3].
func retailSummaryPanelFields(summary save.Summary, selected bool, sideNames []string) map[string]string {
	fields := map[string]string{"GAMETYPE": "", "CAMPAIGN": "", "CAMPTEXT": "", "MISSION": "", "TIME": "", "SIDE": "", "DIFF": ""}
	if !selected {
		return fields
	}
	switch {
	case summary.Players == 0:
		fields["GAMETYPE"] = "???"
	case summary.Gametype == 1:
		fields["GAMETYPE"] = "Single"
	default:
		fields["GAMETYPE"] = fmt.Sprintf("Skirmish (%d players)", summary.Players)
	}
	if summary.Gametype == 1 {
		fields["CAMPAIGN"] = summary.Campaign
		fields["CAMPTEXT"] = summary.Campaign
		fields["MISSION"] = summary.Mission
	} else {
		fields["MISSION"] = summary.MapName
	}
	fields["TIME"] = retailSummaryTime(summary.GameTime)
	if index := int(summary.Side); index >= 0 && index < len(sideNames) {
		fields["SIDE"] = sideNames[index]
	} else {
		fields["SIDE"] = "???"
	}
	// Retail has no fourth row and no bounds check: the three labels are three
	// consecutive stack slots the summary writer fills immediately before
	// indexing them with the raw `Difficulty` value, so a value outside 0..2
	// formats whatever the adjacent stack holds. There is nothing to reproduce
	// — rendering no label is the deliberate divergence [08 R-SAVE-02 §3].
	switch summary.Difficulty {
	case 0:
		fields["DIFF"] = "Easy"
	case 1:
		fields["DIFF"] = "Medium"
	case 2:
		fields["DIFF"] = "Hard"
	}
	return fields
}

// retailSummaryTime formats the `Game Time` tick count as `%02d:%02d:%02d`
// with hours t/108000, minutes (t/1800) mod 60 and seconds (t/30) mod 60 —
// signed divisions truncating toward zero [08 R-SAVE-02 §3] [I3].
func retailSummaryTime(t int32) string {
	return fmt.Sprintf("%02d:%02d:%02d", t/108000, (t/1800)%60, (t/30)%60)
}

// activateSaveLoadGadget applies one authored control of the dialog. It
// reports whether the dialog consumed the name, so the shell's own screen
// dispatch does not also see it.
//
// The dialog's cue column, from the two direction callbacks [08 R-SAVE-02 §1]:
// `CANCEL` plays `Previous`, `DELETE` plays `SmallButton`, and the commit arm
// of either direction plays the small-button alias — the save callback spells
// it `smlbutton` and the load callback `SMLBUTTON`, which resolve to the same
// authored alias because lookup is case-insensitive [02 "Sound aliases"]. The
// two hidden direction toggles have no arm and so no cue.
func (g *gameShell) activateSaveLoadGadget(name string) bool {
	if !g.saveLoadPanelActive() {
		return false
	}
	switch saveLoadUI.Activate(name) {
	case saveLoadCommit:
		g.commitSaveLoadScreen()
	case saveLoadDelete:
		g.playMenuCue(cueDeleteSaveSlot)
		saveLoadUI.deleteSelected()
		g.refreshSaveLoadPanel()
	case saveLoadCancel:
		g.playMenuCue(cuePreviousScreen)
		g.closeSaveLoadScreen()
	case saveLoadToSave:
		g.reopenSaveLoadPanel(saveScreenMode)
	case saveLoadToLoad:
		g.reopenSaveLoadPanel(loadScreenMode)
	}
	return true
}

// reopenSaveLoadPanel re-reads the backdrop for the other direction and
// re-applies the control set to the same retail window [08 R-SAVE-02 §1].
// The fallback has a separately authored window for each direction.
func (g *gameShell) reopenSaveLoadPanel(mode saveLoadMode) {
	if saveLoadUI == nil || saveLoadAssets == nil {
		return
	}
	if saveLoadAssets.window.Name != retailSaveLoadGUI {
		panel, err := g.loadSaveLoadPanel(mode)
		if err != nil {
			reportRetailMessageError(g.showRetailMessage(err.Error()))
			return
		}
		g.frontend.Panels.Pop()
		saveLoadPanel = panel
		g.frontend.Panels.Push(panel)
	} else if background, err := formats.LoadPCXFile(g.cs.fs, mode.backdrop()); err == nil {
		saveLoadAssets.background = background
	}
	saveLoadUI.SetMode(mode)
	g.refreshSaveLoadPanel()
	g.focusSaveLoadNameEditor()
}

// selectSaveLoadRow commits a `GAMES` list selection.
func (g *gameShell) selectSaveLoadRow(index int) {
	if !g.saveLoadPanelActive() {
		return
	}
	saveLoadUI.Select(index)
	g.refreshSaveLoadPanel()
}

// commitSaveLoadScreen runs the action button in the current direction.
func (g *gameShell) commitSaveLoadScreen() {
	if saveLoadUI == nil {
		return
	}
	if saveLoadUI.Mode() == loadScreenMode {
		g.commitSaveLoadLoad()
		return
	}
	g.commitSaveLoadWrite()
}

// commitSaveLoadLoad applies the selected bank. Preflight failures are the
// verbatim `Invalid savegame file` box and a return to the load screen —
// nothing is aborted mid-restore, because no battle state has been touched
// [08 R-SAVE-02 §2]. The CD gates have no backend in this build and are
// skipped, as the post-battle machine already skips them.
func (g *gameShell) commitSaveLoadLoad() {
	entry, ok := saveLoadUI.SelectedEntry()
	if !ok {
		return
	}
	// The load arm's cue follows its disc gates, which this build has no
	// backend for, and precedes the restore [08 R-SAVE-02 §1].
	g.playMenuCue(cueSaveLoadCommit)
	// The windowed host puts the loading picture on screen first; the restore
	// then runs at the next step (servicePendingDialogLoad).
	if g.presentsDialogLoads {
		g.pendingDialogLoad = &pendingDialogLoad{path: entry.Path}
		return
	}
	g.finishSaveLoadLoad(entry.Path)
}

// pendingDialogLoad is a load the dialog has committed and not yet run.
// `LOADGAME`'s `LOAD` reaches the battle through the loading screen
// [07 R-FE-01 §8]. The restore runs to completion on the render thread, so
// nothing can be painted while it works: the loading picture is presented
// first, with its bars at rest, and the restore starts at the step after the
// frame that showed it (issue #232). Moving bars would need the restore on
// the loader goroutine, as a fresh battle has.
type pendingDialogLoad struct {
	path string
	// presented is set by the draw that painted the picture. A pre-recorded
	// frame may set it from the recorder's goroutine, hence the atomic.
	presented atomic.Bool
	bars      loadingState
}

// servicePendingDialogLoad runs a committed dialog load once its loading
// picture has been presented. It reports true while the picture has yet to
// reach the screen, when the step must not run anything else: the dialog
// under the picture takes no input.
func (g *gameShell) servicePendingDialogLoad() bool {
	p := g.pendingDialogLoad
	if p == nil {
		return false
	}
	if !p.presented.Load() {
		return true
	}
	g.pendingDialogLoad = nil
	g.finishSaveLoadLoad(p.path)
	return false
}

// drawPendingDialogLoad covers the surface with the loading screen while a
// dialog load waits to run. The authored picture is 640x480 and never scaled
// [07 "The loading screen"]; over a larger battle surface it is centred on
// palette index 0 rather than resizing a window the load may yet hand back
// to the battle it was raised from.
func (g *gameShell) drawPendingDialogLoad(c *client.Client) {
	if g == nil || c == nil || g.pendingDialogLoad == nil {
		return
	}
	p := g.pendingDialogLoad
	w, h := c.Size()
	ox, oy := (w-retailScreenW)/2, (h-retailScreenH)/2
	c.UIFillRect(0, 0, w, h, 0)
	if g.assets != nil && g.assets.loading != nil {
		c.UIBlitPCX(g.assets.loading, ox, oy)
	}
	g.drawLoadingBars(c, &p.bars, ox, oy)
	p.presented.Store(true)
}

// finishSaveLoadLoad restores the bank at path and closes the dialog.
func (g *gameShell) finishSaveLoadLoad(path string) {
	// Keep the selected row and dialog buffers through detached preparation:
	// a preflight refusal returns to this load screen [08 R-SAVE-02 §2].
	if err := g.loadRetailSavePath(path); err != nil {
		// A sidecar's refusal (a mod that is not installed, say) says what
		// to do; every other failure is retail's verbatim message.
		fmt.Fprintf(os.Stderr, "nanolathe: loading %s: %v\n", path, err)
		reportRetailMessageError(g.showRetailMessage(loadFailureMessage(err)))
		return
	}
	// Successful routing may already have replaced the frontend stack. Close
	// any surviving dialog and release its buffers only after that commit.
	g.closeSaveLoadScreen()
}

// commitSaveLoadWrite writes the bank the current surface owns: a
// between-missions continuation from the results panel, a live-battle bank
// from inside a battle [08 R-CAMP-01 §8] [08 "Summary"].
//
// Successful saves close the dialog, a requested host UI policy documented in
// DESIGN_SESSIONS_AI_SAVE §5. Empty names and failed writes keep the editor so
// the player can correct them without reopening the dialog.
func (g *gameShell) commitSaveLoadWrite() {
	// The cue precedes the empty-name test, so a click on the action button
	// with a blank name box is audible and does nothing else
	// [08 R-SAVE-02 §1].
	g.playMenuCue(cueSaveLoadCommit)
	name := saveLoadUI.Name()
	path := saveLoadUI.CommitPath()
	if path == "" {
		// An empty name does nothing: no file, no message [08 R-SAVE-02 §1].
		return
	}
	var write func() error
	switch saveLoadUI.Source() {
	case saveLoadFromResults:
		write = func() error { return g.writeBetweenMissionsSave(path, name) }
	case saveLoadFromBattle:
		write = func() error { return g.writeBattleSave(path, name) }
	default:
		// The front end has no game to save; retail only reaches the save
		// direction from `ARMOPT` and `ENDMSN` [07 R-FE-01 §8].
		return
	}
	// Every save this shell writes, continuation included, gets its
	// Nanolathe sidecar (docs/DESIGN_MODS_MUTATORS.md §7.1).
	if err := g.writeSaveWithSidecar(path, write); err != nil {
		reportRetailMessageError(g.showRetailMessage(err.Error()))
		return
	}
	g.closeSaveLoadScreen()
}

// retailSaveGameID is the `Game ID` string: the C-library wall-clock time at
// the moment of saving, seconds since the epoch [08 R-SAVE-02 §1]. It is read
// here, in the presentation layer, and never inside a session [I6].
func retailSaveGameID() string {
	return fmt.Sprintf("%d", time.Now().Unix())
}

// writeBetweenMissionsSave writes the continuation bank the results screen's
// `SaveGame` produces. The writer calls Advance before writing `Mission`/`Map`
// and `BetweenMissions = 1`, so the bank names the **next** mission whenever
// one exists — win or loss — and the played mission only when it was the last
// [08 R-CAMP-01 §8 "Between-missions save quirk"].
func (g *gameShell) writeBetweenMissionsSave(path, description string) error {
	if g == nil || g.battle == nil || g.battle.sess == nil {
		return fmt.Errorf("nanolathe: between-missions save: no results session: logical path save/Summary, providers searched [shell], expected the frozen campaign result")
	}
	if g.battle.postBattle == nil {
		return fmt.Errorf("nanolathe: between-missions save: no results controller: logical path save/Summary, providers searched [shell], expected the installed post-battle controller")
	}
	projection := g.battle.postBattle.Summary()
	if !projection.BetweenMissions {
		return fmt.Errorf("nanolathe: between-missions save: result is not a campaign continuation: logical path save/Summary, providers searched [post-battle controller], expected a campaign result")
	}
	return session.WriteRetailContinuationSave(path, session.ContinuationSummary(projection, g.betweenMissionsMetadata(description)))
}

// betweenMissionsMetadata is the caller-owned half of the continuation save.
// The campaign identity itself — including Advance's successor name — is the
// post-battle controller's frozen projection [08 R-CAMP-01 §8].
func (g *gameShell) betweenMissionsMetadata(description string) session.ContinuationSaveMetadata {
	meta := session.ContinuationSaveMetadata{
		Description: description,
		GameID:      retailSaveGameID(),
		// The `maxunits` item is the configured unit-limit word on every save
		// the writer emits, continuation included; this shell's configured word
		// is the setup record's [08 "Summary"] [08 R-SESS-01 §9].
		MaxUnits: int32(g.setup.UnitLimit),
	}
	if sess := g.battle.sess; sess != nil {
		meta.Players = session.RetailPlayerCount(sess)
		if sess.Clock != nil {
			meta.GameTime = int32(sess.Clock.GlobalTick)
		}
	}
	return meta
}

// writeBattleSave writes the live-battle bank through the existing projection
// and writer. The bulk families are whatever that writer already supports; the
// only box this arm adds is the Summary's presentation-owned `Radar Image`
// [08 "Save-file organization"] [08 "Summary"].
func (g *gameShell) writeBattleSave(path, description string) error {
	if g == nil || g.battle == nil || g.battle.sess == nil {
		return fmt.Errorf("nanolathe: battle save: no live battle: logical path save, providers searched [shell], expected a composed battle")
	}
	sess := g.battle.sess
	// The Summary's `maxunits` is the configured unit-limit word, not the
	// battle's session limit — a campaign's session word comes from the
	// mission's OTA and is deliberately not what a save records
	// [08 R-SESS-01 §9] [08 R-SKIR-01 §6]. This shell's configured word is the
	// setup record's, the same word that sizes a fresh or restored battle.
	summary := session.RetailBattleSummary(sess, description, retailSaveGameID(), g.configuredUnitLimit())
	// The `Radar Image` box is written on live-battle saves only, and its
	// raster is presentation's [08 "Summary"]; the session's summary carries
	// whatever the host supplies here.
	summary.RadarImage = g.battleRadarPreviewBox()
	camera := save.Camera{}
	if g.cam != nil {
		camera.XPosition = g.cam.X
		camera.ZPosition = g.cam.Z
	}
	in, err := sess.RetailBattleSaveInputs(summary, camera)
	if err != nil {
		return err
	}
	in.DisplayTimers = g.battle.cl.ResourceDisplayTimers()
	// The selection and the pages local input moved are this client's; the
	// save writes them into the status words, as retail saved them
	// (hud.LocalInterface).
	in.LocalInterface = g.battle.retailLocalInterface()
	return sess.WriteRetailSave(path, in)
}

// resultControlName mirrors the authored ENDMSN release-inside gesture but
// yields the control's name rather than a typed route. The two dialog buttons
// of the ENDMSN control set — `SaveGame` and `LoadGame` — are not routes in
// the ResultAction vocabulary, so the name is what the post-battle owner needs
// [08 R-CAMP-01 §8] [07 §3] [07 §11].
func (h *retailBattleHUD) resultControlName(in *input.State) (string, bool) {
	if h == nil || h.resultPanel == nil || h.resultPanel.Window == nil || in == nil {
		return "", false
	}
	result := h.serviceBattleResultPanel(in)
	if !result.Fired || result.FiredIndex < 0 || result.FiredIndex >= len(h.resultPanel.Window.Gadgets) {
		return "", false
	}
	return h.resultPanel.Window.Gadgets[result.FiredIndex].Name, true
}
