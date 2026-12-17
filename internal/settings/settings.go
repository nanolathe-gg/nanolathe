package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/nanolathe-gg/nanolathe/internal/community"
	"github.com/nanolathe-gg/nanolathe/internal/gameplay"
)

// FileVersion is the schema tag. A file whose Version is unrecognised is
// ignored in memory in favour of defaults. Its original bytes are preserved.
const FileVersion = 1

// EnvPath overrides the resolved settings path in full. It exists so a test or
// a throwaway run can point at its own file instead of the user's.
const EnvPath = "NANOLATHE_SETTINGS"

// MaxPlayers matches session.SkirmishMaxPlayers. The package deliberately does
// not import internal/session: settings is a leaf that the frontend converts
// to and from, so the save file cannot drag simulation types into its schema.
const MaxPlayers = 10

// Retail's missing-value defaults [02 "Settings"][07 §10].
const (
	DefaultDifficulty     = 1    // Medium
	DefaultNumPlayers     = 4    // NumSkirmishPlayers
	DefaultCommanderDeath = 1    // commander death ends the game
	DefaultMapping        = 1    // terrain blacked out until explored
	DefaultLineOfSight    = 1    // LOS enabled
	DefaultLOSType        = 1    // elevations affect LOS
	DefaultLocation       = 1    // fixed start positions
	DefaultAllyGroup      = 5    // Player%dAllyGroup
	DefaultMetal          = 1000 // Player%dMetal
	DefaultEnergy         = 1000 // Player%dEnergy
	DefaultScrollSpeed    = 32   // scrollspeed [02 "Settings"] default 32 [07 §10]
	DefaultDamageBars     = 0    // damagebars absent: the bit is cleared [03 R-FX-01 §6]
)

// The message-column values. `textlines`/`textscroll` are the SPEEDS page's
// MAXLINES/TXTSCROL controls, `screenchat` is the `ScreenChat` command's
// stored value, and `unitchattext` is the caption priority gauge [02 §3]
// [07 R-FE-01 §11].
const (
	DefaultTextLines    = 10 // textlines: the message ring's line budget
	DefaultTextScroll   = 10 // textscroll: line age limit (textscroll+1)*30 ticks
	DefaultScreenChat   = 1  // screenchat: nonzero draws every message class
	DefaultUnitChatText = 5  // unitchattext: caption gate 10-v < priority
)

// The display-mode pair. `VISUALS`'s `VIDSLDR` and its `RESTORE`/`UNDO`
// buttons are the retail writers; the skirmish and campaign load transitions
// read the pair, comparing it to the presentation window's
// current size and resizing when they differ [07 R-FE-01 §6]
// [07 R-FE-01 §11]. The missing-value defaults are 640 and 480
// [02 R-KEYS-01 §5]. Nanolathe defaults to 800x600 and also uses this pair
// for the stable host window size (DESIGN_PRESENTATION_CLIENT §2.1).
const (
	DefaultDisplaymodeWidth  = 800
	DefaultDisplaymodeHeight = 600
	// The logical front-end canvas always runs at 640x480 whatever the pair holds
	// [07 R-FE-02 §2]; modes below that are dropped from the slider's table
	// [07 R-FE-01 §6], so the pair can never name a smaller surface.
	MinDisplaymodeWidth  = 640
	MinDisplaymodeHeight = 480
)

// The visual option values. `ANTI`, `BSHADOWS` and `SHADING` are the three
// two-stage buttons of the `VISUALS` page, bound to bits 1, 4 and 5 of the
// display option word; `BSHADOWS` copies bit 4 into bit 3 and bit 3 into bit 2,
// so the one control drives `FeatureShadows`, `VehicleShadows` and `Shadows`
// together [07 R-FE-01 §6]. Every one of those five defaults to set,
// `DitheredFog` defaults clear and `Gamma` defaults to 12
// [02 R-KEYS-01 §5].
const (
	DefaultAntiAlias      = 1
	DefaultShadows        = 1
	DefaultFeatureShadows = 1
	DefaultVehicleShadows = 1
	DefaultShading        = 1
	DefaultDitheredFog    = 0
	// DefaultGlow is the Enhanced glow layer switch, a Nanolathe option with no
	// retail bit: on until the player turns it off (DESIGN_GPU_RENDERER §19).
	DefaultGlow = 1
	// DefaultGlowStrength and MaxGlowStrength bound the glow layer's strength,
	// a percentage of the tuned halo: 100 is the default look, 0 draws no glow
	// and 200 is the most the preference stores (DESIGN_GPU_RENDERER §19.4).
	DefaultGlowStrength = 100
	MaxGlowStrength     = 200
	// DefaultEffectSwitch is the shared default of the Enhanced effect
	// switches in the presentation block (DESIGN_GPU_RENDERER §30). Like Glow
	// they have no retail bit and start on.
	DefaultEffectSwitch = 1
	// TrailStrength scales the existing footprint and track darkening only.
	DefaultTrailStrength = 50
	MaxTrailStrength     = 100
	// DefaultEffectStrength and MaxEffectStrength bound the Enhanced ground
	// light and blast ring strengths, percentages of the tuned look
	// (DESIGN_GPU_RENDERER §30); 0 is off.
	DefaultEffectStrength = 100
	MaxEffectStrength     = 200

	DefaultGamma = 12
	// `VISUALS` `GAMMA` is a kind-4 slider whose maximum is 20; the stored
	// integer is applied as the palette factor 0.5 + g/24 [07 R-FE-01 §6].
	MaxGamma = 20
)

// The interface options page's two non-slider values. `gamespeed` is the
// `GAME` slider's store; `Interface Type` is the `LEFTCLICK` two-stage button's
// [07 R-CAM-01 §7][07 R-CAM-01 §5].
const (
	DefaultGameSpeed = 10 // gamespeed
	// The speed setter clamps the requested speed into 1..20 on signed
	// compares, so 21 — the `GAME` slider's own maximum — stores as 20
	// [07 R-CAM-01 §3].
	MinGameSpeed = 1
	MaxGameSpeed = 20
	// GameSliderMax is the runtime maximum the page opener writes into the
	// `GAME` slider record; the read-out's own floor is 1 [07 R-CAM-01 §7].
	GameSliderMax = 21
	// ScrollSliderMax, TextScrollSliderMax and MaxLinesSliderMax are the other
	// three interface sliders' runtime maxima [07 R-CAM-01 §7].
	ScrollSliderMax     = 65
	TextScrollSliderMax = 20
	MaxLinesSliderMax   = 30
	// MinScrollSpeed is the `SCREEN` read-out's own floor: a value at or below
	// one stores one [07 R-CAM-01 §7].
	MinScrollSpeed = 1

	// DefaultInterfaceType is the absent-value default of `Interface Type`
	// [07 R-CAM-01 §5].
	DefaultInterfaceType = 0
	// DefaultClock is the absent-value default of `clock`. The loader keeps
	// only the stored DWORD's low bit [02 "Settings"][07 R-CAM-01 §6].
	DefaultClock = 0
	// DefaultSwitchAlt is the absent-value default of `SwitchAlt`. The reader
	// keeps only bit 0 [07 R-CAM-01 §4].
	DefaultSwitchAlt = 0
	// InterfaceTypeLeftClick and InterfaceTypeRightClick are the two stages of
	// the `LEFTCLICK` button. They mirror the constants of the same name in
	// `internal/orders`, which is the word's consumer [07 R-CAM-01 §5].
	InterfaceTypeLeftClick  = 0
	InterfaceTypeRightClick = 1
)

// The configured per-player unit limit. Retail reads it once at start-up from
// the profile file's `[Preferences]` `UnitLimit` — established as a profile
// value and *not* a registry value, unlike everything else in this file — with
// a missing-value default of 250, then clamps it into 20..500 and keeps it as
// a sixteen-bit configured limit [02 "Unit limit"][08 R-SKIR-01 §6].
//
// Nanolathe raises the default and upper bound by user request; see
// DESIGN_CONTENT_VFS §5. The retail evidence above remains unchanged.
//
// It is stored at the top level rather than inside the Skirmish block for the
// same reason ScrollSpeed is: the Skirmish block mirrors the values retail
// keeps under its Skirmish key, and this is not one of them. Skirmish battle
// entry is nonetheless its only consumer here, because a campaign's limit is
// the map's `maxunits` instead [08 R-SKIR-01 §6].
const (
	DefaultUnitLimit = 1000 // Nanolathe policy; DESIGN_CONTENT_VFS §5.
	MinUnitLimit     = 20   // below 20 becomes 20 [08 R-SKIR-01 §6]
	MaxUnitLimit     = 3276 // ten player slices must fit positive signed 16-bit occupancy IDs.
)

// ConfiguredUnitLimit is the configured word battle entry starts from: the
// player's stored choice, or DefaultUnitLimit when there is none.
func (s Settings) ConfiguredUnitLimit() int {
	if s.UnitLimit == 0 {
		return DefaultUnitLimit
	}
	return s.UnitLimit
}

// UnitLimitSources layers the player's own unit-limit choice onto the feature
// sources a battle resolves, so a limit the player chose beats the one every
// feature table names (DESIGN_COMMUNITY_PATCH §4.1, CP-LIM-2). A command-line
// limit is always a choice and becomes the last command-line layer. A saved
// limit is any nonzero stored value, since the file records only a limit the
// player set (Settings.UnitLimit); it fills the player layer only where the
// player's own `gameplayFeatures` names no limit. With neither, the table's
// limit stays in force. Strict ignores every layer, so there the configured
// limit is used as before. The inputs are not modified.
func UnitLimitSources(player community.Overrides, commandLine []community.Overrides, commandLineLimit, savedLimit int) (community.Overrides, []community.Overrides) {
	if commandLineLimit != 0 {
		limit := commandLineLimit
		layered := make([]community.Overrides, len(commandLine), len(commandLine)+1)
		copy(layered, commandLine)
		return player, append(layered, community.Overrides{UnitLimit: &limit})
	}
	if savedLimit != 0 && player.UnitLimit == nil {
		limit := savedLimit
		player.UnitLimit = &limit
	}
	return player, commandLine
}

