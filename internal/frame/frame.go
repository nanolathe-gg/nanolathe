package frame

import (
	"cmp"
	"errors"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

var (
	// ErrPublishWithoutWrite means BeginWrite was not called for this slot.
	ErrPublishWithoutWrite = errors.New("frame: publish without BeginWrite")
	// ErrNonMonotonicTick rejects duplicate and out-of-order publication.
	ErrNonMonotonicTick = errors.New("frame: non-monotonic tick publication")
	// ErrRepublishTick rejects a same-tick republication that does not name the
	// already committed tick. See Republish.
	ErrRepublishTick = errors.New("frame: republication of a tick that is not committed")
)

// Capacities controls the top-level preallocation performed by NewBuffer.
// Zero means that the corresponding slice starts empty and grows only if the
// caller appends to it.  These are storage choices, not simulation limits;
// fixed pool limits remain owned by their simulation pools [01 §6.1].
type Capacities struct {
	Units           int
	Projectiles     int
	Features        int
	Effects         int
	Fragments       int
	Debris          int
	OrderQueues     int
	Builds          int
	Cues            int
	Selection       int
	CommandProducts int
	Visibility      int
	RadarContacts   int
	Fog             int
}

// FragmentView freezes detached shatter geometry and its concrete material
// frame. Slot is one-based, matching EffectView.FragmentSlot [04 R-COB-04 §3].
type FragmentView struct {
	Slot                       uint16
	UnitDefID                  uint16
	PieceIndex, PrimitiveIndex int
	FrameIndex                 int32
	MaterialValid              bool
	Position                   [3]numeric.Fixed
	Angles                     [3]uint16 // fragment rate order: Z, Y, X [04 R-COB-04 §3]
	Vertices                   [8][3]numeric.Fixed
}

// DebrisView is the committed presentation copy of one whole-piece debris
// slot. RawSlot is resolved by session publication only; it lets a reused unit
// slot select its current owner colour without exposing mutable units to the
// client [04 R-COB-04 §2][I6].
type DebrisView struct {
	Slot            int
	DefID           uint16
	DefName         string
	Model           string
	PieceIndex      int
	RawSlot         pool.Handle
	X, Y, Z         numeric.Fixed
	Angles          [3]uint16
	RenderFlags     uint8
	OwnerColor      uint8
	OwnerColorKnown bool
	// Smoke and Fire are the record's engine bits 1 and 0. They are read only
	// by the DRAW pass: every rendered frame that draws this piece emits one
	// smoke puff (Smoke) and/or one fire particle (Fire) at the piece. Neither
	// touches simulation state or the simulation stream, and their cadence is
	// the frame rate, not the tick, so a headless simulation emits none
	// [04 R-COB-04 §2][03 R-FX-01 §3]. They travel here because the arena that
	// holds them is simulation state presentation must not read [I6].
	Smoke bool
	Fire  bool
}

// PieceView carries one committed COB piece transform [03 §2.4]. A unit's
// lanes are in script piece order: lane i is script piece i.
type PieceView struct {
	// Index is the model piece this lane poses. The publisher copies it from
	// the unit's script-to-model link [04 R-COB-01 §4], so a script piece whose
	// name the model lacks poses the model piece its slot took, as it does in
	// the simulation, and a script piece beyond the model's piece count is -1
	// and poses nothing.
	Index int
	// Name, when set, addresses the model piece by name instead of Index. Only
	// lanes with no link use it: authored preview poses, and a script attached
	// without a model binding. Committed lanes of a bound unit leave it empty,
	// because a name cannot express the link's slot aliasing.
	Name             string
	RotX, RotY, RotZ uint16
	Tx, Ty, Tz       numeric.Fixed
	DontShade        bool
	Hidden           bool
	DontShadow       bool
	// DontCache mirrors the cleared cache bit of the committed render-piece
	// record. The composition producer, not the renderer, owns this polarity.
	DontCache bool
}

// UnitWeaponHUDView is the immutable presentation copy needed by the optional
// Community reload bar. Tagged includes either the authored slot definition or
// the live slot weapon matching `reloadbar`; the publisher resolves the source
// fallback before presentation sees it [CP-WPN-7].
type UnitWeaponHUDView struct {
	Reload     uint16
	ReloadTime uint16
	Tagged     bool
	Stockpile  bool
}

// UnitHUDView is the immutable source for optional Community unit labels. The
// simulation publisher computes the veteran level through the bound combat
// rules; presentation never reconstructs it from kills [CP-UD-1].
type UnitHUDView struct {
	StockpileCount            uint32
	StockpileQueued           uint32
	TransportCount            uint32
	TransportCapacity         uint32
	SingleUnitFlyingTransport bool
	VeteranLevel              uint32
	Weapons                   [3]UnitWeaponHUDView
}

// UnitView is the committed presentation copy of one live unit. InstanceID
// distinguishes successive unit objects in a reused pool slot for presentation
// cache ownership. It is assigned only during publication and is never an
// authoritative handle or a serialized simulation generation [I6].
type UnitView struct {
	InstanceID           uint64
	AllocationSerial     uint64 // authoritative command identity; independent of InstanceID [I5]
	Slot                 pool.Handle
	DefID                uint16
	Owner                uint8
	X, Y, Z              numeric.Fixed
	Heading, Pitch, Bank uint16
	Health, MaxHealth    int32
	// PriorHealthSample is the previous 30-tick percentage sample used by
	// host consumers that reproduce the source's sampled-health gates [04 §5.1].
	PriorHealthSample uint8
	BuildRemaining    float32
	Flags             uint32
	// PatrolWork is the bound Modern patrol preference while a constructor is
	// patrolling or performing proven borrowed work/return: 0 is inactive,
	// 1 Reclaim, 2 Both, 3 Assist. It is a committed presentation value [I6].
	PatrolWork   uint8
	DefName      string
	Model        string
	FootX, FootZ int8
	Pieces       []PieceView
	// CacheRevision is a copied VM presentation revision. It models image
	// invalidation in Go and is not a persisted retail counter.
	CacheRevision uint64
	// CacheValidityRevision distinguishes validity clears from image discards.
	CacheValidityRevision uint64
	BMCode                bool // authored model-shading class gate [R-RND-02A]
	// ZBuffer is the authored FBI key that gives the unit's composition image
	// a per-pixel height plane. 276 of the 278 stock units author it
	// [R-REN-03A §2].
	ZBuffer bool
	// NoShadow, CanHover and Floater are the three authored keys the model
	// shadow gate reads [R-REN-03D §1].
	NoShadow bool
	CanHover bool
	Floater  bool
	// Waterline is the authored surface draft in whole world units
	// [04 R-MOV-01 §9]; presentation never reads a live definition [I6].
	Waterline int32
	// Digger raises the height key by 75 and clips the buried half of the
	// model away [R-REN-03A §8].
	Digger     bool
	IsBuilding bool
	// IsFactory is the authored structure-builder classification used by
	// presentation to resolve completed yard occupants with the building.
	IsFactory bool
	// Activated is the committed on/off state used by UI command dispatch.
	// Presentation must not rehydrate a selected unit from the live pool [I6].
	Activated bool
	// BuildingState is the committed StartBuilding/StopBuilding bit. An edge
	// on a selected unit refreshes the battle panel [07 R-HUD-03 §13].
	BuildingState bool
	// CloakRequested is the unit's cloak-REQUESTED bit, the one cloak input
	// the CLOAK gadget's aggregate folds [04 R-ORD-01 §2] (Cloaked below is the
	// instance bit). StockpileRounds is runtime weapon slot 0's completed-round
	// remainder, the held-round byte a MAKENUKE/MAKEANTI toy prints
	// [07 R-P0-11 §2][06 §11.1]. Both are published for every unit because the
	// command page is composed by the host from its local selection
	// (CommandPageView).
	CloakRequested  bool
	StockpileRounds int32
	// Cloaked supplies step 2 of the visibility gate [03 §3.2],
	// published so presentation can evaluate it without reconstructing cloak
	// state from the instance flag word.  Cloaked is the INSTANCE cloak bit
	// [R-VIS-01 §4]; Decloaking is runtime status bit 12, the decloak timer of
	// [03 §3.4]. A cloaked unit is hidden from a non-owner regardless of the
	// timer [06 §3.1].
	//
	// Definition `stealth` is deliberately NOT folded in: it is the contact
	// callback's third reject, so it suppresses radar and sonar detection but
	// never line of sight [R-VIS-01 §5].
	Cloaked    bool
	Decloaking bool
	// EnabledWeaponSlots is the committed enabled bit of each of the unit's
	// three weapon-slot control bytes. The queued-order range overlay reads the
	// live bits independently of the immutable weapon links [06 R-WPN-05 §3]
	// [07 R-P0-11 §3].
	EnabledWeaponSlots [3]bool
	// Kills is the credited-kill counter the footer's kills line reads
	// [07 R-HUD-03 §2].
	Kills int32
	// MoverMode is the committed low two bits of the unit record's flags-word
	// mode mirror: 1 is on the ground or on the surface — which includes every
	// structure, nanoframe or complete — 2 is airborne, 0 is attached to a
	// carrier or parked on a pad, and 3 reaches a unit only through a save file
	// [04 R-MOV-01 §8].  It is the unit painter's pass selector: pass A draws
	// the mirror-1 units interleaved with that row's tall features, pass B
	// draws everything else after the projectile and effect strips
	// [03 R-RAST-01 §7].  Structures are pass A; the earlier reading that put
	// them in pass B read this word as the mover object's mode rather than the
	// record's own mirror and was retracted on 2026-08-30.
	MoverMode uint8
	// Carrier is the slot of the unit this one is attached to, or 0 when it is
	// not carried, and CarriedPiece is the carrier piece it hangs from with a
	// negative value for the piece-less carry of [04 R-UNIT-06 §3].  The unit
	// painter needs the link because retail's per-unit present runs "for the
	// unit and then each attached child that is not carried piece-less"
	// [03 R-RAST-01 §7]: a factory's nanoframe is painted with the factory, not
	// only as its own entry in its own Z row.
	Carrier      pool.Handle
	CarriedPiece int16
	// Cargo is the copied head-first attachment list [04 R-UNIT-06 §3].
	// It includes piece-less cargo; presentation applies the draw gate.
	Cargo []pool.Handle
	// Group is the unit's one stored control-group value [07 §9].  The
	// health-bar pass draws the digit '0'+Group beside the bar of a unit whose
	// group number is nonzero [03 R-FX-01 §6].
	Group uint8
	// CommunityHUD carries optional host-presentation values only. It does not
	// select gameplay and is never read back by the simulation [I6].
	CommunityHUD UnitHUDView
	// OwnerColor is the owning player's lobby colour index: the frame selector
	// for the owner logo the footer blits at LOGO2 [07 R-HUD-03 §2].  It is
	// carried per unit because the committed frame holds no player roster.
	// OwnerColorKnown is false for a slot with no lobby record.
	OwnerColor      uint8
	OwnerColorKnown bool
	// The four archived economy slots of [05 R-ECO-01 §5]: the production and
	// requested totals of the most recent settlement pass, rewritten there
	// every pass while the live buckets are cleared.  They are the only source
	// the footer's four rate fields read [07 R-HUD-03 §2] — not the definition
	// constants, and with no smoothing or other cadence.
	ArchivedMetalMake  float32
	ArchivedEnergyMake float32
	ArchivedMetalUse   float32
	ArchivedEnergyUse  float32
	// HullOffsetX/Y/Z locate the first visibility probe relative to draw X/Y/Z:
	// minimum X, maximum Y, minimum Z of the definition bounds [06 §3.1].
	// Publish these explicitly: half of a span cannot recover asymmetric bounds.
	HullOffsetX numeric.Fixed
	HullOffsetY numeric.Fixed
	HullOffsetZ numeric.Fixed
	// HullXExtent/YExtent/ZExtent are the full signed definition bounding spans
	// consumed by the cumulative visibility walk [06 §3.1][03 §3.2]. The current
	// definition loader fixes minimum Y at zero, so HullYExtent also supplies
	// the model top for surface exposure [04 R-UNIT-06 §3].
	// These copies keep presentation independent of live definitions [I6].
	HullXExtent numeric.Fixed
	HullYExtent numeric.Fixed
	HullZExtent numeric.Fixed
	// UnderwaterExempt is the runtime status bit that exempts a unit from the
	// gate's below-sea-level rejection [03 §3.2] step 3.  The sensor phase
	// sets it on owned and allied units [03 §3.4], which is why those are
	// never rejected for depth.  It is published for the same reason Cloaked
	// is: presentation must not reconstruct sensor state from the instance
	// flag word [R-VIS-01 §4].
	UnderwaterExempt bool
	// Direct visibility is resolved for Frame.ViewingPlayer by the bound rules.
	DirectVisibilityKnown bool
	DirectlyVisible       bool
}

// ProjectileView is the committed copy of one projectile draw record
// [06 §5.1].  Projectile allocation and lifetime authority remains in the
// simulation pool; this value is only a read-only draw input.
type ProjectileView struct {
	PresentationID uint64
	Handle         pool.Handle
	Owner          uint8
	OwnerKnown     bool
	X, Y, Z        numeric.Fixed
	WeaponID       int32
	Shooter        pool.Handle
	Model          string
	Yaw            uint16 // retail's yaw word, (-sin a, -cos a) names the direction [06 R-WPN-05 §11]
	Pitch          uint16
	// Roll is the first word of the model-projectile orientation block. It is
	// independent from the propeller child's substituted spin word [03 §5.2].
	Roll uint16
	// PropellerRoll is the separately maintained child-roll substitute, used
	// only when Propeller is authored [06 §6.1][06 R-WFX-01 §4].
	PropellerRoll uint16
	// MeteorPitch is the meteor family's independently maintained pitch word;
	// ordinary projectile pitch continues to use Pitch [06 §6.5].
	MeteorPitch uint16
	Meteor      bool
	// Propeller identifies the authored child-roll substitution.  The renderer
	// uses PropellerRoll for that child only while the expiry deadline is ahead [06 §6.1]
	// [06 R-WFX-01 §4].
	Propeller bool
	// RadarArt is the minimap projectile pass's art selector, resolved from
	// the firing weapon's definition at publication [03 §3.9] layer 6.
	RadarArt                  RadarProjectileArt
	Flags                     uint32
	Family                    int32
	RenderType                int32
	Selector                  int32
	StartX, StartY, StartZ    numeric.Fixed
	TailX, TailY, TailZ       numeric.Fixed
	VX, VY, VZ                numeric.Fixed
	CreationTick              uint32
	ExpiryTick                uint32
	Lifetime                  int32
	BurstRemaining            int32
	MuzzlePiece               int32
	Target                    pool.Handle
	TargetX, TargetY, TargetZ numeric.Fixed
	Graphic                   string
	SmokeTrail                bool
	TrailFrame                int32
	PaletteRow                int16
	AssetID                   string
	BaseAssetID               string
	SelectorSequence          int32
	FrameCount                int32
	PrimaryColor              uint8
	SecondaryColor            uint8
	HasPrimaryColor           bool
	HasSecondaryColor         bool
	OrientationLow            uint16
	OrientationHigh           uint16
	HasDirectOrientation      bool
	SecondaryModel            string
	SecondaryModelUntil       uint32
	// FloorHeight is the record's cached average floor height in whole world
	// units: over the plot cell of the record's post-motion point,
	// `(cell.maxHeight + cell.minHeight) / 2` as an unsigned division of two
	// height bytes [06 §8.1] step 2.  The collision gate writes it on every
	// in-map tick and no gameplay test reads it — the projectile draw pass is
	// its only consumer, and the shared ground `shadow` sprite of render types
	// 1, 3, 4 and 6 is anchored against half of it rather than against the
	// projectile's own Y [03 §5.4].
	//
	// FloorHeightValid is false when the point resolved to no plot cell, which
	// is the off-map case the gate retires without sampling terrain.
	FloorHeight      int16
	FloorHeightValid bool
}

// FeatureView is the committed copy of one live feature [05 "Feature
// instance and terrain cell"].
type FeatureView struct {
	InstanceID uint64
	// WreckBornTick is publication-only Enhanced cooling metadata, never a
	// saved or authoritative feature property. WreckHeatKnown distinguishes
	// a witnessed death at tick zero from map placement, restore, or expired
	// history. First visibility does not imply a recent death [I6].
	WreckBornTick  uint32
	WreckHeatKnown bool
	// Owner is the plot's placer selector. Map-authored features use the
	// non-player selector 10; corpse/runtime features carry their owner's
	// player slot [03 §3.3][03 §3.9].
	Owner      uint8
	OwnerKnown bool
	CX, CZ     int32
	X, Y, Z    numeric.Fixed
	// Bank, Heading and Pitch are the live record's orientation triple, in the
	// unit record's own order and units (65536 per circle) [05 "Feature
	// instance and terrain cell"]. Retail draws a 3DO feature as a pseudo-unit
	// filled with the model pointer, the position and the slot's orientation
	// words [03 R-RAST-01 §6], so the feature model pass needs them exactly as
	// the unit pass needs a unit's. They are zero for every placement but a
	// corpse.
	Bank         uint16
	Heading      uint16
	Pitch        uint16
	DefName      string
	Model        string
	Status       uint32
	IsBurning    bool
	IsSinking    bool
	FootX, FootZ int8
	Filename     string
	SeqName      string
	SeqNameShad  string
	// EventSeqName and EventSeqNameShad are the sequence the instance's OWN
	// cursor is running — the burn, death or reclaim animation — and its
	// shadow twin. They are empty for every feature at rest. A cell with a
	// live instance blits the instance's cursor frames; a cell with none blits
	// the definition's rest cursor `seqname`/`seqnameshad`
	// [03 R-RAST-01 §6][05 R-FEAT-01 §10].
	EventSeqName     string
	EventSeqNameShad string
	// RuntimeLive is the attached feature-runtime record bit. It is independent
	// from the convenience publication record and from whether its event cursor
	// names a sequence; a live sprite with no drawable cursor must not select
	// the static rest path [05 R-FEAT-01 §2][05 R-FEAT-01 §10][03 R-RAST-01 §6].
	RuntimeLive bool
	// ShadowEnabled is the attached runtime sprite record's shadow-present bit.
	// The draw path additionally requires the feature-shadow preference.
	ShadowEnabled bool
	// EventSeqVisit is that cursor's visit count: frame i of the entry holds
	// for max(delay, 1) visits [05 R-FEAT-01 §10].
	EventSeqVisit int32
	Animating     bool
	AnimTrans     bool
	ShadTrans     bool
	Blocking      bool
	Reclaimable   bool
	// NoDrawUnderGray is the authored nodrawundergray gate. It is copied into
	// the committed frame so the feature passes can apply the memory/LOS
	// predicate without consulting the mutable catalog [02 "Feature record"]
	// [03 §5.1.5].
	NoDrawUnderGray bool
	Height          int32
	Geothermal      bool
}

// SFXClass is the typed COB sound/effect class carried by a cue. Its values
// are the classifier's, carried across the publication boundary unchanged; the
// named classes live with the classifier in internal/cob.
type SFXClass uint8

// EffectView is a committed view of an active fixed effect or strip object
// [03 §1].  Effect lifecycle remains presentation-owned, but the renderer
// consumes the tick-end result through this immutable value.
type EffectView struct {
	PresentationID uint64
	ID             uint32
	EventSeq       uint64
	Source         pool.Handle
	Target         pool.Handle
	EffectID       uint32
	Piece          int32
	SFXType        int32
	SFXClass       SFXClass
	Mode           uint8
	StartTick      uint32
	ExpiryTick     uint32
	Lifetime       int32
	X, Y, Z        numeric.Fixed
	TargetX        numeric.Fixed
	TargetY        numeric.Fixed
	TargetZ        numeric.Fixed
	VX, VY, VZ     numeric.Fixed
	Gravity        numeric.Fixed
	Kind           string
	HasModel       bool
	// FragmentSlot is one-based in the paired fixed fragment table; zero means
	// this ordinary effect record has no fragment geometry [04 R-COB-04 §3].
	FragmentSlot uint16
	SeqA         int32
	SeqB         int32
	// ActiveA and ActiveB are the two embedded animation players' published
	// liveness: whether this record's PRIMARY (named art) and SECONDARY
	// (calculated flash) layer is still to be drawn [03 §1].
	//
	// Rendering walks the pool once per animation category, and a category
	// whose sequence pointer was cleared at termination draws nothing for that
	// record [03 §1]. The record outlives whichever player finishes first — it
	// is retired only when both are inactive — so the draw pass must not infer
	// liveness from the durations, from the art name, or from the cursor
	// index: frame 0 is a valid live frame and is exactly the index a
	// terminated player leaves behind [03 §4.4]. The fixed effect pool is the
	// sole producer of these views and publishes the fact instead.
	ActiveA bool
	ActiveB bool
	// Blast profile copies the impact weapon's compiled values for the modern
	// presentation prototype (DESIGN_GPU_RENDERER §25). Presence is separate
	// from zero damage; these values never feed authoritative damage.
	HasBlastProfile   bool
	BlastAreaOfEffect int32
	BlastDamage       int32

	// HasCalculatedFlash and CalculatedTable carry the explosion pool's
	// SECONDARY cursor over a procedurally generated disc [06 R-WFX-01 §2].
	// SeqB is that cursor's frame; the table index selects which of the three
	// generated tables it indexes. The flag is separate so a zero value cannot
	// read as table 0.
	HasCalculatedFlash bool
	CalculatedTable    uint8
	// StripFill is a mirrored strip sub-record's fill colour. The per-sub-record
	// draw of [03 R-STRIP-01 §2] blits "either a GAF frame or a two-by-two
	// filled rectangle"; a view with a Graphic takes the first form and one with
	// a nonzero StripFill takes the second. Zero is never one of the authored
	// fill colours — the nano ramp 0xa1..0xa7 and the sprinkle pair 0x61/0x67 —
	// so zero unambiguously means "not a fill".
	StripFill               uint8
	Graphic                 string
	PaletteRow              int16
	Light                   bool
	Shake                   int32
	AssetID                 string
	SequenceID              string
	DurationsA              []int32
	DurationsB              []int32
	LoopA                   bool
	LoopB                   bool
	FlashRadius             int32
	FlashLevel              int32
	HasFlashDisc            bool
	Strip                   int8
	NanolatheIndex          int32
	NanolatheCount          int32
	NanolatheGeometryKnown  bool
	NanolatheTargetBoxKnown bool
	NanolatheTargetMin      [3]numeric.Fixed
	NanolatheTargetMax      [3]numeric.Fixed
	// NanolatheBoxAtSource: the box above sits at the SOURCE end of the
	// segment and the published target point is the destination — the
	// reversed direction of unit reclaim, capture and feature reclaim
	// [05 R-WORK-01 §8].
	NanolatheBoxAtSource bool
}

// RoutePoint is one fixed-point point in an order's committed route.
type RoutePoint struct {
	X, Y, Z numeric.Fixed
	Flags   uint8
}

// OrderView is one committed order node used by selection and queue overlays
// [04 §3].
type OrderView struct {
	Unit                   pool.Handle
	Target                 pool.Handle
	GoalX, GoalY, GoalZ    numeric.Fixed
	Kind                   string
	State                  uint8
	StateLabel             string
	MoveState              uint8
	List                   uint8
	Index                  uint16
	DescriptorID           int32
	Phase                  uint8
	CreationTick           uint32
	Flags                  uint32
	DynamicGate            uint32
	Deadline               int32
	Satisfied              uint32
	PathStatus             uint32
	Param1, Param2, Param3 uint32
	BuildProduct           string
	BuildCount             uint32
	BuildFacing            uint8
	FootX, FootZ           int8
	Route                  []RoutePoint
	RouteTruncated         bool
}

// OrderQueueView carries primary and secondary queues in producer order.  It
// replaces the obsolete Frame.Orders duplicate.
type OrderQueueView struct {
	Unit               pool.Handle
	Primary            []OrderView
	Secondary          []OrderView
	PrimaryTruncated   bool
	SecondaryTruncated bool
}

// SelectionView names the local seat and carries the local selection [07 §9].
//
// Only LocalPlayer is published by the simulation. Selection is client-side
// local interface state keyed by allocation reference (DESIGN_MULTIPLAYER
// §7.3), so Handles, Primary and Count are a presentation-only section: the
// publisher leaves them at their zero value, and the host composes them from
// its local state onto the frames it presents, together with the selected bit
// of each UnitView.Flags and RadarContactView, the selected builder's page
// field and CommandPage. Handles is in ascending slot order, the frame's own
// unit order. Composed is the local-state epoch the section was composed
// from; zero means no host has composed it (a hand-built fixture, or a frame
// no host consumes).
type SelectionView struct {
	LocalPlayer uint8
	Handles     []pool.Handle
	Primary     pool.Handle
	Count       uint16
	Composed    uint64
}

// Contains reports whether slot is in the composed selection. Handles is
// kept in ascending slot order, so the test is a binary search.
func (v SelectionView) Contains(slot pool.Handle) bool {
	_, found := slices.BinarySearch(v.Handles, slot)
	return found
}

// InterfaceFacts is what one completed tick tells the host's local interface
// state (DESIGN_MULTIPLAYER §7.3, §16.2 M2-C6). Selection, the build page and
// BigBrother live in the client, keyed by allocation reference, and advance
// from two simulation observations that only the unit sweep can make. They
// are delivered here tick by tick, and the buffer retains every tick's facts
// until the host drains them, so a host that presents only the newest
// publication of a catch-up batch still advances its local state across
// every intervening tick (Buffer.DrainInterfaceFacts). They are facts about
// the tick, not interface state, and no simulation phase reads them.
type InterfaceFacts struct {
	// Valid reports that the session produced this tick's facts: a local
	// interface consumer asked for them and the tick's unit sweep ran.
	Valid bool
	Tick  uint32
	// Owner is the local seat whose player slice Ready walks.
	Owner uint8
	// Unready lists, in visit order (ascending pool order), every unit the
	// phase-2 sweep found not ready at its own visit, whoever owns it: the
	// units whose selected bit the sweep's selection-maintenance step clears
	// [04 R-MOV-03 §1 step 7].
	Unready []pool.UnitRef
	// Ready lists the live units of the Owner's player slice that are ready at
	// the sweep tail, in slice order: the walk BigBrother's cycle makes there
	// [07 R-CAM-01 §12].
	Ready []pool.UnitRef
}

// CommandPageView describes the selected builder's authored command page and
// carries the selection-aggregate command state the side panel stages and
// greys its command buttons from [07 §9][07 R-HUD-03 §6].
//
// Every aggregate field below is folded over the local player's selected units
// in ascending pool order — the order [07 §9] fixes for every selection walk —
// so the value is a pure function of committed state and the local selection.
// The interface's own latch, the local write a stance or on/off click makes to
// stage the button before the next refresh, stays presentation-owned
// [04 R-STANCE-01 §2].
//
// The whole view is presentation-only, like the selection it is derived from
// (SelectionView): the publisher leaves it zero and the host composes it from
// its local interface state and the frame (hud.ComposeCommandPage).
type CommandPageView struct {
	Builder     pool.Handle
	Page        uint16
	PageCount   uint16
	ProductKeys []string
	// AllowedProducts is the complete construction-rule-selected membership,
	// independent of visible page. Presentation never reselects gameplay rules.
	AllowedProducts []string
	// GeneratedProducts retains the explicit product-to-slot records authored
	// by download/*.tdf for this visible page. ProductKeys remains the
	// canonical membership union used by dispatch; this slice preserves sparse
	// and conflicting BUTTON claims for generated GUI assembly [02 R-CAT-01
	// §8][07 §9].
	GeneratedProducts []GeneratedProductPlacement

	// MoveStance and FireStance are the two three-bit standing-order
	// aggregates [04 R-STANCE-01 §1].  0, 1 and 2 are the three stances, 3
	// means the selected units that accept the stance disagree, and 4 — the
	// value the fold starts from — means no selected unit accepts it, which is
	// the value that greys MOVEORD/FIREORD [07 R-HUD-03 §6].  A unit joins the
	// fold only when its definition authors the matching accept key:
	// mobilestandorders for the move field, firestandorders for the fire one
	// [04 R-STANCE-01 §5].
	MoveStance uint8
	FireStance uint8

	// CloakState and OnOffState are the two-bit cloak and on/off aggregates
	// CLOAK and ONOFF are staged from, greyed when the value is 3
	// [07 R-HUD-03 §6].  0 and 1 are the agreed states of the units that carry
	// the capability, and 3 — the value the fold starts from — means no
	// selected unit carries it.
	//
	// A disagreeing selection folds to 2, not to 3.  The aggregate refresh
	// starts each pair at 3, lets the first capable unit replace it with that
	// unit's state, and moves it to 2 from there; 3 therefore survives only a
	// walk that folded nothing.
	//
	// The two-bit folds, their sentinel and disagreement values, and the
	// on/off-vs-cloak asymmetry are [07 R-HUD-03 §13], which also corrects
	// §6's gloss of the greying value 3 as "mixed": 3 is the not-applicable
	// sentinel and 2 is the disagreement value.  §6's greying condition
	// (grey at 3) is unaffected.
	CloakState uint8
	OnOffState uint8

	// Stockpile is the held-round byte the count-label writer's `commonattribs`
	// bit 0x08 branch prints on a MAKENUKE/MAKEANTI toy: "a byte on the builder
	// unit — the stockpile count", cleared and unprinted when zero, with the
	// pending BUILDWEAPON total appended after it [07 R-P0-11 §2]. It is the
	// page unit's slot-0 completed-round remainder, which is where the order
	// alias's build type of zero puts every round and where every shipped
	// stockpile weapon lives [06 §11.1][06 R-WPN-05 §2].
	//
	// The pending half is not published beside it: the committed order queues
	// already carry the secondary BUILDWEAPON nodes the writer sums.
	Stockpile int32

	// The capability aggregates the stage/grey table of [07 R-HUD-03 §6]
	// reads: each button is greyed when its aggregate bit is clear.  Every
	// selected unit contributes its definition's authored capability key
	// [02 "Unit record"]: canmove, canstop, canattack, canguard (DEFEND),
	// canpatrol, canreclamate (RECLAIM), cancapture, canload (the transport
	// bit) and candgun (the blast bit).
	//
	// Repair is a separate aggregate bit fed by the parser's derived copy of
	// canreclamate, so it always agrees with Reclaim [02 R-KEYS-01 §1]; it is
	// published separately because §6's table greys REPAIR from its own bit.
	// IsTransport additionally hides BLAST when it is set and hides LOAD when
	// it is clear [07 R-HUD-03 §6].
	//
	// The fold is a disjunction: the aggregate bit is set once any selected
	// unit's definition carries the key, so a button is greyed only when no
	// selected unit can perform the command.
	//
	// The disjunction is [07 R-HUD-03 §13].  [04 §3.7] previously stated the
	// conjunction — "enabled only when every selected unit carries the bit" —
	// and is corrected there and in place.
	CanMove     bool
	CanStop     bool
	CanAttack   bool
	CanDefend   bool
	CanPatrol   bool
	CanReclaim  bool
	CanCapture  bool
	CanRepair   bool
	IsTransport bool
	CanBlast    bool
}

// GeneratedProductPlacement is one committed download-menu patch. Button is
// the authored zero-based slot byte and is deliberately not normalized or
// clamped at publication time [02 R-CAT-01 §8][fmt tdf].
type GeneratedProductPlacement struct {
	ProductKey string
	Button     uint8
}

// BuildProgressView carries construction progress in its authored float32
// domain [05 "Construction target state"].
//
// There is no stall bit here. A `Stalled bool` stood in this record with no
// producer: nothing ever wrote it, so a reader could only have taken its zero
// value as an asserted "not stalled", which is a guess rather than a
// publication. A stalled readout needs a real producer first.
// TODO(question): which committed value tells a HUD that a build is stalled on
// resources? Settled by a producer in the economy settlement that records the
// stall on the build link, rather than by inferring it from a rate.
type BuildProgressView struct {
	Builder      pool.Handle
	Product      pool.Handle
	ProductKey   string
	Remaining    float32
	Health       int32
	MaxHealth    int32
	QueueIndex   int32
	Factory      bool
	FootX, FootZ int8
}

// EconomyView is the HUD-facing per-player stock and ledger copy [05 "Player
// slot"].  It replaces the obsolete Frame.Resources duplicate.
type EconomyView struct {
	Player         uint8
	Metal          float32
	Energy         float32
	MetalCapacity  float32
	EnergyCapacity float32
	MetalProduced  float32
	MetalConsumed  float32
	EnergyProduced float32
	EnergyConsumed float32
	DisplayTimer   uint32 // saved presentation deadline, seeded at battle entry [05 R-ECO-01 §1]
	ActivityTick   uint32 // last settlement observed by the economy explanation
	// MetalShareThreshold and EnergyShareThreshold are the player's automatic
	// sharing thresholds [05 R-SHARE-01 §3]. The top strip marks each one on
	// its bar [07 R-HUD-03 §4]; presentation reads the committed copy rather
	// than the mutable ledger [I6].
	MetalShareThreshold  float32
	EnergyShareThreshold float32
	Active               bool
}

// VisibilityView contains the masks consumed by current-frame picking and
// fog presentation.  Unused radar/explored aliases are intentionally absent.
type VisibilityView struct {
	W, H          int32
	Visible       []uint8
	WordVisible   []uint16
	CoverageBytes bool
	Valid         bool
	// MappingVersion identifies the immutable local visibility inputs copied
	// into this frame slot. Reset retains those bytes until a newer revision
	// arrives, so alternating slots do not copy an unchanged grid [03 §2.4].
	MappingVersion uint64
	// MappingSource distinguishes a replacement visibility service from a
	// separate service that happens to publish the same revision number.
	MappingSource uint64
	// SeaLevel is the map header's sea-level byte scaled to 16.16 world units,
	// which is the value the gameplay visibility gate's step 3 compares a
	// unit's first hull probe height against — the comparison uses that scaled byte
	// and never against zero [03 §3.2][03 §2.2].  It rides the visibility
	// channel because it is only ever read beside the masks; presentation must
	// not reach into the mutable terrain for it [I6].
	SeaLevel numeric.Fixed
}

// RadarContactKind identifies the source record represented by a minimap
// contact.  The kind is part of the committed payload so presentation does
// not inspect the mutable projectile/feature pools [03 §3.9].
type RadarContactKind uint8

const (
	RadarContactUnit RadarContactKind = iota
	RadarContactProjectile
	RadarContactFeature
)

// RadarProjectileArt names the art the minimap's projectile pass draws for one
// in-flight projectile.  The selector is three WEAPON-DEFINITION flags —
// `targetable`, `interceptor` and `noradar` — and not a per-record status
// word, so the classification is resolved once from the compiled weapon and
// carried here [03 §3.9] layer 6 [06 §11.3].
type RadarProjectileArt uint8

const (
	// RadarProjectileDot is the 1×1 pixel in the projectile palette index that
	// every ordinary weapon draws.  It is the zero value because it is the
	// selector's "otherwise" branch.
	RadarProjectileDot RadarProjectileArt = iota
	// RadarProjectileMarker is the `nuclogo` marker a `targetable` or
	// `interceptor` weapon draws, indexed by the owning player's colour.
	RadarProjectileMarker
	// RadarProjectileHidden draws nothing at all: the weapon is `noradar`,
	// whose one located reader is this selector [06 §11.3].
	RadarProjectileHidden
)

// RadarRingView carries one weapon-range ring's authored flags.  A unit owns
// three weapon slots; rings retain that slot order at the frame boundary
// [03 §3.9].
type RadarRingView struct {
	Enabled   bool
	Dashed    bool
	Range     int32 // resolved unscaled radius, including the selected rule's bias
	Intercept bool
}

// RadarContactView is the immutable contact input used by minimap
// presentation. Coordinates remain authoritative 16.16 values until the
// renderer performs the documented signed narrowing [03 §3.9].
type RadarContactView struct {
	Kind       RadarContactKind
	Handle     pool.Handle
	Owner      uint8
	OwnerKnown bool
	X, Y, Z    numeric.Fixed
	Status     uint32
	// RadarArt carries the projectile pass's art selector for a
	// RadarContactProjectile; it is meaningless for the other kinds
	// [03 §3.9] layer 6.
	RadarArt  RadarProjectileArt
	Hidden    bool
	Stealth   bool
	Active    bool
	OnOffable bool
	// Selected, Status bit 0x10 and RangeStatus are presentation-only: the
	// host composes them from its local selection (SelectionView). The
	// publisher supplies RangeEligible, the circle gate's activation term —
	// the instance is active or its definition is not on/off-capable — and
	// the four distances whenever it holds; the selected-unit circle gate is
	// RangeStatus = selected && RangeEligible [03 §3.9] "Selected-unit circle
	// gate correction".
	Selected      bool
	RangeStatus   bool
	RangeEligible bool
	BlinkSuppress uint8
	Seen          bool
	Friendly      bool
	// There is no commander field here on purpose. Layer 3's `radlogohigh`
	// ring follows the host's hovered-unit word, which is presentation state
	// the frame must not carry [03 §3.9][07 R-HUD-03 §1][I6].
	// Palette is the owner-player frame selector for authored radar/feature
	// art. PaletteKnown distinguishes a published selector of zero from an
	// unresolved owner or neutral contact; presentation must not recover an
	// unknown selector from live session state [03 §3.9][I6].
	Palette       uint8
	PaletteKnown  bool
	Visible       bool
	RadarDistance int32
	SonarDistance int32
	RadarJam      int32
	SonarJam      int32
	Graphic       string
	AssetID       string
	Rings         []RadarRingView
}

// RadarView is the committed radar/contact payload. It is rebuilt at every
// completed simulation tick and owns all nested slices [03 §3.6].
type RadarView struct {
	// MappingLOS carries the live history/current mask bits used by unit blip
	// admission [03 R-MM-01 §3].
	MappingLOS uint8
	// Contacts is the whole contacts-pass input: blips, commander markers,
	// sensor circles and weapon rings all come from these records. There is no
	// second circle list — [03 §3.10]'s 2026-08-29 correction establishes the
	// contacts pass as the sole circle producer and retracts the reading that
	// gave the sensor phase a callback surface of its own.
	Contacts []RadarContactView
	// BlinkPhase is the committed bit-0 radar phase. It carries no countdown
	// or surface dirty flags; presentation consumes only this scalar
	// [R-CORE-03][03 §3.6].
	BlinkPhase uint8
	// MarkerMode retains the historical field name for the committed viewport
	// developer selector [03 §3.12]. Host client options mirror its source for
	// paused inspection; it is not a minimap mode (DESIGN_DEVELOPER_TOOLS §3.1).
	MarkerMode uint8
}

// EventKind identifies an ordered transient presentation cue.  Cues are not
// authoritative state and must not be used to drive simulation decisions.
type EventKind uint8

const (
	EventKindInvalid EventKind = iota
	EventKindCOBSFX
	EventKindNanolathe
	EventKindMuzzleFlash
	EventKindSmokeStart
	EventKindSmokeEnd
	EventKindProjectileTrail
	EventKindImpact
	EventKindWaterImpact
	EventKindExplosion
	EventKindLHTFlash
	EventKindShake
	EventKindCorpse
	EventKindAudio
	EventKindStatus
	// EventKindAnnounce is a battle message-line announcement: a finished line
	// of text, the ring class it is posted under and the slot it is attributed
	// to. It is a different thing from EventKindStatus, which is a unit
	// caption/voice request keyed by an audio slot and arbitrated by the audio
	// queue; an announcement has no audio slot and goes straight to the
	// message ring [07 R-HUD-03 §14.3][08 R-CAMP-01 §9].
	EventKindAnnounce
	// EventKindMusicIntensity carries an admitted local battle-activity weight
	// in Magnitude and its captured local owner in Team [03 R-AUD-01 §5].
	EventKindMusicIntensity
)

// String names the event kind for diagnostics; an out-of-range value reads as
// "invalid".
func (k EventKind) String() string {
	names := [...]string{"invalid", "cob_sfx", "nanolathe", "muzzle_flash", "smoke_start", "smoke_end", "projectile_trail", "impact", "water_impact", "explosion", "lht_flash", "shake", "corpse", "audio", "status", "announce", "music_intensity"}
	if int(k) >= len(names) {
		return names[0]
	}
	return names[k]
}

// EventView is an ordered transient cue admitted during one authoritative
// tick. Sequence preserves producer order for presentation playback.
type EventView struct {
	// Copied impact weapon values for modern presentation (DESIGN_GPU_RENDERER §25).
	HasBlastProfile           bool
	BlastAreaOfEffect         int32
	BlastDamage               int32
	ID                        uint32
	Sequence                  uint64
	Tick                      uint32
	Kind                      EventKind
	Source                    pool.Handle
	Target                    pool.Handle
	EffectID                  uint32
	Piece                     int32
	SFXType                   int32
	SFXClass                  SFXClass
	Graphic                   string
	X, Y, Z                   numeric.Fixed
	TargetX, TargetY, TargetZ numeric.Fixed
	Lifetime                  int32
	ExpiryTick                uint32
	Mode                      uint8
	Team                      uint8
	PaletteRow                int16
	Magnitude                 int32
	AssetID                   string
	SequenceID                string
	DurationsA                []int32
	DurationsB                []int32
	LoopA                     bool
	LoopB                     bool
	FlashRadius               int32
	FlashLevel                int32
	HasFlashDisc              bool
	// HasCalculatedFlash and CalculatedTable are the explosion pool's
	// SECONDARY cursor over a procedurally generated disc [06 R-WFX-01 §2],
	// the same pair EffectView carries. Producers set them on the staged
	// event, so the committed event has to carry them too; the table index is
	// 0..2 and the flag is separate so a zero value cannot read as table 0.
	HasCalculatedFlash     bool
	CalculatedTable        uint8
	Strip                  int8
	NanolatheIndex         int32
	NanolatheCount         int32
	NanolatheGeometryKnown bool
	// NanolatheActiveUntil is the committed unit-caption/work highlight stamp;
	// zero means the producer supplied no stamp [04 R-ORD-01 §1].
	NanolatheActiveUntil    uint32
	NanolatheTargetBoxKnown bool
	NanolatheTargetMin      [3]numeric.Fixed
	NanolatheTargetMax      [3]numeric.Fixed
	// NanolatheBoxAtSource: the box above sits at the SOURCE end of the
	// segment and the published target point is the destination
	// [05 R-WORK-01 §8].
	NanolatheBoxAtSource bool
	Sound                string
	AudioPositional      bool
	// AudioAnonymous identifies an authored weapon path, not a named cue [03 §8.3].
	AudioAnonymous bool
	AudioWater     bool
	AudioAudible   bool
	// Status events are semantic unit-caption requests. They are consumed by
	// the presentation edge, never by authoritative simulation [03 §8.3][07
	// R-HUD-03 §14].
	StatusKind  uint8
	StatusText  string
	StatusClass uint8
	// AnnounceSlot is the player slot an EventKindAnnounce line is attributed
	// to — the ring's speaker byte, which selects the logo and colour the
	// message column draws beside the line. Sentinel 10 is "no speaker"
	// [07 R-HUD-03 §14.3][08 R-CAMP-01 §9].
	AnnounceSlot uint8
}

// ResultScore is one player's committed result statistic.
type ResultScore struct {
	Player           int
	Team             int
	Name             string
	Logo             uint8
	Kills            int
	Losses           int
	EnergyProduced   int
	MetalProduced    int
	EnergyConsumed   int
	MetalConsumed    int
	EnergyWasted     int
	MetalWasted      int
	CommandersKilled int
	CommandersLost   int
	Score            int
	Kind             string
}

// ResultView is the committed terminal result shown by the frontend.
type ResultView struct {
	Ended      bool
	Kind       string
	WinnerTeam int
	Winners    []int
	Losers     []int
	Reason     string
	Tick       uint32
	ArmedTick  uint32
	Countdown  int16
	Draw       bool
	Scores     []ResultScore
	// ColumnMaxima are the seven ENDMSN bar maxima in Kills, Losses,
	// EProduced, MProduced, EWasted, MWasted, Score order. They are part of
	// the committed result so presentation never derives denominators from the
	// live world [08 R-CAMP-01 §7].
	ColumnMaxima [7]int
	// Survival is the Survival battle's line under the rows
	// (docs/DESIGN_SURVIVAL.md §8); nil for every other battle.
	Survival *SurvivalResult
}

// Survival director phases, as SurvivalStatus.Phase carries them.
const (
	SurvivalGrace uint8 = iota
	SurvivalWarning
	SurvivalActive
	SurvivalDowntime
)

// SurvivalApproach is one announced entry point in whole map pixels and its
// bearing from the survivor base (east at zero, south at a quarter turn).
// It is detached presentation geometry, not a spawn site or an attacker contact
// (docs/DESIGN_SURVIVAL.md §6.7 and §9).
type SurvivalApproach struct {
	X, Z  int32
	Angle uint16
}

// SurvivalStatus is one tick's Survival director state: the wave the phase
// refers to, the phase, whole seconds to the phase's end and the attacker's
// live units.
type SurvivalStatus struct {
	Active      bool
	Wave        int32
	Phase       uint8
	SecondsLeft int32
	Attackers   int32
	Score       int64 // the team's Survival score so far
	// Approaches contains only the current warning's announced directions, in
	// plan order; it is empty in every other phase. The fixed array owns its
	// geometry across frame reuse and covers the director's three directions.
	Approaches    [3]SurvivalApproach
	ApproachCount uint8
}

// SurvivalResult is the survivors' Survival outcome; the score and its
// counters are the team's (docs/DESIGN_SURVIVAL.md §8).
type SurvivalResult struct {
	Waves      int32  `json:"waves_survived"`
	Reached    int32  `json:"wave_reached"`
	TicksAlive uint32 `json:"ticks_alive"`
	Damage     int64  `json:"damage_value"`
	WavePoints int64  `json:"wave_points"`
	Destroyed  int64  `json:"value_destroyed"`
	Lost       int64  `json:"value_lost"`
	Score      int64  `json:"score"`
	// SlotDamage is each survivor slot's share of Damage.
	SlotDamage [PlayerRowSlots]int64 `json:"slot_damage"`
}

// Copy returns an independent copy, nil for nil.
func (r *SurvivalResult) Copy() *SurvivalResult {
	if r == nil {
		return nil
	}
	c := *r
	return &c
}

// PlayerRowSlots is the number of player slots published every tick. Retail
// scans the same ten slots in slot order for the score panel's rows and for
// the result rows [07 R-HUD-04 §1][08 R-CAMP-01 §7][I1].
const PlayerRowSlots = 10

// PlayerRow is one player slot's live per-tick state, published every tick so
// the Space-held Kills/Losses panel has the row filter's six terms, the two
// counter pairs and the rank byte without reaching into the session
// [07 R-HUD-04 §1][I6].
//
// It is deliberately separate from ResultScore: ResultScore is the latched
// end-of-battle statistic row of [08 R-CAMP-01 §7] (economy totals, score,
// win/lose kind) and exists only once the result is collected, while this row
// exists on every tick of a live battle and carries only what the panel's scan
// reads.
type PlayerRow struct {
	// UnitSlotStart is the first reserved pool record, even when empty. The
	// optional opponent-facing preview probes this exact slot (CP-UD-2).
	UnitSlotStart pool.Handle
	// Present is the record-exists term of the row filter.
	Present bool
	// Name is the player name written at (x0+9, y+6).
	Name string
	// Logo is the lobby record's logo byte, the frame number of the side-logo
	// GAF entry the row's logo is drawn from.
	Logo uint8
	// Kills and Losses are the slot's two 16-bit counters, widened. They are
	// the same words the result rows and the kill-lead line read
	// [08 R-CAMP-01 §7][08 R-CAMP-01 §9].
	Kills  int
	Losses int
	// CommandersKilled and CommandersLost are the pair the panel prints
	// instead when the commander-death option word is 2 (Deathmatch)
	// [07 R-HUD-04 §1][07 R-FE-01 §7].
	CommandersKilled int
	CommandersLost   int
	// Controller is the slot's controller byte; the row filter admits 1, 2
	// and 3 (human, local, remote — [08 R-SKIR-01 §1]).
	Controller uint8
	// Side is the slot's side byte; the neutral side 10 is excluded.
	Side uint8
	// Watcher is the lobby record's watcher bit (0x40); a watcher gets no row.
	Watcher bool
	// LiveUnits is the slot's live-unit count. The filter admits the slot when
	// this is nonzero or the auxiliary word is zero.
	LiveUnits int
	// Auxiliary is the per-slot word doc 08 leaves unnamed, the second half of
	// the live-unit term [07 R-HUD-04 §1][08 R-CAMP-01 §7].
	Auxiliary uint32
	// Rank is the slot's rank byte: the panel emits rows in rank order and
	// compacts a vacated rank in the same frame [07 R-HUD-04 §1], and a
	// credited kill moves the rank up the ladder [08 R-CAMP-01 §9].
	Rank uint8
	// Allies is this slot's first alliance row, indexed by the target owner.
	// The contextual-order hostility predicate reads the acting slot's row
	// only; the frame carries the same directional relation so cursor
	// prediction never reaches mutable session state [04 §3.4][05 R-SHARE-01
	// §1][I6].
	Allies [PlayerRowSlots]bool

	// The fields below are the online sharing and alliance state the Tab
	// strip's SHARE and ALLIES screens read (DESIGN_MULTIPLAYER §6.7, §7.1);
	// every one is zero outside an online battle (Frame.Sharing.Online).
	//
	// AlliedBy is this slot's row B: each slot's declaration toward this one,
	// the transpose of Allies across the rows rather than a copy (§6.7 Q22).
	// The Allies indicator of [07 "Tab options menu and manual exit"] for the
	// local seat L and row j is Players[L].AlliedBy[j]<<1 | Players[L].Allies[j].
	AlliedBy [PlayerRowSlots]bool
	// SharedVictory is the slot's shared-victory bit [05 R-SHARE-01 §1].
	SharedVictory bool
	// Team is the slot's lobby team symbol, 0..4 a team and 5 none. A row
	// sharing the local seat's team (other than none) is greyed in the
	// Allies window: a battleroom team cannot be broken in battle.
	Team uint8
	// ShareMetal, ShareEnergy, ShareMapping and ShareRadar are the slot's
	// share options, option-word bits 1, 2, 5 and 6 [05 R-SHARE-01 §3]. The
	// thresholds ride EconomyView.
	ShareMetal, ShareEnergy, ShareMapping, ShareRadar bool
	// GiftTarget says the local seat may name this slot as a SHARE target
	// now, and AllianceTarget that its ally button is active now: each is the
	// receiver's own admission evaluated for Sharing.Seat, so a screen offers
	// exactly what every replica admits [05 R-SHARE-01 §5]
	// [07 "Tab options menu and manual exit"].
	GiftTarget     bool
	AllianceTarget bool
}

// SharingView is the local seat's standing for the online sharing and
// alliance screens (DESIGN_MULTIPLAYER §7.1); it is zero outside an online
// battle. The per-slot halves are on PlayerRow.
type SharingView struct {
	// Online says the battle offers the Tab strip's SHARE and ALLIES screens,
	// which retail offers only in a networked session [07 R-CAM-01 §2].
	Online bool
	// Seat is the seat the answers below and PlayerRow's targets are for.
	Seat uint8
	// MayShare says the seat may issue sharing and alliance commands now: a
	// playing human seat, not a watcher.
	MayShare bool
	// SharedVictoryChangeable says the Allies window's VICTORY box is not
	// greyed: the seat is not a watcher and its lobby team has fewer than two
	// seated rows.
	SharedVictoryChangeable bool
}

// FogView is the committed two-channel fog cache [03 §3.3].
type FogView struct {
	W, H             int32
	OriginX, OriginZ int32
	Ch0, Ch1         []uint8
	Valid            bool
	// Version identifies the completed derived fog bytes in this frame slot.
	Version uint64
	// Source distinguishes a replacement visibility service at the frame
	// boundary [03 §2.4]. Zero retains dynamic fixture behaviour.
	Source uint64
}

// WindView is the committed wind used by presentation [01 §7.3][I6].
// Strength retains the current integer speed; rendering owns its visual scale.
type WindView struct {
	Heading  uint16
	Strength int32
}

// Frame is one committed tick-end presentation payload.  It owns all slices;
// after Publish succeeds the writer must treat the frame as immutable until
// the next permitted BeginWrite reuse.
type Frame struct {
	// Interface is this tick's local-interface facts (InterfaceFacts). The
	// buffer retains a copy of every valid one at Publish, independently of
	// the slot rotation. BigBrother's notices are no longer published: the
	// host's local state raises them while consuming these facts.
	Interface InterfaceFacts

	Tick uint32
	Wind WindView
	// Developer is an opt-in, detached diagnostic observation [I6].
	Developer *DeveloperView
	// ViewingPlayer is the observer for this committed frame; selection keeps
	// its separate true-local owner [03 R-VIS-01 §4].
	ViewingPlayer uint8
	// MainViewRadarDots is the committed visibility-rule answer for the Modern
	// main-view contact feature (DESIGN_INTERFACE_HUD_INPUT "Modern radar dots").
	MainViewRadarDots bool
	// ShootAll is the committed target-admission gate shown in battle Options.
	ShootAll bool
	// Paused is the scheduler state captured at this completed tick-end
	// publication. A pause transition can take effect synchronously without
	// another completed tick; UI keeps its own canonical truth for that interval
	// [01 §4.3][07 §11].
	Paused      bool
	Units       []UnitView
	Projectiles []ProjectileView
	Features    []FeatureView
	Effects     []EffectView
	Debris      []DebrisView
	Fragments   []FragmentView
	// Strips is every live strip-object sub-record, in the composer's walk
	// order: strips ascending, objects in insertion order, sub-records in
	// vector order [03 §1][03 R-STRIP-01 §2]. Strip objects are authoritative
	// simulation state swept in phase 11, so presentation cannot read them
	// directly; this is the committed copy it draws from [I6].
	Strips              []StripView
	OrderQueues         []OrderQueueView
	Economy             []EconomyView
	EconomyFlows        []EconomyFlowView
	EconomyHolds        []EconomyHoldView
	EconomyHoldsAllowed bool
	Selection           SelectionView
	CommandPage         CommandPageView
	Builds              []BuildProgressView
	Visibility          VisibilityView
	Radar               RadarView
	Events              []EventView
	Fog                 FogView
	Result              ResultView
	// Survival is the Survival director's committed state for the HUD
	// (docs/DESIGN_SURVIVAL.md §9); zero outside Survival.
	Survival SurvivalStatus
	// Players is the ten player slots' live per-tick rows, indexed by slot,
	// slot 0..9 ascending [07 R-HUD-04 §1][I1]. Every slot is written every
	// tick; an absent record publishes its zero value with Present false.
	Players [PlayerRowSlots]PlayerRow
	// Shake is the authoritative camera jitter offset produced at phase 10
	// [03 §5.6][01 §4.4]. The session advances the shake driver with CRT draws
	// and publishes the cumulative offset; presentation only applies it.
	ShakeOffsetX   int32
	ShakeOffsetY   int32
	ShakeActive    bool
	ShakeDuration  int32
	ShakeRemaining int32
	ShakeAmpX      int32
	ShakeAmpY      int32
	// Strip is the Space-held bottom slide strip's three readouts
	// [07 §6][07 R-HUD-04 §4]. They are scheduling and lobby scalars, not
	// simulation state, and the strip is the only consumer.
	Strip StripReadout
	// Sharing is the local seat's standing for the online SHARE and ALLIES
	// screens; zero outside an online battle.
	Sharing SharingView
	// retainedVisibility and retainedFog keep this double-buffer slot's last
	// immutable presentation copies while Reset restores the public zero-value
	// shape expected by ordinary frame writers. The retained observer is part
	// of the coverage-copy key: View changes grids without dirtying caches.
	retainedDeveloper     *DeveloperView
	retainedViewingPlayer uint8
	retainedVisibility    VisibilityView
	retainedFog           FogView
}

// StripReadout carries what the §6 slide strip prints: the game time is the
// frame's own tick, so only the unit limit and the two speed words need
// publishing [07 §6][07 R-HUD-04 §4].
type StripReadout struct {
	// UnitLimit is the session's per-player unit limit — the `(Max %d)` half
	// of `Total Units: %d (Max %d)`. The count half is the viewing slot's live
	// unit count, which Players already carries [07 R-HUD-03 §12].
	UnitLimit int32
	// ActiveSpeed and RequestedSpeed are the scheduler's two speed words:
	// ActiveSpeed is the adapted current speed the tick-budget adaptation
	// steps, RequestedSpeed the target the speed keys set. The strip's
	// `Normal`-versus-`%+d` branch reads the ACTIVE word, and the `(+/-n)`
	// suffix carries the REQUESTED word, appended only while the two differ
	// [07 §6][07 R-CAM-01 §3].
	ActiveSpeed    int32
	RequestedSpeed int32
}

// Reserve preallocates top-level slices. It preserves existing values and
// capacities; call it before the first publication when stable allocation
// behavior is required.
func (f *Frame) Reserve(c Capacities) {
	if f == nil {
		return
	}
	f.Units = reserve(f.Units, c.Units)
	f.Projectiles = reserve(f.Projectiles, c.Projectiles)
	f.Features = reserve(f.Features, c.Features)
	f.Effects = reserve(f.Effects, c.Effects)
	f.Debris = reserve(f.Debris, c.Debris)
	f.Fragments = reserve(f.Fragments, c.Fragments)
	f.OrderQueues = reserve(f.OrderQueues, c.OrderQueues)
	f.Builds = reserve(f.Builds, c.Builds)
	f.Events = reserve(f.Events, c.Cues)
	f.Selection.Handles = reserve(f.Selection.Handles, c.Selection)
	f.CommandPage.ProductKeys = reserve(f.CommandPage.ProductKeys, c.CommandProducts)
	f.CommandPage.AllowedProducts = reserve(f.CommandPage.AllowedProducts, c.CommandProducts)
	f.CommandPage.GeneratedProducts = reserve(f.CommandPage.GeneratedProducts, c.CommandProducts)
	f.Visibility.Visible = reserve(f.Visibility.Visible, c.Visibility)
	f.Radar.Contacts = reserve(f.Radar.Contacts, c.RadarContacts)
	f.Fog.Ch0 = reserve(f.Fog.Ch0, c.Fog)
	f.Fog.Ch1 = reserve(f.Fog.Ch1, c.Fog)
}

func reserve[T any](s []T, n int) []T {
	if n <= cap(s) {
		return s
	}
	dst := make([]T, len(s), n)
	copy(dst, s)
	return dst
}

// Reset clears the frame in place while retaining every slice capacity,
// including nested routes, piece transforms, effect/cue durations, result
// lists, visibility words, and fog channels.
//
// Unit, feature and radar contact element bodies are retained beneath the
// truncated length rather than zeroed (their nested slices are still
// truncated to length zero): their writers assign every element they publish
// in full and reslice its nested storage, and the feature writer
// keeps a per-slot record of what it built so it can leave unchanged elements
// alone (internal/session feature_publication.go). Every retained value
// references only immutable catalog data or the frame's own nested storage,
// so nothing transient is kept alive by leaving them in place.
func (f *Frame) Reset() {
	if f == nil {
		return
	}
	for i := range f.Units {
		f.Units[i].Pieces = f.Units[i].Pieces[:0]
		f.Units[i].Cargo = f.Units[i].Cargo[:0]
	}
	for i := range f.Effects {
		a, b := f.Effects[i].DurationsA, f.Effects[i].DurationsB
		clear(a)
		clear(b)
		f.Effects[i] = EffectView{DurationsA: a[:0], DurationsB: b[:0]}
	}
	for i := range f.OrderQueues {
		primary, secondary := f.OrderQueues[i].Primary, f.OrderQueues[i].Secondary
		resetOrders(primary)
		resetOrders(secondary)
		f.OrderQueues[i] = OrderQueueView{Primary: primary[:0], Secondary: secondary[:0]}
	}
	for i := range f.Events {
		a, b := f.Events[i].DurationsA, f.Events[i].DurationsB
		clear(a)
		clear(b)
		f.Events[i] = EventView{DurationsA: a[:0], DurationsB: b[:0]}
	}
	clear(f.Selection.Handles)
	f.Selection.Handles = f.Selection.Handles[:0]
	clear(f.CommandPage.AllowedProducts)
	f.CommandPage.AllowedProducts = f.CommandPage.AllowedProducts[:0]
	clear(f.CommandPage.ProductKeys)
	f.CommandPage.ProductKeys = f.CommandPage.ProductKeys[:0]
	clear(f.CommandPage.GeneratedProducts)
	f.CommandPage.GeneratedProducts = f.CommandPage.GeneratedProducts[:0]
	clear(f.Result.Winners)
	clear(f.Result.Losers)
	clear(f.Result.Scores)
	f.Result.Winners = f.Result.Winners[:0]
	f.Result.Losers = f.Result.Losers[:0]
	f.Result.Scores = f.Result.Scores[:0]
	clear(f.Projectiles)
	clear(f.Debris)
	clear(f.Fragments)
	clear(f.Economy)
	clear(f.Builds)
	clear(f.Strips)
	f.Units = f.Units[:0]
	f.Projectiles = f.Projectiles[:0]
	f.Features = f.Features[:0]
	f.Effects = f.Effects[:0]
	f.Debris = f.Debris[:0]
	f.Fragments = f.Fragments[:0]
	f.Strips = f.Strips[:0]
	f.OrderQueues = f.OrderQueues[:0]
	f.Economy = f.Economy[:0]
	f.EconomyFlows = f.EconomyFlows[:0]
	f.EconomyHolds = f.EconomyHolds[:0]
	f.EconomyHoldsAllowed = false
	f.Builds = f.Builds[:0]
	f.Events = f.Events[:0]
	f.Tick = 0
	f.Developer = nil
	f.Wind = WindView{}
	f.Paused = false
	f.Interface = InterfaceFacts{Unready: f.Interface.Unready[:0], Ready: f.Interface.Ready[:0]}
	f.ShakeOffsetX = 0
	f.ShakeOffsetY = 0
	f.ShakeActive = false
	f.ShakeDuration = 0
	f.ShakeRemaining = 0
	f.ShakeAmpX = 0
	f.ShakeAmpY = 0
	f.Survival = SurvivalStatus{}
	f.Sharing = SharingView{}
	f.Selection = SelectionView{Handles: f.Selection.Handles}
	f.CommandPage = CommandPageView{
		ProductKeys:       f.CommandPage.ProductKeys,
		AllowedProducts:   f.CommandPage.AllowedProducts,
		GeneratedProducts: f.CommandPage.GeneratedProducts,
	}
	// Keep immutable presentation copies aside while the public frame returns to
	// the ordinary empty writer shape. A later publication may restore them by
	// revision without another map-sized copy [03 §2.4].
	f.retainedViewingPlayer = f.ViewingPlayer
	f.ViewingPlayer = 0
	f.MainViewRadarDots = false
	f.ShootAll = false
	f.retainedVisibility = f.Visibility
	f.retainedFog = f.Fog
	f.Visibility.Visible = f.Visibility.Visible[:0]
	f.Visibility.WordVisible = f.Visibility.WordVisible[:0]
	f.Fog.Ch0 = f.Fog.Ch0[:0]
	f.Fog.Ch1 = f.Fog.Ch1[:0]
	f.Visibility = VisibilityView{Visible: f.Visibility.Visible, WordVisible: f.Visibility.WordVisible}
	for i := range f.Radar.Contacts {
		f.Radar.Contacts[i].Rings = f.Radar.Contacts[i].Rings[:0]
	}
	f.Radar.Contacts = f.Radar.Contacts[:0]
	f.Radar = RadarView{Contacts: f.Radar.Contacts}
	f.Fog = FogView{Ch0: f.Fog.Ch0, Ch1: f.Fog.Ch1}
	f.Result = ResultView{Winners: f.Result.Winners, Losers: f.Result.Losers, Scores: f.Result.Scores, ColumnMaxima: f.Result.ColumnMaxima}
	f.Players = [PlayerRowSlots]PlayerRow{}
}

// RestoreVisibility restores this slot's last immutable visibility copy when
// it already represents version. It is a publication optimization, not a
// general retained-frame API [03 §2.4].
func (f *Frame) RestoreVisibility(source, version uint64) bool {
	if f == nil || source == 0 || !f.retainedVisibility.Valid || f.retainedViewingPlayer != f.ViewingPlayer || f.retainedVisibility.MappingSource != source || f.retainedVisibility.MappingVersion != version {
		return false
	}
	f.Visibility = f.retainedVisibility
	return true
}

// RestoreFog restores this slot's last immutable fog copy for version.
func (f *Frame) RestoreFog(source, version uint64) bool {
	if f == nil || source == 0 || !f.retainedFog.Valid || f.retainedFog.Source != source || f.retainedFog.Version != version {
		return false
	}
	f.Fog = f.retainedFog
	return true
}

func resetOrders(s []OrderView) {
	for i := range s {
		route := s[i].Route
		clear(route)
		s[i] = OrderView{Route: route[:0]}
	}
}

// Buffer is the committed-frame buffer: preallocated slots the simulation
// publishes into and presentation reads from.
//
// By default the writer alternates between two slots, the committed tick and
// the one it is refilling, and readers run between writes on the writer's own
// goroutine. SetConcurrentReaders widens the rotation for a presentation that
// reads beside a writer on another goroutine (docs/DESIGN_GPU_RENDERER.md
// §13.13): such a reader pins the slots it reads, and the writer only ever
// refills the oldest slot that is neither pinned nor the committed one. A mutex
// guards the slot bookkeeping and the retained event queue; slot contents need
// none, because a pinned or committed slot is never written.
type Buffer struct {
	mu sync.Mutex
	// space wakes a writer waiting for a slot to leave its last pin. With the
	// widened rotation the recorder's pair can never exhaust it; the wait is the
	// correctness backstop, not an expected path.
	space *sync.Cond
	slots [concurrentBufferSlots]Frame
	// seq is each slot's publication sequence number, zero for a slot that was
	// never published; pins counts the readers holding it.
	seq  [concurrentBufferSlots]uint64
	pins [concurrentBufferSlots]int32
	// rotation is how many slots the writer rotates through; zero means two.
	rotation  int
	nextSeq   uint64
	committed int // zero means no publication; otherwise slot+1
	// current mirrors committed for Current, which the synchronous recorders
	// call per drawn object: an atomic load publishes the slot's contents as
	// the lock did, without taking it.
	current   atomic.Pointer[Frame]
	writeSlot int
	writing   bool
	lastTick  uint32
	published bool
	// previousSlot names the slot published immediately before the committed
	// one, and previousValid says whether it is a blendable earlier tick.
	// Enhanced presentation blends the two most recent committed ticks
	// (docs/DESIGN_GPU_RENDERER.md §13.5); every other consumer reads only
	// Current. BeginWrite clears the flag: with two slots the writer reuses
	// exactly that slot, so the older tick stops existing the moment a write
	// starts, and the unpinned reader contract keeps that rule for every
	// rotation [I6].
	previousSlot  int
	previousValid bool
	// Retained committed events, drained by the presentation consumer. See
	// event_retention.go: the slots carry current STATE, which the next
	// publication legitimately supersedes, while events are one-shot
	// occurrences that must survive until they are applied
	// [03 R-AUD-01 §7][03 §2.4][I6].
	pendingEvents   []EventView
	pendingDropped  uint64
	pendingOverflow bool
	// Retained local-interface facts, drained by the host's local interface
	// state (DrainInterfaceFacts). Like events they are one per tick and must
	// survive the slot rotation until applied, in tick order. factsDropped
	// counts the ticks whose facts the full queue refused, and
	// factsDroppedTick is the newest of them.
	pendingFacts     []InterfaceFacts
	factsDropped     uint64
	factsDroppedTick uint32
}

// concurrentBufferSlots is the widened rotation. A reader beside the writer
// pins at most one blend pair at a time, the writer holds one slot, and the
// remainder retains a catch-up batch of up to five sub-ticks [01 §4.3] until
// the host observes each publication in order after joining the writer.
const concurrentBufferSlots = 8

// MaxBufferSlots is the most slots a Buffer's writer ever rotates through: two
// by default, all of them once SetConcurrentReaders widens the rotation.
// Publication-side caches kept per slot size themselves by it, so the widened
// rotation of the asynchronous window finds each slot's own entry instead of
// evicting one on every write.
const MaxBufferSlots = concurrentBufferSlots

// NewBuffer constructs a two-slot buffer and reserves the requested top-level
// capacities in both slots. With no argument, the zero-value capacities are
// used; callers may call Frame.Reserve before the first write.
func NewBuffer(capacities ...Capacities) *Buffer {
	b := &Buffer{}
	if len(capacities) != 0 {
		b.slots[0].Reserve(capacities[0])
		b.slots[1].Reserve(capacities[0])
	}
	return b
}

// SetConcurrentReaders widens the writer's rotation to every slot, for a
// presentation that pins what it reads while the writer runs on another
// goroutine (docs/DESIGN_GPU_RENDERER.md §13.13). The two-slot default keeps a
// headless or single-goroutine run at its old footprint. Call it between
// writes; it never narrows the rotation, since a slot in the wider range may
// hold a publication a reader still expects.
func (b *Buffer) SetConcurrentReaders() {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.rotation = concurrentBufferSlots
	b.mu.Unlock()
}

func (b *Buffer) rotationLocked() int {
	if b.rotation <= 0 {
		return 2
	}
	return b.rotation
}

// BeginWrite returns a slot for the next publication after resetting it: the
// oldest slot in the rotation that is neither committed nor pinned. Only one
// simulation writer may call this method. Calling it again before Publish
// restarts the same pending write.
func (b *Buffer) BeginWrite() *Frame {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	idx := b.writeSlot
	if !b.writing {
		for {
			if idx = b.freeSlotLocked(); idx >= 0 {
				break
			}
			if b.space == nil {
				b.space = sync.NewCond(&b.mu)
			}
			b.space.Wait()
		}
	}
	b.writeSlot = idx
	b.writing = true
	// The pending write may overwrite the older of the two committed ticks, so
	// the unpinned previous slot is unavailable until this write is published
	// (docs/DESIGN_GPU_RENDERER.md §13.5).
	b.previousValid = false
	b.mu.Unlock()
	// The chosen slot is neither committed nor pinned, so no reader can reach
	// it while it is reset outside the lock.
	f := &b.slots[idx]
	f.Reset()
	return f
}

// freeSlotLocked picks the writer's next slot: the oldest publication in the
// rotation that no reader holds, other than the committed one. It returns -1
// when every candidate is pinned.
func (b *Buffer) freeSlotLocked() int {
	best := -1
	for i := range b.rotationLocked() {
		if i == b.committed-1 || b.pins[i] > 0 {
			continue
		}
		if best < 0 || b.seq[i] < b.seq[best] {
			best = i
		}
	}
	return best
}

// Publish commits the pending write at tick. Tick values must increase
// strictly, matching the one publication after each completed authoritative
// tick required by [01 §4.4]. A failed publication leaves the pending write
// available for correction and retry.
func (b *Buffer) Publish(tick uint32) error {
	if b == nil {
		return ErrPublishWithoutWrite
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.writing {
		return ErrPublishWithoutWrite
	}
	if b.published && tick <= b.lastTick {
		return ErrNonMonotonicTick
	}
	f := &b.slots[b.writeSlot]
	f.Tick = tick
	// Every committed tick's events join the retained queue exactly once, in
	// raise order, before the slot becomes readable. A publication cadence
	// faster than the presentation drain therefore supersedes state but never
	// discards an occurrence [03 R-AUD-01 §7][I6].
	b.retainCommittedEvents(f.Events)
	// Each tick's local-interface facts likewise join their own queue, so the
	// host's local state advances across every tick of a catch-up batch
	// whichever publication it presents (DESIGN_MULTIPLAYER §16.2 M2-C6). A
	// republication carries none: the paused-input boundary runs no sweep.
	b.retainInterfaceFacts(&f.Interface)
	// The slot being superseded becomes the previous tick. Before the second
	// publication there is none (docs/DESIGN_GPU_RENDERER.md §13.5).
	if b.committed != 0 {
		b.previousSlot = b.committed - 1
		b.previousValid = true
	}
	b.commitLocked()
	b.lastTick = tick
	b.published = true
	return nil
}

// commitLocked makes the pending write the committed slot and numbers it.
func (b *Buffer) commitLocked() {
	b.nextSeq++
	b.seq[b.writeSlot] = b.nextSeq
	b.committed = b.writeSlot + 1
	b.current.Store(&b.slots[b.writeSlot])
	b.writing = false
}

// Republish commits the pending write at the tick that is already committed,
// replacing the committed view of that same tick without advancing it. Its one
// caller is the paused-input boundary (docs/DESIGN_INTERFACE_HUD_INPUT.md
// §3.12): while the scheduler is paused no sub-tick runs, so a command that
// takes effect must reach presentation on the tick that already ran.
//
// The superseded slot holds the SAME tick, so it is not a previous tick and
// must not become one: BeginWrite has already cleared the previous pair and
// this method leaves it cleared, so Previous reports nil until the next
// ordinary publication supplies a real earlier tick. That is what keeps the
// Enhanced blend from pairing two copies of one tick
// (docs/DESIGN_GPU_RENDERER.md §13.5) [I6].
func (b *Buffer) Republish(tick uint32) error {
	if b == nil {
		return ErrPublishWithoutWrite
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.writing {
		return ErrPublishWithoutWrite
	}
	if !b.published || tick != b.lastTick {
		return ErrRepublishTick
	}
	f := &b.slots[b.writeSlot]
	f.Tick = tick
	// Only occurrences staged since the last publication are here: the writer
	// resets its staging window at every commit, so a republication retains
	// what the paused boundary raised and never the previous tick's again
	// [03 R-AUD-01 §7][I6].
	b.retainCommittedEvents(f.Events)
	b.commitLocked()
	return nil
}

// Current returns the committed frame, or nil before the first successful
// publication. An unpinned reader may use the frame only while the writer is
// quiescent — on the writer's own goroutine, or after joining it; a reader
// beside a running writer pins instead.
func (b *Buffer) Current() *Frame {
	if b == nil {
		return nil
	}
	return b.current.Load()
}

// Previous returns the frame published immediately before Current, or nil
// before the second publication and while a write is in progress. It is the
// older of the two immutable committed ticks the Enhanced presentation blends
// (docs/DESIGN_GPU_RENDERER.md §13.5); it writes nothing back and no
// simulation path reads it [I6].
func (b *Buffer) Previous() *Frame {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.writing || !b.previousValid {
		return nil
	}
	return &b.slots[b.previousSlot]
}

// PinTick holds, for a reader beside the writer, the newest publication of
// tick and the publication immediately before it. prev is nil when that
// earlier publication is not a blendable earlier tick — there is none, or it
// holds the same tick because the paused-input boundary republished it — which
// is the unpinned Previous rule (§13.5). ok is false when tick is no longer, or
// not yet, held by any slot; nothing is pinned then. Every pinned frame must be
// released with Unpin.
func (b *Buffer) PinTick(tick uint32) (cur, prev *Frame, ok bool) {
	if b == nil {
		return nil, nil, false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	best := -1
	for i := range b.rotationLocked() {
		if b.seq[i] == 0 || b.writing && i == b.writeSlot || b.slots[i].Tick != tick {
			continue
		}
		if best < 0 || b.seq[i] > b.seq[best] {
			best = i
		}
	}
	if best < 0 {
		return nil, nil, false
	}
	return b.pinPairLocked(best)
}

// PinLatest holds the committed frame and the publication before it, under the
// same rules as PinTick. cur is nil before the first publication.
func (b *Buffer) PinLatest() (cur, prev *Frame) {
	if b == nil {
		return nil, nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.committed == 0 {
		return nil, nil
	}
	cur, prev, _ = b.pinPairLocked(b.committed - 1)
	return cur, prev
}

func (b *Buffer) pinPairLocked(idx int) (cur, prev *Frame, ok bool) {
	b.pins[idx]++
	cur = &b.slots[idx]
	if want := b.seq[idx] - 1; want > 0 {
		for i := range b.rotationLocked() {
			if b.seq[i] != want || b.writing && i == b.writeSlot {
				continue
			}
			if b.slots[i].Tick < cur.Tick {
				b.pins[i]++
				prev = &b.slots[i]
			}
			break
		}
	}
	return cur, prev, true
}

// Unpin releases one hold on f taken by PinTick or PinLatest. A nil frame is
// ignored, so a caller can release both halves of a pair unconditionally.
func (b *Buffer) Unpin(f *Frame) {
	if b == nil || f == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := range b.slots {
		if &b.slots[i] != f {
			continue
		}
		if b.pins[i] > 0 {
			b.pins[i]--
			if b.pins[i] == 0 && b.space != nil {
				b.space.Broadcast()
			}
		}
		return
	}
}

// PublicationsSince visits, oldest first, every publication numbered after seq
// that the rotation still holds, and returns the newest number visited (seq
// itself when there is none). It is for a host observing each publication in
// order after joining a writer that may have published several; a publication
// the rotation has already reused is skipped. The writer must be quiescent
// while visit reads the frames.
func (b *Buffer) PublicationsSince(seq uint64, visit func(f *Frame)) uint64 {
	if b == nil {
		return seq
	}
	b.mu.Lock()
	var order [concurrentBufferSlots]int
	n := 0
	for i := range b.rotationLocked() {
		if b.seq[i] > seq && !(b.writing && i == b.writeSlot) {
			order[n] = i
			n++
		}
	}
	slices.SortFunc(order[:n], func(x, y int) int { return cmp.Compare(b.seq[x], b.seq[y]) })
	newest := seq
	if n > 0 {
		newest = b.seq[order[n-1]]
	}
	b.mu.Unlock()
	for _, i := range order[:n] {
		visit(&b.slots[i])
	}
	return newest
}

// PublicationSeq reports the number of the committed publication, zero before
// the first.
func (b *Buffer) PublicationSeq() uint64 {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.committed == 0 {
		return 0
	}
	return b.seq[b.committed-1]
}

// PublishedTick reports the last committed tick.
func (b *Buffer) PublishedTick() (uint32, bool) {
	if b == nil {
		return 0, false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.published {
		return 0, false
	}
	return b.lastTick, true
}

// retainedInterfaceFactsCapacity bounds the retained fact queue. It is a
// Nanolathe safety bound with no retail counterpart, like the event queue's:
// a host that consumes local-interface facts drains them at every host step,
// so the queue holds one catch-up batch (at most five ticks [01 §4.3]), and
// only a consumer that stopped draining for 256 ticks fills it.
//
// A full queue keeps the oldest ticks and refuses every newer tick's facts
// until the next drain, counting each refusal and remembering the newest
// refused tick (InterfaceFactsDropped); it never rewrites a retained tick. So
// one drain returns a contiguous run of ticks and the gap, if any, lies
// entirely after it. What the gap's ticks would have told the local state is
// then unknown — which selected units were unready at a visit, and whether
// BigBrother cycled — and the host resynchronises from the newest committed
// frame at or after the gap (hud.LocalInterface.ResyncAfterGap, called from
// the battle host's advanceLocalInterface).
const retainedInterfaceFactsCapacity = 256

// retainInterfaceFacts appends a deep copy of one tick's valid facts. The
// slices are copied because the frame slot is reset and reused by a later
// BeginWrite. The caller holds b.mu.
func (b *Buffer) retainInterfaceFacts(f *InterfaceFacts) {
	if b == nil || f == nil || !f.Valid {
		return
	}
	if len(b.pendingFacts) >= retainedInterfaceFactsCapacity {
		b.factsDropped++
		b.factsDroppedTick = f.Tick
		return
	}
	kept := *f
	kept.Unready = slices.Clone(f.Unready)
	kept.Ready = slices.Clone(f.Ready)
	b.pendingFacts = append(b.pendingFacts, kept)
}

// DrainInterfaceFacts moves every retained tick's facts into dst, oldest tick
// first, and empties the queue. The caller owns the returned slice until its
// next drain; passing the previous result back reuses its capacity. Draining
// twice with no publication in between returns nothing, so each tick is
// applied exactly once.
func (b *Buffer) DrainInterfaceFacts(dst []InterfaceFacts) []InterfaceFacts {
	dst = dst[:0]
	if b == nil {
		return dst
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.pendingFacts) == 0 {
		return dst
	}
	dst = append(dst, b.pendingFacts...)
	clear(b.pendingFacts)
	b.pendingFacts = b.pendingFacts[:0]
	return dst
}

// InterfaceFactsDropped reports how many ticks' facts the full queue has
// refused since the buffer was made, and the newest refused tick. A host
// compares the count with the one it last saw: a change means its local state
// missed the ticks up to newest and must resynchronise rather than advance
// silently from incomplete facts.
func (b *Buffer) InterfaceFactsDropped() (count uint64, newest uint32) {
	if b == nil {
		return 0, 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.factsDropped, b.factsDroppedTick
}