// The audio option values the `SOUND` and `MUSIC` options pages write
// [03 R-AUD-01 §2][03 R-AUD-01 §4]. Retail packs the first five into one
// sound-flags byte and keeps the rest as separate registry values; they stay
// separate fields here for the same reason the display option bits do.
const (
	// SoundModeOff, SoundModeMono and SoundMode3D are the three stages of the
	// `MODE` button, stored in bits 0..2. Every play gate requires a nonzero
	// mode; the value 2 sets the device's 3-D flag and any other value clears
	// it [03 R-AUD-01 §2][03 R-AUD-01 §1].
	SoundModeOff  = 0
	SoundModeMono = 1
	SoundMode3D   = 2
	// MaxSoundMode is the width of the stored field, not the button's stage
	// count: the three-stage `MODE` gadget is its only writer, but the byte
	// holds three bits [03 R-AUD-01 §2].
	MaxSoundMode = 7

	DefaultSoundMode     = 1  // `Sound Mode`
	DefaultRestoreVolume = 0  // `RestoreVolume`, bit 3
	DefaultAckFX         = 1  // `ackfx`, bit 4
	DefaultBuildFX       = 1  // `buildfx`, bit 5
	DefaultSpeechFX      = 1  // `speechfx`, bit 6
	DefaultFXVol         = 27 // `fxvol`
	DefaultMusicVol      = 32 // `musicvol`
	DefaultMixingBuffers = 8  // `MixingBuffers`
	DefaultMusicMode     = 1  // `musicmode` bit 0
	DefaultCDMode        = 4  // `cdmode`, 1..4
	DefaultUnitChat      = 10 // `unitchat`, the voice-level gauge

	// MaxFXVol and MaxMusicVol are the runtime maxima the two page openers
	// write into the `FXVOL` and `MUSICVOL` slider records. Both are 64, so a
	// knob at the end of travel reads 64 and the device level `v << 10`
	// saturates the 16-bit mixer word [03 R-AUD-01 §2].
	MaxFXVol    = 64
	MaxMusicVol = 64
	// MaxUnitChat is the ceiling of both acknowledgement gauges: the stage
	// times five, over three stages [03 R-AUD-01 §2][07 R-CAM-01 §7].
	MaxUnitChat = 10
	// MinCDMode and MaxCDMode bound `cdmode`: 1 Play All, 2 Random, 3 Repeat,
	// 4 Custom [03 R-AUD-01 §4].
	MinCDMode = 1
	MaxCDMode = 4
)

// Audio is the `SOUND` and `MUSIC` options pages' persisted block
// [03 R-AUD-01 §2][03 R-AUD-01 §4].
//
// `AckFX` and `BuildFX` are stored and displayed but gate no sound in retail —
// a bounded negative over the whole decompiled corpus — so they ride through
// here inert, exactly as they do there.
type Audio struct {
	// SoundMode is bits 0..2 of the sound-flags byte, written by `MODE`.
	SoundMode int `json:"soundMode"`
	// RestoreVolume is bit 3. No traced screen has a gadget for it; it governs
	// whether the player's system mixer levels are persisted across sessions.
	RestoreVolume int `json:"restoreVolume"`
	// AckFX and BuildFX are bits 4 and 5, written only by `RESTORE`/`UNDO`.
	AckFX   int `json:"ackFX"`
	BuildFX int `json:"buildFX"`
	// SpeechFX is bit 6, written by `SPEECH` as `stage != 0`. It is the voice
	// cue resolver's audible gate; captions are unaffected.
	SpeechFX int `json:"speechFX"`
	// FXVol is `fxvol`, the `FXVOL` gauge, 0..64.
	FXVol int `json:"fxVol"`
	// MusicVol is `musicvol`, the `MUSICVOL` gauge, 0..64.
	MusicVol int `json:"musicVol"`
	// MixingBuffers is the device voice limit. No options gadget writes it.
	MixingBuffers int `json:"mixingBuffers"`
	// MusicMode is `musicmode` bit 0, the `NOTRAK` toggle.
	MusicMode int `json:"musicMode"`
	// CDMode is `cdmode`, the `TRACKMODE` button's stage plus one.
	CDMode int `json:"cdMode"`
	// UnitChat is `unitchat`, the acknowledgement **voice** level the `SPEECH`
	// gauge writes as stage times five. Its text twin is
	// Messages.UnitChatText, which the interface page writes [07 R-CAM-01 §7].
	UnitChat int `json:"unitChat"`
}

// DefaultAudio is the block the startup reader installs when nothing is stored
// [03 R-AUD-01 §2].
func DefaultAudio() Audio {
	return Audio{
		SoundMode:     DefaultSoundMode,
		RestoreVolume: DefaultRestoreVolume,
		AckFX:         DefaultAckFX,
		BuildFX:       DefaultBuildFX,
		SpeechFX:      DefaultSpeechFX,
		FXVol:         DefaultFXVol,
		MusicVol:      DefaultMusicVol,
		MixingBuffers: DefaultMixingBuffers,
		MusicMode:     DefaultMusicMode,
		CDMode:        DefaultCDMode,
		UnitChat:      DefaultUnitChat,
	}
}

// Normalize repairs a hand-edited or truncated audio block. Zero is a stored
// choice for every bit and for both gauges — sound off, silence — so only a
// value outside the writer's own range is repaired.
func (a *Audio) Normalize() {
	if a.SoundMode < 0 || a.SoundMode > MaxSoundMode {
		a.SoundMode = DefaultSoundMode
	}
	for _, bit := range []*int{&a.RestoreVolume, &a.AckFX, &a.BuildFX, &a.SpeechFX, &a.MusicMode} {
		if *bit < 0 || *bit > 1 {
			*bit = 1
		}
	}
	if a.FXVol < 0 || a.FXVol > MaxFXVol {
		a.FXVol = DefaultFXVol
	}
	if a.MusicVol < 0 || a.MusicVol > MaxMusicVol {
		a.MusicVol = DefaultMusicVol
	}
	if a.MixingBuffers <= 0 {
		a.MixingBuffers = DefaultMixingBuffers
	}
	if a.CDMode < MinCDMode || a.CDMode > MaxCDMode {
		a.CDMode = DefaultCDMode
	}
	if a.UnitChat < 0 || a.UnitChat > MaxUnitChat {
		a.UnitChat = DefaultUnitChat
	}
}

// SoundEnabled is every play gate's first test: a nonzero sound mode
// [03 R-AUD-01 §2].
func (a Audio) SoundEnabled() bool { return a.SoundMode != SoundModeOff }

// InterfaceFlagDamageBars is bit 0 of the interface-flags word — the "label
// every unit" bit. The stored `damagebars` value and that bit are the same
// thing: at settings load the bit takes the value's low bit, and the battle
// key command flips the bit and rewrites the whole block immediately
// [07 R-HUD-03 §7][03 R-FX-01 §6].
const InterfaceFlagDamageBars = 1

// Player is one skirmish slot, holding the six Player%d* registry values.
// Controller is retail's raw row value — 0 open, 1 human, 2 computer — not the
// session package's compatibility encoding; the frontend converts at the edge.
type Player struct {
	Controller int `json:"controller"`
	Side       int `json:"side"`
	Color      int `json:"color"`
	AllyGroup  int `json:"allyGroup"`
	Metal      int `json:"metal"`
	Energy     int `json:"energy"`
	// AI is a computer row's AI, a Nanolathe lobby choice with no retail
	// registry value (docs/DESIGN_SESSIONS_AI_SAVE.md "Modern AI computer
	// player", "Per-player selection"). A Classic row stores "classic"; a
	// row without the key plays the Modern AI, so every computer row of a
	// file written before this encoding — Classic rows included, which were
	// stored without it — loads on the Modern AI (user decision
	// 2026-09-25). Normalize keeps "classic" and reads everything else as
	// Modern, which the writer omits.
	AI string `json:"ai,omitempty"`
	// Start is where the row's commander was placed on Skirmish.StartMap, a
	// Nanolathe Modern lobby choice with no retail registry value: absent
	// leaves it to Location (docs/DESIGN_SESSIONS_AI_SAVE.md "Modern chosen
	// start positions"). Normalize drops a point outside 0..StartLimit.
	Start *StartPoint `json:"start,omitempty"`
}

// StartPoint is a chosen commander start in world pixels.
type StartPoint struct {
	X int `json:"x"`
	Z int `json:"z"`
}

// StartLimit bounds a stored start point's coordinates, as
// session.StartPointLimit does a battle's.
const StartLimit = 1 << 20

// PlayerAIClassic is the stored word of a row that plays the Classic AI; a
// Modern row stores none.
const PlayerAIClassic = "classic"

// Skirmish is the SKIRMISH.GUI setup: everything retail stores under the
// Skirmish* value names plus the per-slot rows.
type Skirmish struct {
	Map            string `json:"map"` // SkirmishMap, basename without extension
	NumPlayers     int    `json:"numPlayers"`
	Difficulty     int    `json:"difficulty"`
	Location       int    `json:"location"`
	CommanderDeath int    `json:"commanderDeath"`
	Mapping        int    `json:"mapping"`
	LineOfSight    int    `json:"lineOfSight"`
	LOSType        int    `json:"losType"`
	// AlliedSight is the Allied Sight option, a Nanolathe lobby choice with
	// no retail registry value: teammates share sight and radar. Absent is
	// false, retail's separate sight (docs/DESIGN_SESSIONS_AI_SAVE.md
	// "Modern allied sight").
	AlliedSight bool `json:"alliedSight,omitempty"`
	// StartMap is the map the rows' start points were placed on; a load for
	// another map drops them, since a point means nothing elsewhere.
	StartMap string   `json:"startMap,omitempty"`
	Players  []Player `json:"players"`
}

// ModSelection is the settings key `mod`: one mod's id and, optionally, its
// version; an empty version selects the newest installed one
// (docs/DESIGN_MODS_MUTATORS.md §4.3).
type ModSelection struct {
	ID      string `json:"id,omitempty"`
	Version string `json:"version,omitempty"`
}

// AddonSelection is one entry of the settings key `addons`: an official
// add-on's id and version (docs/DESIGN_MODS_MUTATORS.md §5.7).
type AddonSelection struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

// NormalizeAddons trims each entry, drops one without an id or version, keeps
// the last version stated for an id and orders the result by id. An empty
// result is nil.
func NormalizeAddons(in []AddonSelection) []AddonSelection {
	byID := make(map[string]AddonSelection, len(in))
	for _, a := range in {
		a.ID, a.Version = strings.TrimSpace(a.ID), strings.TrimSpace(a.Version)
		if a.ID != "" && a.Version != "" {
			byID[a.ID] = a
		}
	}
	if len(byID) == 0 {
		return nil
	}
	out := make([]AddonSelection, 0, len(byID))
	for _, a := range byID {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// ModernAI is the `modernAI` block: key=value parameters for the Modern AI
// computer players' brain, applied to every computer player, by the battle's
// difficulty and by lobby slot. For each key the most specific layer that
// names it wins: the slot's, then the difficulty's, then All.
type ModernAI struct {
	// All applies to every computer player.
	All AIParams `json:"all,omitempty"`
	// Difficulty applies by the battle's difficulty, keyed "easy", "medium"
	// or "hard".
	Difficulty map[string]AIParams `json:"difficulty,omitempty"`
	// Players applies to one slot, keyed "1" to "10" as the lobby numbers
	// its rows.
	Players map[string]AIParams `json:"players,omitempty"`
}

// IsZero reports a block that configures nothing; the writer omits it.
func (m ModernAI) IsZero() bool {
	return len(m.All) == 0 && len(m.Difficulty) == 0 && len(m.Players) == 0
}

// AIParams is one layer of the `modernAI` block: brain keys and their
// values. A value may be written as a JSON string or a number, and is kept
// as its text; the writer spells every value as a string.
type AIParams map[string]string

// UnmarshalJSON accepts string and number values.
func (p *AIParams) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if raw == nil {
		*p = nil
		return nil
	}
	out := make(AIParams, len(raw))
	for key, value := range raw {
		var text string
		if err := json.Unmarshal(value, &text); err == nil {
			out[key] = text
			continue
		}
		var number json.Number
		if err := json.Unmarshal(value, &number); err == nil {
			out[key] = number.String()
			continue
		}
		return fmt.Errorf("settings: modernAI value %s for %q is not a string or a number", value, key)
	}
	*p = out
	return nil
}

// Settings is the whole persisted block.
type Settings struct {
	// Gameplay is the selected rule set: `modern`, `strict-3.1`, or the name
	// of a set this build registered. Normalize keeps a name this build can
	// select and falls back to Modern otherwise, so a file written by a build
	// that linked a set the running one does not — or a hand-edited typo —
	// starts under the default instead of failing to load
	// (docs/DESIGN_GAMEPLAY_RULES.md §8).
	Gameplay         gameplay.Mode       `json:"gameplay"`
	GameplayFeatures community.Overrides `json:"gameplayFeatures,omitempty"`
	BuilderOptions   BuilderOptions      `json:"builderOptions"`
	// ContentProfile is the saved form of --mod-config: the path of a
	// nanolathe-mod.json whose content section and rules apply when no mod is
	// selected (a manual --root stack, or the base install), or empty for
	// none. A selected mod's own config always wins. A value naming one of
	// the removed built-in profiles (prota, zero, escalation, mayhem, retail)
	// is ignored with a notice; nothing detects content
	// (docs/DESIGN_MODS_MUTATORS.md §4.3).
	ContentProfile string `json:"contentProfile,omitempty"`
	// Mutators is the selected mutator set, each key mapped to its canonical
	// factor spelling, e.g. {"buildSpeed": "2"} (docs/DESIGN_MODS_MUTATORS.md
	// §6.6). It is kept verbatim: this package does not import content, so a
	// reader parses it with content.ParseMutators and reports an invalid entry
	// there. A command-line --mutator wins over it.
	Mutators map[string]string `json:"mutators,omitempty"`
	// Restrictions is the unit-restriction setting, each canonical unit key
	// mapped to its count, e.g. {"armkrog": 0, "armpw": 20}
	// (docs/DESIGN_MODS_MUTATORS.md §15.9). Like Mutators it is kept
	// verbatim: the reader parses it with content.ParseRestrictions and
	// leaves out of a battle, with a notice, an entry it cannot read or the
	// running content cannot take, while the entry stays in the file
	// (§15.3). Unlike the mutators it names one content set's units, so it is
	// a mod-scoped, atomic path (layers.go): a mod's layer that states a set
	// replaces the base set whole, and a mod without one plays the base set.
	// A command-line --restrict wins over it.
	Restrictions map[string]int `json:"restrictions,omitempty"`
	// Mod is the saved mod choice (docs/DESIGN_MODS_MUTATORS.md §4.3). It is
	// only stored and round-tripped here; the mod library resolves it. The
	// zero value selects no mod and is omitted from the file.
	Mod ModSelection `json:"mod,omitzero"`
	// Addons are the enabled official add-ons (docs/DESIGN_MODS_MUTATORS.md
	// §5.7), one version per id, in id order. Like Mod it is the player's
	// own choice, never a mod's layer; the add-on library resolves it.
	Addons []AddonSelection `json:"addons,omitempty"`
	// ModernAI is the settings key `modernAI`: parameters for the Modern AI
	// computer players' brain, in three layers
	// (docs/DESIGN_SESSIONS_AI_SAVE.md "Modern AI computer player",
	// "Configuration"). No screen edits it; it is kept verbatim and written
	// back unchanged. This package does not know the keys: the desktop
	// command checks every layer at start-up and refuses to start on a bad
	// one. A --ai flag wins over it.
	ModernAI ModernAI `json:"modernAI,omitzero"`
	// ControlsOffered lists the content whose recommended settings (a
	// controls preset) the player has already been offered, one entry per mod
	// id, or `profile:<name>` for a content profile mounted without a mod
	// (docs/DESIGN_MODS_MUTATORS.md §4.3). The offer is made once per entry,
	// whatever the answer.
	ControlsOffered []string `json:"controlsOffered,omitempty"`
	// ModLockOverrides lists the mod ids whose rule lock the player has
	// overridden on the Nanolathe screen, accepting the warning that a future
	// network game may refuse the combination (docs/DESIGN_MODS_MUTATORS.md
	// §4.3 "Overriding a rule lock"). A listed mod no longer raises the rules
	// to its minimum.
	ModLockOverrides []string `json:"modLockOverrides,omitempty"`
	// OnlineServer is the online screen's last server as the player typed
	// it; empty selects the default (docs/DESIGN_MULTIPLAYER.md §16.6.2).
	// It is stored verbatim; the desktop command validates it when used.
	OnlineServer string `json:"onlineServer,omitempty"`
	// Nickname is the player's display name for online games, which the
	// room's other players see and which names the player's row of every
	// online battle (docs/DESIGN_MULTIPLAYER.md §16.6.2); empty chooses none,
	// and the battle names the row "Player n". Retail's registry keeps a
	// `Nickname` of its own, empty by default. Normalize drops a name
	// ValidNickname refuses. Its one writer is StoreNickname: the frontend's
	// whole-block writes do not carry it, so SaveTo keeps the stored name
	// whenever the block it writes names none.
	Nickname string `json:"nickname,omitempty"`
	// KeyBindings is the player's keyboard profile and rebound actions
	// (keybindings.go).
	KeyBindings KeyBindings `json:"keyBindings,omitzero"`
	// ModSettings holds, per mod id, the player's own changes while playing
	// that mod: a patch over the base block and the mod's recommendations,
	// limited to the mod-scoped paths (layers.go,
	// docs/DESIGN_MODS_MUTATORS.md §4.6). The base block above is what the
	// original game plays.
	ModSettings map[string]json.RawMessage `json:"modSettings,omitempty"`
	// Presets are the player's saved sets of mod-scoped settings (layers.go).
	Presets []Preset `json:"presets,omitempty"`
	Version int      `json:"version"`
	// Fullscreen is Nanolathe's desktop presentation preference, independent of
	// retail display options. Absent in older settings files means windowed.
	Fullscreen bool `json:"fullscreen"`
	// Monitor identifies a host display by name and same-name occurrence.
	// Empty selects the system primary; disconnected choices are retained.
	Monitor string `json:"monitor,omitempty"`
	// Language is the interface language (internal/i18n, docs/DESIGN_I18N.md): a language
	// code such as `ukrainian`, or empty for English, the language the
	// interface is written in. It is presentation only. Normalize keeps it
	// verbatim apart from case and surrounding space; a code this build has
	// no catalog for starts in English with a notice where it is selected,
	// and a --language flag wins over it for one run.
	Language string `json:"language,omitempty"`
	// Presentation selects Nanolathe's executor and presentation cap, separate
	// from the retail display options (DESIGN_GPU_RENDERER §13.5, §14.6).
	Presentation Presentation `json:"presentation"`
	// Difficulty is retail's top-level "Difficulty" value, the campaign and
	// mission setting. It is separate from Skirmish.Difficulty, which retail
	// keeps as its own "SkirmishDifficulty" value.
	Difficulty  int `json:"difficulty"`
	ScrollSpeed int `json:"scrollSpeed"` // scrollspeed [02 "Settings"] [07 §10] C2
	// DamageBars is the stored `damagebars` value. Only its low bit is read:
	// it becomes bit 0 of the interface-flags word [03 R-FX-01 §6].
	DamageBars int `json:"damagebars"`
	// UnitLimit is the configured per-player unit limit, the profile file's
	// `[Preferences] UnitLimit` [02 "Unit limit"][08 R-SKIR-01 §6]. It sizes
	// the unit pool at skirmish battle entry [05 R-SHARE-01 §7]; a campaign
	// mission keeps its own `maxunits`. Retail's skirmish lobby has no gadget
	// for it; the Nanolathe screen's Unit limit card edits it, and the stored
	// value reaches the session unchanged.
	//
	// Zero means the player chose none: the file omits the key, battle entry
	// takes a feature table's limit where one applies and DefaultUnitLimit
	// otherwise (ConfiguredUnitLimit, UnitLimitSources). The default is never
	// written back, so a stored value is always the player's own choice.
	UnitLimit int `json:"unitLimit,omitempty"`
	// Display is the `DisplaymodeWidth`/`DisplaymodeHeight` pair and the six
	// visual option values the `VISUALS` page writes [07 R-FE-01 §6].
	Display Display `json:"display"`
	// Audio is the `SOUND` and `MUSIC` pages' block [03 R-AUD-01 §2].
	Audio Audio `json:"audio"`
	// GameSpeed is `gamespeed`, the interface page's `GAME` slider
	// [07 R-CAM-01 §7].
	GameSpeed int `json:"gameSpeed"`
	// InterfaceType is the `Interface Type` word the interface page's
	// `LEFTCLICK` button writes [07 R-CAM-01 §5].
	InterfaceType int `json:"interfaceType"`
	// SwitchAlt selects the digit-key mux. Only bit 0 is retained: clear maps
	// plain digits to build pages, set maps Alt+digits to build pages
	// [07 R-CAM-01 §4].
	SwitchAlt int `json:"switchAlt"`
	// Clock is the persisted stand-alone battle-clock switch. Only bit 0 is
	// retained and the `Clock` chat command rewrites it immediately
	// [02 "Settings"][07 R-CAM-01 §6].
	Clock int `json:"clock"`
	// Messages is the message-column ring configuration: `textlines`,
	// `textscroll`, `screenchat` and `unitchattext` [02 §3][07 R-FE-01 §11].
	Messages Messages `json:"messages"`
	Skirmish Skirmish `json:"skirmish"`
}

// Messages is the message-column ring configuration. All four values are
// legitimate to store as zero — a zero `textlines` disables ring storage
// outright [07 R-FE-01 §11] — so their defaults are installed by Defaults()
// rather than treated as absent by Normalize.
type Messages struct {
	// TextLines is `textlines`, the message ring's line budget
	// [07 R-HUD-03 §14.3].
	TextLines int `json:"textLines"`
	// TextScroll is `textscroll`; a line's age limit is
	// (textscroll+1)*30 simulation ticks [07 R-HUD-03 §14.3].
	TextScroll int `json:"textScroll"`
	// ScreenChat is `screenchat`: nonzero draws every message class, zero
	// retains only classes 1, 4 and 8 [07 R-HUD-03 §14.4].
	ScreenChat int `json:"screenChat"`
	// UnitChatText is `unitchattext`, the caption priority gauge: a status
	// caption is admitted when `10 - unitchattext < priority`
	// [07 R-HUD-03 §14.1].
	UnitChatText int `json:"unitChatText"`
}

// DefaultMessages is the block the startup reader installs when nothing is
// stored [02 §3].
func DefaultMessages() Messages {
	return Messages{
		TextLines:    DefaultTextLines,
		TextScroll:   DefaultTextScroll,
		ScreenChat:   DefaultScreenChat,
		UnitChatText: DefaultUnitChatText,
	}
}

// Normalize repairs a negative stored value, the one thing decoding cannot
// rule out on its own; zero is a legitimate choice for every field here and
// is left alone.
func (m *Messages) Normalize() {
	if m.TextLines < 0 {
		m.TextLines = DefaultTextLines
	}
	if m.TextScroll < 0 {
		m.TextScroll = DefaultTextScroll
	}
	if m.ScreenChat < 0 {
		m.ScreenChat = DefaultScreenChat
	}
	if m.UnitChatText < 0 {
		m.UnitChatText = DefaultUnitChatText
	}
}

// Radar dot styles are the persisted main-view choices of Nanolathe's Modern
// policy (DESIGN_INTERFACE_HUD_INPUT "Modern radar dots").
const (
	RadarDotsNone       = 0
	RadarDotsVisible    = 1
	RadarDotsAttackable = 2
)

// Chrome scale preferences (DESIGN_INTERFACE_HUD_INPUT "Modern UI scale").
const (
	ChromeScaleAuto = 0
	MaxChromeScale  = 2
)

// Periodic autosave interval preferences, in minutes of game time
// (DESIGN_SESSIONS_AI_SAVE §5, "Autosave, quick save and quick load").
// AutosaveOff turns the periodic autosave off; the default keeps the ten
// minutes issue #146 introduced. MaxAutosaveMinutes, a day, only bounds a
// hand-edited value so the tick arithmetic cannot overflow.
const (
	AutosaveOff            = 0
	DefaultAutosaveMinutes = 10
	MaxAutosaveMinutes     = 24 * 60
)

// Presentation holds Nanolathe's host presentation preferences
// (DESIGN_GPU_RENDERER §13.5, §14.6). FPS zero follows the display refresh;
// positive values cap modern presentation without changing the simulation.
type Presentation struct {
	// Negative snap radii select the content table's default; zero disables.
	MexSnapRadius        int    `json:"mexSnapRadius"`
	WreckSnapRadius      int    `json:"wreckSnapRadius"`
	BuildRotateKey       string `json:"buildRotateKey"`
	ClickSnapOverrideKey string `json:"clickSnapOverrideKey"`
	BuildRotationOverlay int    `json:"buildRotationOverlay"`
	NanoframePreview     int    `json:"nanoframePreview"` // 0 pulse, 1 full, 2 wire, 3 off (DESIGN_GPU_RENDERER §37).
	QueuedOrderDrag      int    `json:"queuedOrderDrag"`
	// BuildDrag lets a left drag while placing a structure lay a row, and
	// Alt a grid, in the Enhanced renderer (DESIGN_INTERFACE_HUD_INPUT §3.11);
	// off, each click places one site. On by default.
	BuildDrag int `json:"buildDrag"`
	// BuildRadial opens the cursor-centred two-level build menu on the
	// middle button while a builder's page is selected
	// (DESIGN_INTERFACE_HUD_INPUT §3.18). Off by default: the middle button
	// keeps its camera-drag pan and input is unchanged.
	BuildRadial int `json:"buildRadial"`
	// StrategicIconStyle selects Modern generated icons or community art
	// (DESIGN_GPU_RENDERER §18); StrategicIconConfig retains the art path.
	StrategicIconStyle  int        `json:"strategicIconStyle"`
	StrategicIconConfig string     `json:"strategicIconConfig"`
	TeamColorNanolathe  int        `json:"teamColorNanolathe"`
	PlayerStreamColors  [10]string `json:"playerStreamColors"`
	PlayerFrameColors   [10]string `json:"playerFrameColors"`

	CommunityCounters int `json:"communityCounters"`
	ReloadBars        int `json:"reloadBars"`
	VeteranLabels     int `json:"veteranLabels"`
	GroupNumbers      int `json:"groupNumbers"`
	AlliedResources   int `json:"alliedResources"`
	WeatherReport     int `json:"weatherReport"`
	// RadarDots chooses sensor-only markers in the Enhanced main view under
	// Modern gameplay (DESIGN_INTERFACE_HUD_INPUT "Modern radar dots").
	// Visible dots is the default; zero explicitly disables them.
	RadarDots int `json:"radarDots"`
	// UIScale magnifies the Modern renderer's battle chrome — sidebar,
	// minimap and the top and bottom bars (DESIGN_INTERFACE_HUD_INPUT "Modern
	// UI scale"): ChromeScaleAuto, the default, follows the window height; 1
	// to MaxChromeScale is fixed.
	UIScale int `json:"uiScale"`
	// LegacySidebarScale keeps the retired key in the schema used to validate
	// mod configs. UnmarshalJSON migrates it before decoding, and Normalize
	// clears it, so ordinary settings never retain or write the retired key.
	LegacySidebarScale int `json:"sidebarScale,omitempty"`

	Renderer string `json:"renderer"`
	FPS      int    `json:"fps"`
	// ZoomStyle selects the default camera, continuous zoom, steps or no zoom
	// (DESIGN_GPU_RENDERER §16). Explicit choices are host preferences.
	ZoomStyle int `json:"zoomStyle"`
	// ZoomLockPercent is the preferred sticky factor for Modern camera input.
	// One percent steps avoid storing a floating-point preference (§16.6).
	ZoomLockPercent int `json:"zoomLockPercent"`
	// ExpandedSidebar is retained for settings compatibility. Legacy Off loads
	// as six items with no inline Orders-page controls (interface design §3.3).
	ExpandedSidebar int `json:"expandedSidebar"`
	// SidebarOrders shows supplementary Orders-page controls when they fit
	// alongside the required build capacity (interface design §3.3).
	SidebarOrders int `json:"sidebarOrders"`
	// Arrival enables the Enhanced battle opening (GPU design §36).
	Arrival int `json:"arrival"`
	// PlacementWeaponRanges shows authored weapon ranges at a prospective
	// building site (GPU design §20).
	PlacementWeaponRanges int `json:"placementWeaponRanges"`
	// ShowRanges retains the Modern renderer's +showranges choice; -1 uses
	// the content profile's initial value (GPU design §20).
	ShowRanges int `json:"showRanges"`
	// BuildMenuPageSize selects a fixed number of product cells, or zero for
	// Free flow. Negative one inherits the content recommendation; every
	// explicit choice, including zero, overrides it (interface design §3.3).
	BuildMenuPageSize int `json:"buildMenuPageSize"`
	// CommunitySelection chooses Retail (0), Community (1), or Zero (2)
	// selection controls (DESIGN_INTERFACE_HUD_INPUT §3.13). It is host input
	// policy, independent of gameplay and renderer selection.
	CommunitySelection int `json:"communitySelection"`
	// FactoryHundredBatch enables Ctrl+Shift batches of 100 factory products.
	// Alt keeps its batch of 20, and stockpile buttons keep their own counts.
	FactoryHundredBatch int `json:"factoryHundredBatch"`
	// DoubleClickSelection enables the community patch's on-screen same-type
	// selection for a native left- or right-double-click record.
	DoubleClickSelection int `json:"doubleClickSelection"`
	// The Enhanced effect switches (DESIGN_GPU_RENDERER §30). They are
	// Nanolathe options with no retail bit, read only by the modern recorder
	// and executor, and stored as integers for the same reason the display
	// bits are: a stored 0 is "off" and is kept, so only a negative value is
	// repaired. A file that omits a key keeps the default, because the loader
	// decodes over the defaults [02 "Settings"].
	//
	// Every switch is independent and toggles exactly one treatment; none is
	// off because another is. The keys an earlier build wrote for the retired
	// family masters (`water`, `lighting`, `distortion`, `marks`) and for the
	// combined `hotWrecks` switch are read once, by UnmarshalJSON, and never
	// written again.
	//
	// WaterSurface is the surface shading: tint, depth, damp shore band,
	// shallow tint, and the seabed decals it shades.
	WaterSurface int `json:"waterSurface"`
	// WaterMotion is the moving surface — drift, churn and gusts — and the
	// underwater refraction; off leaves a still surface.
	WaterMotion int `json:"waterMotion"`
	// WaterFoam is shore and building foam and wet foam marks.
	WaterFoam int `json:"waterFoam"`
	// HovercraftLandWash is the existing dry-ground hovercraft spray (§26.3).
	HovercraftLandWash int `json:"hovercraftLandWash"`
	// WaterReflections is the screen-space reflections, reflected explosions
	// included.
	WaterReflections int `json:"waterReflections"`
	// ModelLight is the battle light on models and smoke.
	ModelLight int `json:"modelLight"`
	// GroundLight is the ground light pools and the short terrain flash.
	GroundLight int `json:"groundLight"`
	// GroundLightStrength scales the ground pools' intensity, a percentage of
	// the tuned look, 0..MaxEffectStrength; 0 draws none.
	GroundLightStrength int `json:"groundLightStrength"`
	// Player glow source amounts multiply the content families independently
	// (DESIGN_GPU_RENDERER §19.4). Zero emits nothing; 100 is the tuned look.
	WeaponGlowStrength    int `json:"weaponGlowStrength"`
	ExplosionGlowStrength int `json:"explosionGlowStrength"`
	NanoGlowStrength      int `json:"nanoGlowStrength"`
	// Finish is the metal/paint material finishes.
	Finish int `json:"finish"`
	// Glint is the metallic glint.
	Glint int `json:"glint"`
	// BlastRings is the explosion distortion rings.
	BlastRings int `json:"blastRings"`
	// BlastRingStrength scales the rings' distortion amplitude, a percentage
	// of the tuned look, 0..MaxEffectStrength; 0 draws none.
	BlastRingStrength int `json:"blastRingStrength"`
	// FireShimmer is the burning-vegetation heat shimmer.
	FireShimmer int `json:"fireShimmer"`
	// WreckGlow is a fresh wreck's cooling emission colour and the light it
	// gives off.
	WreckGlow int `json:"wreckGlow"`
	// WreckShimmer is the heat-wave distortion plume above a fresh wreck.
	WreckShimmer int `json:"wreckShimmer"`
	// Scorch is the fading scorch marks.
	Scorch int `json:"scorch"`
	// SoftShadows is the aircraft soft shadows; off, aircraft keep the
	// ordinary hard silhouette shadow.
	SoftShadows int `json:"softShadows"`
	// ShadowSoftness scales the altitude-dependent aircraft shadow radius,
	// 0..MaxEffectStrength; zero keeps the ordinary silhouette (§34).
	ShadowSoftness int `json:"shadowSoftness"`
	// Supersample is the Enhanced model supersampling: every unit, structure
	// and wreck rasterized at twice the resolution and resolved by coverage,
	// so edges blend. Off, models are drawn at the native step with whole
	// pixel edges, as Classic draws its mobile units.
	Supersample int `json:"supersample"`
	// TrailStrength is a percentage of the trail layer's tuned peak opacity.
	// It alone governs the trail layer: zero is off.
	TrailStrength int `json:"trailStrength"`

	// Overview and the Megamap* keys are the optional megamap overview
	// (DESIGN_INTERFACE_HUD_INPUT §3.15; megamap.go).
	Overview               int     `json:"overview"`
	MegamapWheel           int     `json:"megamapWheel"`
	MegamapWheelMove       int     `json:"megamapWheelMove"`
	MegamapDoubleClickMove int     `json:"megamapDoubleClickMove"`
	MegamapFlash           int     `json:"megamapFlash"`
	MegamapRadarMinimum    int     `json:"megamapRadarMinimum"`
	MegamapSonarMinimum    int     `json:"megamapSonarMinimum"`
	MegamapSonarJamMinimum int     `json:"megamapSonarJamMinimum"`
	MegamapAntiNukeMinimum int     `json:"megamapAntiNukeMinimum"`
	PlayerDotColors        [10]int `json:"playerDotColors"`
	// The eight `Megamap*Color` ring colours: -1 keeps the ring's research
	// default, any other value is the palette index it draws in.
	MegamapWeapon1Color  int `json:"megamapWeapon1Color"`
	MegamapWeapon2Color  int `json:"megamapWeapon2Color"`
	MegamapWeapon3Color  int `json:"megamapWeapon3Color"`
	MegamapRadarColor    int `json:"megamapRadarColor"`
	MegamapSonarColor    int `json:"megamapSonarColor"`
	MegamapRadarJamColor int `json:"megamapRadarJamColor"`
	MegamapSonarJamColor int `json:"megamapSonarJamColor"`
	MegamapAntinukeColor int `json:"megamapAntinukeColor"`
	// AlliedDotSwatches draws each allied resource row's 8×8 player-colour
	// square (DESIGN_INTERFACE_HUD_INPUT §3.15).
	AlliedDotSwatches int `json:"alliedDotSwatches"`

	// VictoryCue plays the `Victory Condition` alias when the local viewer's
	// won result first shows, as ProTA 4.8 does for every win
	// (DESIGN_INTERFACE_HUD_INPUT §3.16). Zero, the default, is retail: only
	// the campaign trigger cue plays [08 R-TRIG-01 §8].
	VictoryCue int `json:"victoryCue"`

	// AutosaveMinutes is how often a live battle is written to the Autosave
	// slot, in minutes of game time; AutosaveOff turns the periodic autosave
	// off (DESIGN_SESSIONS_AI_SAVE §5). Leaving a battle still autosaves.
	// A file that omits the key keeps DefaultAutosaveMinutes.
	AutosaveMinutes int `json:"autosaveMinutes"`
}

// DefaultPresentation selects the modern executor with a 60 FPS cap and every
// Enhanced effect on.
func DefaultPresentation() Presentation {
	return Presentation{
		Renderer: "modern", FPS: 60, ExpandedSidebar: 1, SidebarOrders: 1, BuildMenuPageSize: -1, GroupNumbers: 1, Arrival: 1, PlacementWeaponRanges: 1, ShowRanges: -1,
		ZoomStyle: ZoomDefault, ZoomLockPercent: ZoomLockDefaultPercent, StrategicIconStyle: StrategicIconsModern,
		RadarDots:     RadarDotsVisible,
		MexSnapRadius: -1, WreckSnapRadius: -1, BuildRotateKey: "/", ClickSnapOverrideKey: "alt", BuildRotationOverlay: 1, BuildDrag: 1,
		WaterSurface: DefaultEffectSwitch, WaterMotion: DefaultEffectSwitch, WaterFoam: DefaultEffectSwitch, HovercraftLandWash: DefaultEffectSwitch, WaterReflections: DefaultEffectSwitch,
		ModelLight: DefaultEffectSwitch, GroundLight: DefaultEffectSwitch, GroundLightStrength: DefaultEffectStrength,
		WeaponGlowStrength: DefaultEffectStrength, ExplosionGlowStrength: DefaultEffectStrength, NanoGlowStrength: DefaultEffectStrength,
		Finish: DefaultEffectSwitch, Glint: DefaultEffectSwitch,
		BlastRings: DefaultEffectSwitch, BlastRingStrength: DefaultEffectStrength,
		FireShimmer: DefaultEffectSwitch, WreckGlow: DefaultEffectSwitch, WreckShimmer: DefaultEffectSwitch,
		Scorch:      DefaultEffectSwitch,
		SoftShadows: DefaultEffectSwitch, ShadowSoftness: DefaultEffectStrength,
		Supersample:   DefaultEffectSwitch,
		TrailStrength: DefaultTrailStrength,
		MegamapWheel:  1, MegamapWheelMove: 1, MegamapFlash: 1,
		PlayerDotColors:     DefaultPlayerDotColors,
		MegamapWeapon1Color: MegamapColorDefault, MegamapWeapon2Color: MegamapColorDefault, MegamapWeapon3Color: MegamapColorDefault,
		MegamapRadarColor: MegamapColorDefault, MegamapSonarColor: MegamapColorDefault,
		MegamapRadarJamColor: MegamapColorDefault, MegamapSonarJamColor: MegamapColorDefault,
		MegamapAntinukeColor: MegamapColorDefault,
		AutosaveMinutes:      DefaultAutosaveMinutes,
	}
}

// Normalize repairs unsupported values while preserving the CLI's display
// refresh choice (zero) and arbitrary positive presentation caps. The effect
// switches are booleans, so only a negative value is repaired.
func (p *Presentation) Normalize() {
	if p.RadarDots < RadarDotsNone || p.RadarDots > RadarDotsAttackable {
		p.RadarDots = RadarDotsVisible
	}
	p.LegacySidebarScale = 0
	if p.UIScale < ChromeScaleAuto {
		p.UIScale = ChromeScaleAuto
	}
	p.UIScale = min(p.UIScale, MaxChromeScale)
	if p.AutosaveMinutes < AutosaveOff {
		p.AutosaveMinutes = DefaultAutosaveMinutes
	}
	p.AutosaveMinutes = min(p.AutosaveMinutes, MaxAutosaveMinutes)
	if p.NanoframePreview < 0 || p.NanoframePreview > 3 {
		p.NanoframePreview = 0
	}
	if p.MexSnapRadius < 0 {
		p.MexSnapRadius = -1
	}
	if p.WreckSnapRadius < 0 {
		p.WreckSnapRadius = -1
	}
	if p.BuildRotateKey == "" {
		p.BuildRotateKey = "/"
	}
	if p.ClickSnapOverrideKey == "" {
		p.ClickSnapOverrideKey = "alt"
	}

	if p.Renderer != "classic" && p.Renderer != "modern" {
		p.Renderer = DefaultPresentation().Renderer
	}
	if p.FPS < 0 {
		p.FPS = DefaultPresentation().FPS
	}
	if p.ExpandedSidebar < 0 {
		p.ExpandedSidebar = DefaultPresentation().ExpandedSidebar
	}
	if p.ExpandedSidebar == 0 {
		// The retired Original choice is now the same six-item layout with
		// Orders-page controls kept on their dedicated page (HUD §3.3).
		p.ExpandedSidebar, p.BuildMenuPageSize, p.SidebarOrders = 1, 6, 0
	}
	if p.BuildMenuPageSize < -1 {
		p.BuildMenuPageSize = -1
	}
	if p.SidebarOrders < 0 {
		p.SidebarOrders = DefaultPresentation().SidebarOrders
	}
	if p.CommunitySelection < 0 || p.CommunitySelection > 2 {
		p.CommunitySelection = 0
	}
	for _, value := range []*int{&p.FactoryHundredBatch, &p.DoubleClickSelection, &p.CommunityCounters, &p.ReloadBars, &p.VeteranLabels, &p.GroupNumbers, &p.AlliedResources, &p.WeatherReport, &p.BuildRotationOverlay, &p.QueuedOrderDrag, &p.BuildDrag, &p.BuildRadial, &p.TeamColorNanolathe, &p.VictoryCue, &p.AlliedDotSwatches} {
		if *value < 0 {
			*value = 0
		} else {
			*value &= 1
		}
	}
	for _, value := range []*int{&p.Arrival, &p.PlacementWeaponRanges} {
		if *value < 0 {
			*value = 1
		} else {
			*value &= 1
		}
	}
	if p.ShowRanges < 0 {
		p.ShowRanges = -1
	} else {
		p.ShowRanges &= 1
	}
	for _, value := range p.effectSwitches() {
		if *value < 0 {
			*value = DefaultEffectSwitch
		}
	}
	if p.TrailStrength < 0 {
		p.TrailStrength = DefaultTrailStrength
	} else if p.TrailStrength > MaxTrailStrength {
		p.TrailStrength = MaxTrailStrength
	}
	for _, value := range []*int{&p.GroundLightStrength, &p.BlastRingStrength, &p.WeaponGlowStrength, &p.ExplosionGlowStrength, &p.NanoGlowStrength, &p.ShadowSoftness} {
		if *value < 0 {
			*value = DefaultEffectStrength
		} else if *value > MaxEffectStrength {
			*value = MaxEffectStrength
		}
	}
	p.normalizeMegamap()
	p.normalizeZoom()
}

// effectSwitches lists every Enhanced effect switch Normalize repairs
// (DESIGN_GPU_RENDERER §30). The strengths are percentages, repaired on their
// own.
func (p *Presentation) effectSwitches() []*int {
	return []*int{
		&p.WaterSurface, &p.WaterMotion, &p.WaterFoam, &p.WaterReflections, &p.HovercraftLandWash,
		&p.ModelLight, &p.GroundLight,
		&p.Finish, &p.Glint,
		&p.BlastRings, &p.FireShimmer, &p.WreckGlow, &p.WreckShimmer,
		&p.Scorch,
		&p.SoftShadows,
		&p.Supersample,
	}
}

// presentationFields decodes a Presentation with the ordinary field rules;
// UnmarshalJSON wraps it so retired presentation keys can be read beside it.
type presentationFields Presentation

// migrateUIScale renames the sidebar-only key within one incoming layer,
// before precedence or filtering (DESIGN_INTERFACE_HUD_INPUT "Modern UI
// scale"). Presence decides which key wins, so an explicit Auto stays zero.
// Both the typed decoder and raw layer operations use the same migration.
func migrateUIScale[T any](fields map[string]T) bool {
	legacy, ok := fields["sidebarScale"]
	if !ok {
		return false
	}
	if _, current := fields["uiScale"]; !current {
		fields["uiScale"] = legacy
	}
	delete(fields, "sidebarScale")
	return true
}

// UnmarshalJSON decodes the block over the values already in p — the loader
// starts from the defaults, so an omitted key keeps its default — and then
// applies the retired effect keys (DESIGN_GPU_RENDERER §30). An earlier build
// stored `water`, `lighting`, `distortion` and `marks` as family masters whose
// 0 turned the whole family off, and `hotWrecks` as one switch for the wreck
// glow and shimmer. A stored 0 is honoured once, by turning every switch the
// key covered off (`marks` also sets the trail strength to 0, the trail
// layer's off); any other value was "on" and changes nothing. The keys have no
// field, so the next save does not write them.
func (p *Presentation) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if migrateUIScale(fields) {
		var err error
		data, err = json.Marshal(fields)
		if err != nil {
			return err
		}
	}
	p.LegacySidebarScale = 0
	if err := json.Unmarshal(data, (*presentationFields)(p)); err != nil {
		return err
	}
	var retired struct {
		Water      *int `json:"water"`
		Lighting   *int `json:"lighting"`
		Distortion *int `json:"distortion"`
		Marks      *int `json:"marks"`
		HotWrecks  *int `json:"hotWrecks"`
	}
	if err := json.Unmarshal(data, &retired); err != nil {
		return err
	}
	off := func(master *int, family ...*int) {
		if master == nil || *master != 0 {
			return
		}
		for _, v := range family {
			*v = 0
		}
	}
	off(retired.Water, &p.WaterSurface, &p.WaterMotion, &p.WaterFoam, &p.WaterReflections, &p.HovercraftLandWash)
	off(retired.Lighting, &p.ModelLight, &p.GroundLight)
	off(retired.Distortion, &p.BlastRings, &p.FireShimmer, &p.WreckGlow, &p.WreckShimmer)
	off(retired.Marks, &p.Scorch, &p.TrailStrength)
	off(retired.HotWrecks, &p.WreckGlow, &p.WreckShimmer)
	return nil
}

// Display is the `VISUALS` page's persisted block. The two size values are
// retail's `DisplaymodeWidth`/`DisplaymodeHeight`; the six option values are
// display-option-word bits, kept as separate registry values because that is
// how retail stores them
// [07 R-FE-01 §6][02 R-KEYS-01 §5].
type Display struct {
	Width  int `json:"width"`
	Height int `json:"height"`
	// AntiAlias is `Anti-Alias`, bit 1 of the display option word.
	AntiAlias int `json:"antiAlias"`
	// Shadows / FeatureShadows / VehicleShadows are bits 2, 4 and 3. One
	// control writes all three, but they stay separate values so a file
	// written by a build that later separates them is not silently collapsed.
	Shadows        int `json:"shadows"`
	FeatureShadows int `json:"featureShadows"`
	VehicleShadows int `json:"vehicleShadows"`
	// Shading is bit 5.
	Shading int `json:"shading"`
	// DitheredFog is bit 6. Its only options-page writer is front-end
	// RESTORE; the Dither command toggles it in battle.
	DitheredFog int `json:"ditheredFog"`
	// Glow is the Enhanced glow layer (bloom) of docs/DESIGN_GPU_RENDERER.md
	// §19: a Nanolathe option the modern executor alone reads. It has no
	// retail bit and is persisted only here; a file that omits it keeps the
	// default, because the loader decodes over the defaults.
	Glow int `json:"glow"`
	// GlowStrength is the glow layer's strength as a percentage of the tuned
	// halo, 0..MaxGlowStrength, applied while Glow is on. It is a separate key
	// rather than a meaning of `glow` because `glow` is a stored on/off value
	// its options button and chat command write as 0 or 1.
	GlowStrength int `json:"glowStrength"`
	// Gamma retains the signed command integer; the slider writes 0..20.
	// Load alone maps 10 to 12 [07 R-FE-01 §11][07 R-CAM-01 §6].
	Gamma int `json:"gamma"`
}

// DefaultDisplay is the block the startup reader installs when nothing is
// stored [02 R-KEYS-01 §5].
func DefaultDisplay() Display {
	return Display{
		Width:          DefaultDisplaymodeWidth,
		Height:         DefaultDisplaymodeHeight,
		AntiAlias:      DefaultAntiAlias,
		Shadows:        DefaultShadows,
		FeatureShadows: DefaultFeatureShadows,
		VehicleShadows: DefaultVehicleShadows,
		Shading:        DefaultShading,
		DitheredFog:    DefaultDitheredFog,
		Glow:           DefaultGlow,
		GlowStrength:   DefaultGlowStrength,
		Gamma:          DefaultGamma,
	}
}

// Normalize repairs a truncated or hand-edited display block. Zero is not a
// stored choice for either size — the slider's table drops everything below
// 640x480 [07 R-FE-01 §6] — so a zero or sub-minimum size takes the default.
// The five button values are booleans in a DWORD, so only a negative value is
// repaired; a stored 0 is "off" and is kept. The DitheredFog loader takes its
// DWORD's low bit. Gamma retains command values outside the slider range.
func (d *Display) Normalize() {
	if d.Width < MinDisplaymodeWidth {
		d.Width = DefaultDisplaymodeWidth
	}
	if d.Height < MinDisplaymodeHeight {
		d.Height = DefaultDisplaymodeHeight
	}
	for _, value := range []*int{&d.AntiAlias, &d.Shadows, &d.FeatureShadows, &d.VehicleShadows, &d.Shading} {
		if *value < 0 {
			*value = 1
		}
	}
	d.DitheredFog &= 1
	if d.Glow < 0 {
		d.Glow = DefaultGlow
	}
	if d.GlowStrength < 0 {
		d.GlowStrength = DefaultGlowStrength
	}
	d.GlowStrength = min(d.GlowStrength, MaxGlowStrength)
	d.Gamma = int(int32(d.Gamma)) // retain the signed DWORD [07 R-FE-01 §11]
}

// DitheredFogEnabled reports the persisted display word's bit-6 source.
// Retail reads only the stored DWORD's low bit [07 R-FE-01 §11].
func (d Display) DitheredFogEnabled() bool { return d.DitheredFog&1 != 0 }

// DamageBarsEnabled is the loader's rule for the value: present → bit 0 of the
// interface-flags word takes the value's low bit; absent → the bit is cleared
// and the default is written back with the rest of the block
// [03 R-FX-01 §6][07 R-HUD-03 §7].
func (s Settings) DamageBarsEnabled() bool { return s.DamageBars&InterfaceFlagDamageBars != 0 }

// SwitchAltEnabled reports the persisted digit-key mux bit.
func (s Settings) SwitchAltEnabled() bool { return s.SwitchAlt&1 != 0 }

// ClockEnabled reports the persisted stand-alone battle-clock bit.
func (s Settings) ClockEnabled() bool { return s.Clock&1 != 0 }

// SetDamageBarsEnabled writes the bit back into the stored value.
func (s *Settings) SetDamageBarsEnabled(on bool) {
	if on {
		s.DamageBars |= InterfaceFlagDamageBars
		return
	}
	s.DamageBars &^= InterfaceFlagDamageBars
}

// StoreDamageBars persists one damagebars state. Retail's key command flips
// the bit and immediately writes every setting back, so this reads the whole
// block, replaces the bit and rewrites the whole block [07 R-HUD-03 §7].
// An unreadable block is preserved and the error reported. This host recovery
// policy protects unrelated preferences while the in-memory toggle remains live.
func StoreDamageBars(on bool) error {
	s, loadErr := Load()
	if loadErr != nil {
		return loadErr
	}
	s.SetDamageBarsEnabled(on)
	if err := s.Save(); err != nil {
		return err
	}
	return nil
}

// Defaults returns the block the startup reader installs when nothing is
// stored [02 "Settings"][07 §10].
//
// The six skirmish rule scalars are set here rather than in Normalize because
// zero is a legitimate stored choice for every one of them — Easy, randomized
// start positions, commander death continues, all terrain visible, LOS off,
// elevation ignored — so a loader may not treat a zero as an absent value.
func Defaults() Settings {
	s := Settings{Version: FileVersion, Difficulty: DefaultDifficulty, ScrollSpeed: DefaultScrollSpeed, DamageBars: DefaultDamageBars,
		GameSpeed: DefaultGameSpeed, InterfaceType: DefaultInterfaceType, SwitchAlt: DefaultSwitchAlt, Clock: DefaultClock}
	s.Gameplay = gameplay.Modern
	s.BuilderOptions = DefaultBuilderOptions()
	s.Display = DefaultDisplay()
	s.Presentation = DefaultPresentation()
	s.Audio = DefaultAudio()
	s.Messages = DefaultMessages()
	s.Skirmish = Skirmish{
		NumPlayers:     DefaultNumPlayers,
		Difficulty:     DefaultDifficulty,
		Location:       DefaultLocation,
		CommanderDeath: DefaultCommanderDeath,
		Mapping:        DefaultMapping,
		LineOfSight:    DefaultLineOfSight,
		LOSType:        DefaultLOSType,
	}
	s.Skirmish.Normalize()
	return s
}

// DefaultPlayer is the row installed for slot i when none of its Player%d*
// values are stored: open row, colour the slot index, side slot&1, ally group
// 5, 1000 metal and 1000 energy [02 "Settings"].
func DefaultPlayer(i int) Player {
	return Player{
		Controller: 0,
		Side:       i & 1,
		Color:      i,
		AllyGroup:  DefaultAllyGroup,
		Metal:      DefaultMetal,
		Energy:     DefaultEnergy,
	}
}

// Normalize fills absent values with retail's defaults and clamps the slot
// count, so a hand-edited or truncated file still yields a usable setup. It
// mirrors the reader's per-value "if the read failed, install the default"
// arms rather than rejecting the file [02 "Settings"].
//
// A slot that is present in the file is taken verbatim, including zeros: the
// writer always emits all ten rows, so a zero is a stored choice — an ally
// group of 0 or a colour of 0 on slot three — and not an absent value. Only
// rows past the end of the array are defaulted.
func (s *Skirmish) Normalize() {
	if s.NumPlayers == 0 {
		s.NumPlayers = DefaultNumPlayers
	}
	if s.NumPlayers < 0 {
		s.NumPlayers = 0
	}
	if s.NumPlayers > MaxPlayers {
		s.NumPlayers = MaxPlayers
	}
	if len(s.Players) > MaxPlayers {
		s.Players = s.Players[:MaxPlayers]
	}
	for i := len(s.Players); i < MaxPlayers; i++ {
		s.Players = append(s.Players, DefaultPlayer(i))
	}
	for i := range s.Players {
		if s.Players[i].Controller < 0 || s.Players[i].Controller > 2 {
			s.Players[i].Controller = 0
		}
		// A row's AI is "classic" or absent: "modern", absence and any word
		// this build does not know read as the Modern default, as an
		// out-of-range controller reads as Open.
		if strings.EqualFold(strings.TrimSpace(s.Players[i].AI), PlayerAIClassic) {
			s.Players[i].AI = PlayerAIClassic
		} else {
			s.Players[i].AI = ""
		}
		if p := s.Players[i].Start; p != nil && (p.X < 0 || p.Z < 0 || p.X >= StartLimit || p.Z >= StartLimit) {
			s.Players[i].Start = nil
		}
	}
}

// Normalize applies Skirmish.Normalize and the top-level defaults.
func (s *Settings) Normalize() {
	// The retired modern-ai selection played every computer player on the
	// Modern AI under Modern rules. That choice is now per row, so such a
	// file loads as Modern with every row on the Modern AI, the game it
	// selected, rather than falling back like an unknown word
	// (docs/DESIGN_SESSIONS_AI_SAVE.md "Modern AI computer player").
	retiredModernAI := s.Gameplay == gameplay.RetiredModernAI
	if retiredModernAI {
		s.Gameplay = gameplay.Modern
	}
	s.Gameplay = s.Gameplay.Normalize()
	s.BuilderOptions.Normalize()
	// A stored profile selector is kept verbatim apart from surrounding
	// space: it may be a shipped name or a host path, and this package owns
	// neither vocabulary. An unknown selector is rejected where it is
	// resolved, at the mount boundary, so a typo names itself there.
	s.ContentProfile = strings.TrimSpace(s.ContentProfile)
	// English is the interface as written, and the absent value.
	s.Language = strings.ToLower(strings.TrimSpace(s.Language))
	if s.Language == "english" {
		s.Language = ""
	}
	// The mutator entries are kept verbatim for the reader that parses them;
	// only an empty set is folded to absent.
	if len(s.Mutators) == 0 {
		s.Mutators = nil
	}
	// So are the restriction entries; an empty set, stated or not, restricts
	// nothing.
	if len(s.Restrictions) == 0 {
		s.Restrictions = nil
	}
	s.Addons = NormalizeAddons(s.Addons)
	// The modernAI layers are likewise kept verbatim for the command that
	// checks them; only empty maps are folded to absent.
	s.ModernAI.normalize()
	s.ControlsOffered = normalizeOffered(s.ControlsOffered)
	s.ModLockOverrides = normalizeOffered(s.ModLockOverrides)
	if ValidNickname(s.Nickname) != nil {
		s.Nickname = ""
	}
	if s.Version == 0 {
		s.Version = FileVersion
	}
	if s.Difficulty < 0 || s.Difficulty > 2 {
		s.Difficulty = DefaultDifficulty
	}
	if s.ScrollSpeed < 0 || s.ScrollSpeed > 255 {
		s.ScrollSpeed = DefaultScrollSpeed
	}
	// Nanolathe's configured range is wider than retail's startup clamp
	// [08 R-SKIR-01 §6]; see DESIGN_CONTENT_VFS §5. Zero means no choice and
	// stays zero.
	if s.UnitLimit != 0 && s.UnitLimit < MinUnitLimit {
		s.UnitLimit = MinUnitLimit
	}
	if s.UnitLimit > MaxUnitLimit {
		s.UnitLimit = MaxUnitLimit
	}
	// The stored game speed is the speed setter's own clamped range, not the
	// slider's maximum: the setter pulls 21 down to 20 before it stores
	// [07 R-CAM-01 §3][07 R-CAM-01 §7].
	if s.GameSpeed < MinGameSpeed || s.GameSpeed > MaxGameSpeed {
		s.GameSpeed = DefaultGameSpeed
	}
	// Its only consumer reads bit 0 [07 R-CAM-01 §4]. Keep the stored
	// representation semantic too.
	s.SwitchAlt &= 1
	// The `clock` DWORD likewise supplies only one option bit [02 "Settings"]
	// [07 R-CAM-01 §6].
	s.Clock &= 1
	s.Display.Normalize()
	s.Presentation.Normalize()
	s.Audio.Normalize()
	s.Messages.Normalize()
	s.Skirmish.Normalize()
	if retiredModernAI {
		for i := range s.Skirmish.Players {
			s.Skirmish.Players[i].AI = ""
		}
	}
}

// normalize folds empty maps to absent, so an emptied block is omitted.
func (m *ModernAI) normalize() {
	if len(m.All) == 0 {
		m.All = nil
	}
	if len(m.Difficulty) == 0 {
		m.Difficulty = nil
	}
	if len(m.Players) == 0 {
		m.Players = nil
	}
}

// Path is the settings file location: $NANOLATHE_SETTINGS when set, otherwise
// $XDG_CONFIG_HOME/nanolathe/settings.json, otherwise ~/.config/nanolathe/settings.json.
// The XDG layout is used on every platform so the file lives in one documented
// place regardless of host conventions.
func Path() (string, error) {
	if p := os.Getenv(EnvPath); p != "" {
		return p, nil
	}
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("settings: locate home directory: %w", err)
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "nanolathe", "settings.json"), nil
}

// Load reads Path(). A missing file is not an error: it yields the defaults.
// A file that cannot be parsed also yields the defaults, together with the
// error, so the caller can report it and still start.
func Load() (Settings, error) {
	path, err := Path()
	if err != nil {
		return Defaults(), err
	}
	return LoadFrom(path)
}

// LoadFrom reads one settings file.
func LoadFrom(path string) (Settings, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Defaults(), nil
		}
		return Defaults(), fmt.Errorf("settings: read %s: %w", path, err)
	}
	// The version is read on its own, because the decode below starts from the
	// defaults and would otherwise supply a valid version to a file that
	// carries none.
	var wire struct {
		Version        *int            `json:"version"`
		BuilderOptions json.RawMessage `json:"builderOptions"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return Defaults(), fmt.Errorf("settings: parse %s: %w", path, err)
	}
	if wire.Version == nil || *wire.Version != FileVersion {
		stored := 0
		if wire.Version != nil {
			stored = *wire.Version
		}
		return Defaults(), fmt.Errorf("settings: %s: unsupported version %d", path, stored)
	}

	// Decode over the defaults rather than over a zero value. Several stored
	// values are legitimately zero — LOS off, mapping off, commander death
	// off, ally group 0 — so Normalize cannot tell an absent field from a
	// stored zero and must leave both alone. Starting from the defaults makes
	// the distinction for it: a field the file omits keeps its retail default,
	// and a field the file stores as 0 overwrites that default with 0.
	//
	// Without this, a truncated or hand-edited file silently turned five
	// skirmish rules whose default is 1 — commander death, mapping, line of
	// sight, LOS type, start locations — into 0
	// [02 "Settings"][07 §10].
	s := Defaults()
	if err := json.Unmarshal(data, &s); err != nil {
		return Defaults(), fmt.Errorf("settings: parse %s: %w", path, err)
	}
	s.Normalize()
	// Seed missing members from the selected base, while every supplied
	// member remains authoritative, including a saved zero-valued choice.
	s.BuilderOptions = DefaultBuilderOptionsForMode(s.Gameplay)
	if len(wire.BuilderOptions) != 0 {
		if err := json.Unmarshal(wire.BuilderOptions, &s.BuilderOptions); err != nil {
			return Defaults(), fmt.Errorf("settings: parse %s: %w", path, err)
		}
		s.BuilderOptions.Normalize()
	}
	// This is a load-only substitution; write-all preserves +Gamma 10 until
	// the next startup [07 R-FE-01 §11].
	if s.Display.Gamma == 10 {
		s.Display.Gamma = DefaultGamma
	}
	// Startup clamps the stored interface word to the two stages of LEFTCLICK.
	// The typed +IFace command may write any integer during a running battle,
	// and the settings writer preserves that raw value until the next load
	// [02 "Settings"][07 R-CAM-01 §5][07 R-CAM-01 §6].
	if s.InterfaceType > InterfaceTypeRightClick {
		s.InterfaceType = InterfaceTypeRightClick
	}
	return s, nil
}

// MaxNicknameBytes is the longest display name, the online configuration's
// nickname bound (DESIGN_MULTIPLAYER §8.6).
const MaxNicknameBytes = 16

// ValidNickname reports whether name may be stored as the display name: empty
// for none, or 1..MaxNicknameBytes bytes of printable ASCII (0x20..0x7E)
// without '<' or '>', which frame a chat line's speaker, and without a
// leading or trailing space. It is the online lobby's own rule
// (session.ValidateOnlineName), restated here so this package stays free of
// the session.
func ValidNickname(name string) error {
	if name == "" {
		return nil
	}
	if len(name) > MaxNicknameBytes {
		return fmt.Errorf("settings: nickname: at most %d bytes", MaxNicknameBytes)
	}
	if name[0] == ' ' || name[len(name)-1] == ' ' {
		return fmt.Errorf("settings: nickname: no leading or trailing space")
	}
	for i := 0; i < len(name); i++ {
		if c := name[i]; c < 0x20 || c > 0x7e || c == '<' || c == '>' {
			return fmt.Errorf("settings: nickname: printable ASCII other than < and >")
		}
	}
	return nil
}

// StoreNickname persists the display name, "" for none: it reads the whole
// block, replaces the name and rewrites the block, as StoreDamageBars does
// for its bit. A name ValidNickname refuses is refused, and an unreadable
// block is preserved and its error returned.
func StoreNickname(name string) error {
	if err := ValidNickname(name); err != nil {
		return err
	}
	path, err := Path()
	if err != nil {
		return err
	}
	s, err := LoadFrom(path)
	if err != nil {
		return err
	}
	s.Nickname = name
	return s.saveTo(path, false)
}

// Save writes the block to Path().
func (s Settings) Save() error {
	path, err := Path()
	if err != nil {
		return err
	}
	return s.SaveTo(path)
}

// SaveTo writes the whole block, the way the retail writer rewrites every value
// rather than tracking which one changed. The write goes to a sibling temp
// file and is renamed over the target, so an interrupted save cannot leave a
// half-written file where the next start expects settings. As a host recovery
// policy, an existing unreadable or unsupported file is never replaced; return
// its error so the caller can report the failure while keeping in-memory state.
// A block without a Nickname keeps the stored one (StoreNickname).
func (s Settings) SaveTo(path string) error {
	return s.saveTo(path, true)
}

func (s Settings) saveTo(path string, keepNickname bool) error {
	stored, err := LoadFrom(path)
	if err != nil {
		return fmt.Errorf("settings: preserve existing file: %w", err)
	}
	if keepNickname && s.Nickname == "" {
		s.Nickname = stored.Nickname
	}
	s.Normalize()
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("settings: encode: %w", err)
	}
	data = append(data, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("settings: create %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".settings-*.json")
	if err != nil {
		return fmt.Errorf("settings: create temp in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return fmt.Errorf("settings: write %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("settings: close %s: %w", tmpName, err)
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("settings: chmod %s: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("settings: rename onto %s: %w", path, err)
	}
	return nil
}

// ControlsWereOffered reports whether the recommended settings for key have
// already been offered (docs/DESIGN_MODS_MUTATORS.md §4.3).
func ControlsWereOffered(offered []string, key string) bool {
	for _, entry := range offered {
		if entry == key {
			return true
		}
	}
	return false
}

// MarkControlsOffered records that key's recommended settings were offered.
// The list keeps its order and never holds an entry twice.
func MarkControlsOffered(offered []string, key string) []string {
	if key == "" || ControlsWereOffered(offered, key) {
		return offered
	}
	return append(append([]string(nil), offered...), key)
}

// normalizeOffered drops empty and repeated entries from a hand-edited list,
// and folds an empty list to absent.
func normalizeOffered(offered []string) []string {
	var out []string
	for _, entry := range offered {
		out = MarkControlsOffered(out, strings.TrimSpace(entry))
	}
	return out
}
