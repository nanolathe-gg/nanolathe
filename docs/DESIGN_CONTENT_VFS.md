# Content, VFS and formats

The engine owns no content. Every byte it runs on is authored data from a
retail install, reached through one logical namespace, parsed by lossless
readers, and compiled once into immutable definitions before the first tick.
This document describes that path: the overlay that resolves a logical name to
bytes, the format readers that turn those bytes into structures, the catalogs
that turn structures into definitions with retail's defaults and conversions
already applied, and the preference store that survives a restart.

Related documents: [ARCHITECTURE.md](ARCHITECTURE.md) for the package map and
citation conventions, [INVARIANTS.md](INVARIANTS.md) for the rules every diff
is reviewed against, [SPEC_CONFLICTS.md](SPEC_CONFLICTS.md) for the places
where the reference install disproves the written contract.

## 1. Purpose and boundary

This area answers three questions and nothing else.

* **Where do these bytes come from?** `vfs` resolves a logical path such as
  `gamedata/sidedata.tdf` against an ordered overlay of loose directories and
  HPI-family archives, returns the winning bytes, and records who won and who
  was shadowed `[02 §2]`.
* **What is in them?** `formats` decodes one authored file into a structure
  and loses nothing on the way — offsets, duplicate records and source order
  survive, because the next layer's decisions depend on them `[02 §4]`
  `[02 §6]` `[02 §7]`.
* **What does the simulation get?** `internal/content` compiles the whole
  install into a `Catalog` of immutable definitions with retail's defaults
  filled in and its unit conversions applied exactly once `[02 §5]`. This is
  where the authored second-and-degree world becomes ticks and 16.16, and
  nothing downstream converts again [I8].

The boundary out of this area is `*content.Catalog` plus the `vfs.FSOps` read
surface. A simulation package takes a compiled catalog and never re-opens a
TDF, never re-applies a conversion, and never mutates a definition; art and
audio resolution happens through the same catalog before a battle starts, not
inside a frame. The boundary in is an ordered list of filesystem roots and a mount plan.

What this area does **not** own: the COB opcode interpreter and the piece
hierarchy built from a 3DO (DESIGN_UNITS_ORDERS_COB), the palette and SHD
lookup tables and the drawing of anything decoded here
(DESIGN_PRESENTATION_CLIENT), the GUI screens that consume a parsed `.gui`
(DESIGN_INTERFACE_HUD_INPUT), and the terrain runtime built from a parsed TNT
(DESIGN_WORLD_VISIBILITY). Those packages take structures from `formats` or
definitions from `content` and go on from there.

## 2. Packages and key types

### 2.1 `vfs` — the logical content namespace

`vfs.New` returns an empty `FS`; `FS.MountGameDirectory(root)` mounts a retail
install with `DefaultRetailMountPlan`, and `MountGameDirectoryWithPlan` takes
an explicit plan. Mounting indexes names and metadata only. Archive payloads
stay on disk until a file is opened, so startup cost is independent of the
size of the install. `FS.MountGameDirectories(roots)` adds an outer root
priority: every later root wins over every earlier root. A one-root list
retains the existing priorities and manifest identity.

Authored page discovery uses the unit name with its final dotted suffix
removed, probes successive nonempty GUI files through the first gap, and
narrows the resulting count once to a byte [02 R-CAT-01 §5]. The selected
page's separate three-bit field does not limit this loader pass. This keeps
page-count metadata faithful even when some counted pages cannot be selected.

| Type | What it is |
|---|---|
| `FS` | The overlay. Holds mounts in search order — priority descending, then mount order descending — so a lookup walks the slice directly with no per-open sort |
| `MountPlan`, `MountTier` | The tier assignment for each archive extension plus the loose root, and a `Revision` string that names the ordering policy in effect |
| `Provenance` | Where a winning entry came from: logical path, original (unfolded) path, provider type, source path, mount root, priority, mount order, compression. `ProviderID()` is its portable identity |
| `EntryInfo` | One indexed file or directory: `Name` (base name), `Path` (logical path), size, directory flag, `Source` provenance |
| `File` | The open handle: reader, reader-at, seeker, closer, plus `Info()` |
| `FSOps` | The narrow read surface everything downstream takes: `Open`, `ReadFileLimit`, `ReadDir`, `Stat`, `CacheStamp`. `*FS` and `*PinnedMount` both satisfy it |
| `Archive` | One opened HPI-family container. `OpenArchive` and `NewArchive` build one; `ArchiveOptions` carries the defensive limits |
| `ManifestRecord`, `ManifestOptions` | The deduplicated identity view: one record per logical path with its winner, its shadowed providers, and optionally the hash of the winning bytes |
| `ProviderInfo` | One mounted provider in precedence order — the unit a diagnostic names |
| `PinnedMount` | An inspection view for one mount: `Open`, `ReadFileLimit`, `Stat`, and `CacheStamp` all resolve against that provider alone, so a missing or unreadable pinned copy cannot acquire a winning overlay provider's bytes or identity. `ReadDir` remains the overlay's directory-enumeration view. |

Reads: `Open`, `ReadFile`, `ReadFileLimit`, `ReadFileRange` (which decodes only
the chunks a byte range needs), `Stat`, `ReadDir` (sorted, the canonical
contract for content consumers), `RetailReadDir` (provider enumeration order,
for the front-end wildcard scans that retail does not sort `[02 R-CAT-01 §1]`),
`Sources` (every provider holding a path, winner first), `Entries` (one record
per mount, for diagnostics), `Providers`, `Notes`, `Manifest`, `ManifestHash`,
`OpenMount`, `Pinned`, `Close`.

`vfs/hpi.go` implements the container: header and footer validation, the
directory-blob cipher, the 9-byte directory entries, and SQSH chunk decoding
`[02 §2]` `[fmt hpi]`. `vfs/hpi_write.go` writes archives for authored test
fixtures; the runtime engine only reads them.

### 2.2 `formats` — lossless readers

Ordinary formats share one package, one file per format. The stateful movie
decoder lives in `formats/zrb`; neither imports rendering or audio devices. Every
reader takes a byte slice (or an `FSOps` plus a logical path) and returns a
structure; readers that need bounds carry an explicit `…Limits` struct with a
`Default…Limits()` so a malformed file cannot request an unbounded allocation.

`LoadThreeDO` is source-faithful: it preserves the raw input, authored object
selection values, source offsets and primitive order. `internal/model` derives
the retail selection swap and stable mean-Y primitive order once for its
immutable presentation model, retaining each compiled primitive's authored
index for source-facing consumers `[02 "Model archive (3DO)"]` `[03 §2.4]`.
Catalog admission calls `model.ValidateSource` before publishing required
models or derived heights. This checks compilation requirements without
allocating presentation geometry or sorting a second time.

| Reader | Owns | Layout authority |
|---|---|---|
| `ParseTDF`, `ParseTDFWithLimits`, `Document`, `Section`, `Item` | The generic authored-text grammar: sections, assignments, nesting, comment blanking, duplicate policy, typed accessors | `[fmt tdf]` `[02 §4]` |
| `LoadGAF`, `GAF`, `GAFEntry`, `GAFFrame` | The animation archive: entries, frame references, sub-frames, the transparent index | `[fmt gaf]` `[02 §6]` |
| `LoadTNT`, `TNT`, `TNTAttribute`, `TNTFeatureRecord` | The map terrain file: version word, tile index, per-cell attributes, feature records | `[fmt tnt]` `[02 §6]` |
| `LoadThreeDO`, `ThreeDO`, `ThreeDOObject`, `ThreeDOPrimitive` | The lossless model archive: the object tree with pointer relocation, authored selection word, vertices, primitives in authored order, texture names, source offsets and raw bytes | `[fmt 3do]` `[02 "Model archive (3DO)"]` |
| `LoadGUI`, `GUI`, `Gadget`, `CommonGadget` | Interface panel files, text and binary form | `[fmt gui]` `[02 §6]` |
| `LoadOTA`, `OTA`, `OTASchema` | Map metadata over a TDF document: the global header, the schema probe, the language-prefixed strings | `[fmt ota]` `[02 §6]` |
| `LoadPAL`, `LoadPaletteTable`, `Palette`, `PaletteTable` | The 768/1024-byte palette and the rectangular lookup tables built on it | `[fmt pal]` `[02 §7]` |
| `LoadFNT`, `FNT`, `FNTGlyph` | The bitmap font: byte height, ignored byte, signed baseline, first code, per-glyph rasters | `[fmt fnt]` `[02 §7]` |
| `LoadPCX`, `PCX` | The run-length image used by the front end | `[fmt pcx]` `[02 §7]` |
| `LoadWAV`, `LoadAudio`, `WAV` | PCM metadata for canonical RIFF/WAVE and the legacy container, sample bytes left in the VFS | `[fmt wav]` `[02 §7]` |
| `zrb.New`, `Decoder.Next`, `Decoder.DecodeAudio` | Smacker 2 movie frames, palette history, static and dynamic Huffman trees, PCM/DPCM soundtrack; bounded state and explicit unsupported-codec rejection | `[fmt zrb]` |

`formats/zrb` retains encoded movie bytes and one indexed image. `Next` returns
reusable palette/image/audio buffers; callers copy any data they retain beyond
the next decode. `DecodeAudio` decodes a selected complete soundtrack without
advancing video state. The shell owns playback cadence, scanline display and
menu restoration; the decoder owns only authored data `[fmt zrb]` `[03 §9]`.

The compiled script archive is decoded by `internal/cob`, not here; its byte
layout is `[fmt cob]` and its behaviour belongs to DESIGN_UNITS_ORDERS_COB.
The unit record's key table is `[fmt fbi]`.

Two writers exist alongside the readers — `gaf_write.go` and
`three_do_write.go` — for authored test fixtures. The runtime engine only
reads these formats.

`Document`/`Section` deliberately preserve source order and duplicate records.
A section builds its resolved lookup vector once and binary-searches it;
`FirstValue`, `LastValue`, `ResolvedAssignments` and the typed accessors sit
on top, so a caller
picks a duplicate policy explicitly instead of inheriting one.

### 2.3 `internal/content` — compiled catalogs

`content.Compile(fs)` walks the install and returns a `*Catalog`;
`CompileWithOptions(fs, Options{...})` is the same compile under explicit
load-time options — the table limits it enforces and an observer for the
loading screen — and the zero value makes it exactly `Compile` `[07 §4]`.

The compile is two-stage `[02 §5]`. Stage 1 discovers and parses each family
into typed records; stage 2 links cross-references. FBI records retain the
retail sort permutation, including its deterministic equal-name ordering. The order of work inside the compile follows the
executable's own `[02 R-CAT-01 §5]`:

1. weapons (`weapons/*.tdf`), retaining the same-ID duplicate diagnostics;
2. units (`units/*.fbi`), then the category registry compiled from their
   category and target strings `[02 R-P0-03]`;
3. features (`features/<group>/*.tdf`, recursive), with successor links
   resolved inside the family;
4. movement classes (`gamedata/moveinfo.tdf`), then the footprint fields
   applied to unit definitions before any placement consumer sees one;
5. sides (`gamedata/sidedata.tdf`), sounds (`gamedata/sound.tdf` and the
   aliases in `gamedata/allsound.tdf`), map headers (`maps/*.ota` paired with
   `maps/*.tnt`), AI profiles (`ai/*.txt`);
6. battle tables (`gamedata/los.tdf`, `gamedata/meteor.tdf`) and the authored
   sight shapes `[03 §3.2]`;
7. link: unit weapon slots resolve against the finished weapon table; build
   menus compile from the side data; the model catalog is sorted and per-unit
   model tops and page-count probes are filled `[02 R-CAT-01 §5]`
   `[02 R-CAT-01 §7]`; generated download pages compile and apply, and the
   downloadable enforcement walks their records' first products there — never
   the build menus' button names `[02 R-CAT-01 §8]`; unit scripts are
   resolved;
8. the manifest hash is taken from the VFS and `Catalog.Hash` is computed over
   canonical bytes.

| Type | What it is |
|---|---|
| `Catalog` | The compiled result: `Units`, `Weapons`, `Features`, `Movement`, `Sides`, `Sounds`, `Maps`, `Categories`, `LOS`, `Meteor`, `Sight`, `AIProfiles`, `Aliases`/`AliasOrder`, `BuildMenus`, `DownloadPlacements`, `SurvivalRoster`, `Warnings`, `Manifest`, `Hash` |
| `UnitDef`, `WeaponDef`, `FeatureDef`, `MovementClass`, `SideDef`, `SoundCategory`, `SoundAlias`, `MapHeader`, `AIProfile`, `LOSTables`, `MeteorDefaults`, `SightShapes` | The immutable definitions. Each carries `DefinitionHeader` as its first field |
| `DefinitionHeader` | `CanonicalKey`, `Provenance`, `Hash` — identity, origin, content digest |
| `Provenance` | The content-side view of where a definition's bytes came from: logical path, provider ID, mount order |
| `CategoryRegistry`, `CategoryMask` | The sorted case-insensitive category token registry and the membership bitsets built from it `[02 R-P0-03]` |
| `BuildMenuPage`, `DownloadMenuPlacement` | The authored and generated build pages |
| `AssetID`, `AssetSequence` | Typed presentation asset identities and frame-sequence metadata used by texture playback |

The optional `gamedata/survival_roster.tdf` compiles after unit weapons link,
into `Catalog.SurvivalRoster` (`*SurvivalRoster`, nil when absent). This is
user-authorized Nanolathe scenario content dated 2026-10-04, independent of
rules and available under Strict as well as Modern; its schema, admission and
runtime boundary are owned by [DESIGN_SURVIVAL §5.1](DESIGN_SURVIVAL.md#51-optional-authored-attacker-roster).
`SurvivalRosterEntry` contains a canonical `Unit` key and integer `Tier`;
`SurvivalRoster` contains the sorted `Units` slice and presentation-only
`AttackerSkin` logical GAF path. Loading rejects malformed schema and duplicate,
missing or ineligible units and requires a tier-1 pool that remains usable
with both optional travel domains disabled. It never alters side data, build
menus or unit definitions. Catalog clones copy the roster and its slice.

Absent roster content emits no additional catalog or simulation identity bytes,
keeping the existing baseline. Present roster unit/tier pairs join the existing
simulation catalog-family manifest, so online content agreement detects roster
differences without a wire-schema change. The skin path enters `Catalog.Hash`
but is excluded from simulation identity. Capture compilation reads the file
through the same snapshot filesystem as other definitions, retaining its
source bytes for immutable content reconstruction. Presentation alone resolves
the GAF; loading roster metadata does not decode or require skin pixels.

Community-authored FBI and weapon keys are also compiled into typed metadata in
every gameplay mode; this stage does not activate their behavior
([DESIGN_COMMUNITY_PATCH §5](DESIGN_COMMUNITY_PATCH.md#5-content-interface)).
`Rotations` becomes `FacingMask` bits in S/E/N/W index order with south always
set. `VeterancyThresholds` is a `[]uint32`: whitespace tokens must be complete
decimal unsigned parses, invalid tokens are dropped, a leading minus wraps in
the unsigned domain, and an absent, empty or all-invalid list becomes
`5 10 15 20 25`. `VeterancyAccuracyBuffRate` defaults to 12 and compiles any
authored value at or below zero to 0 (off). Transported explosion names link to
weapon definitions; an empty or unresolved name leaves a nil override, and an
unresolved non-empty name is cleared with a catalog warning. The preview keys
remain strings except `PreviewFaceOpponent`, which is an integer truth value.
Weapon `notoverwater`, `notoverland`, `nomapweaponalert` and `reloadbar` join
the four existing community target flags as stored-low-bit booleans: an
authored value of 2 is false. Authored presence is tracked separately from
the compiled value. No extension key emits canonical hash bytes when absent,
while an authored key does so even when it compiles to false, empty or a
default-equivalent value. These rules implement the independently recorded
[community patch contracts](../research/extensions/community-patch-engine.md#5-behavior-contracts).

Accessors: `Unit`, `Weapon`, `WeaponByName`, `WeaponByID`, `WeaponLink`,
`WeaponRecordsByID`, `Category`, `ResolveCategoryMask`, `SortedUnitKeys`, `UnitRecords`,
`UnitDefIndex`, `UnitDefByIndex`, `UnitIndexOf`, `SortedModels`, `ModelIndex`,
`ModelForUnit`, `DownloadPlacementsForPage`. Lifecycle: `Validate`, `Clone`,
`RestrictToCreatable`, `Finalized`.

Weapon name lookup scans an immutable slot-ordered view built during compilation
and index rebuilding. Public `WeaponRecordsByID` still returns its own slice;
cloning rebuilds the retained view against cloned definitions. Runtime lookups
therefore preserve first-slot precedence without allocating a sorted slice.

`Catalog.UnitRecords()` returns a copied slice of all retained FBI definitions
in 1-based ID order, including duplicate and empty names; sentinel zero is
implicit. `Units` and `SortedUnitKeys` expose the runtime name lookup and
its reachable unique keys. `UnitDefByIndex` and `UnitIndexOf` preserve each
record's identity; `UnitDefIndex` follows the retained order's lower-bound
lookup, selecting the first equal name when the final names remain sorted.
Compiled IDs stay fixed
until a battle-local restriction compacts and renumbers the clone. Map-only
fixture catalogs retain their existing sorted-key fallback.

Discovery preserves record slots through the retail compatibility gates and
compaction, then uses the retail partition/insertion sort [02 R-CAT-01 §§4–5].
`compileUnitDiscovery` fills only the first pass's fields. After sorting,
`compileUnitSecondary` reads the resource selected by stored `UnitName` and
uses the established selective overwrite contract. Missing secondary data
leaves `DiscoveryOnly` state, which prevents category and weapon linking from
initializing gameplay links while retaining its ID. Runtime names can change
without a second sort; `firstUnitNames` projects the retail lower-bound lookup rather than repairing
the final order. `DiscoveryProvenance` retains the admission source;
`Provenance` and untyped source text follow a successful secondary read,
except for discovery-only `ai_limit`. Empty resource identities remain valid
path inputs, selecting `objects3d/.3do` and `scripts/.cob`.
The host collects a warning for each unavailable secondary definition in
retained record order, naming the attempted resource and the original
discovery path/provider, with read failures retaining their cause.
Required use of a `DiscoveryOnly` record is refused where the unit is created;
optional use is diagnosed without inventing gameplay fields. These are host diagnostics
around the unchanged discovery contract `[02 R-CAT-01 §5]`.

All category, weapon, movement, model, script, page and downloadable passes
consume retained records. Download builder indices and restriction names
still resolve only to the first matching record. Clone and hash include every
record; stock unique-name catalogs preserve their prior IDs and hash stream.

Feature reads use the TDF parser's byte budget. A read failure returns the
winning logical path, provider and underlying cause before successor linking;
it cannot silently remove a definition and later masquerade as a missing
successor. Authored syntax and successor-miss policies remain unchanged.
Filesystem causes display their operation and reason without a host filename;
returned errors retain the original cause for programmatic inspection.

`CanonicalKey` is the one key rule: trim, fold to lower case. Every catalog
map, every cross-reference and every hash input goes through it, so a lookup
can never disagree with a sort order `[02 §5]`.

### 2.4 `internal/settings` — preferences that survive a restart

Retail keeps the front-end preferences in the registry, plus the per-player
unit limit in the profile file's `[Preferences]` section `[02 §3]` `[07 §10]`.
Nanolathe keeps the same value set, defaults except for the unit limit (§5),
and the same read-once/write-whole shape, and swaps both stores for one JSON file at
`$XDG_CONFIG_HOME/nanolathe/settings.json`.

`Settings` carries the last skirmish setup (`Skirmish` and its ten `Player`
slots: controller, side, colour, ally group, metal, energy), the campaign
difficulty, the `Messages` and `Display` blocks, and the interface flag word.
`Defaults()`, `Load`/`LoadFrom`, `Save`/`SaveTo`, `Path`, and the `Normalize`
methods are the whole surface.

Two shapes matter. First, a decode starts from `Defaults()` rather than from a
zero value, because several stored values are legitimately zero (LOS off,
mapping off, commander death off, ally group 0) and `Normalize` cannot tell an
absent field from a stored zero; starting from the defaults makes the
distinction for it. Second, only the preferences retail actually persists are
stored — the audio mixing and networking identity values retail keeps have no
owner here and are deliberately absent rather than written as invented
defaults [I9]. The display block and the visual option values are present
because the options screen's visuals page is their only writer
`[07 R-FE-01 §6]` `[07 R-FE-01 §11]`, with the registry loader's missing-value
defaults `[02 R-KEYS-01 §5]`.

### 2.5 Immutable definitions, mutable instances

A definition is compiled once and never changes: exported fields, no setters,
no runtime state. The simulation holds instances in its pools and points them
at definitions. Three consequences are load-bearing:

* `Catalog.Clone()` deep-copies for per-battle isolation, rewiring weapon and
  feature successor pointers into the cloned maps so a clone shares no mutable
  state with the original. A per-battle restriction is applied to a clone,
  never to a shared catalog.
* Identity is a hash over canonical bytes, taken in a fixed order and never by
  ranging a map [I1].
* Provenance travels with the definition, so a diagnostic about a bad value
  can name the file and the provider that supplied it without the simulation
  keeping the filesystem open.

## 3. Contracts

Two contract lists meet in this area, and they were numbered independently.
The overlay-and-formats list (§3.1–§3.3) is the one a bare `Cn` in a comment
under `vfs/` or `formats/` refers to; the catalog list (§3.4) is the one a
bare `Cn` under `internal/content` refers to. Numbers are stable: they are
what the code cites.

### 3.1 Overlay and archives (C1–C8)

**C1 — provider precedence.** Highest first: loose host files, `rev<name>.GP3`,
`*.CCX`, `*.UFO`, local `*.HPI` `[02 §2]`. `DefaultRetailMountPlan` encodes
exactly this as tier numbers; the CD-ROM tier is not scanned (§5). The single
best smoke test is that `gamedata/sidedata.tdf`, `units/armcom.fbi` and
`ai/default.txt` resolve to the patch archive on the reference install, the
patch correctly beating the base archives.

**C2 — every local HPI mounts.** Retail's ten-archive budget resets per
invocation; it is not a global limit. The converged retail state is every valid
local archive mounted (SC1). More than ten local HPI archives is ordinary
content and produces no mount note. Startup reports successful provider counts
as loading statistics; rejected candidates and duplicate paths are excluded.

**C3 — mount dedup.** A provider is keyed by its canonicalized absolute path,
compared case-insensitively; an equal path suppresses the second mount and
records a note `[02 §2]`. The suppression applies at both append points —
directories and archives — which also makes a second pass over the same plan a
no-op. Failed mount attempts do not enter the dedup set, so a corrected
candidate can be explicitly retried.

**C4 — the patch tier's extensions.** The tier is `rev<name>.GP3` in retail;
the mount also accepts `.gp4`, `.gpf` and `.swx` at that tier because installs
in the wild carry them. The extension stays visible in
`ManifestRecord.ProviderID`, so an unexpected winner is nameable.

**C5 — container gate.** The header is `"HAPI"` plus version `0x00010000`, and
the trailing window must name `Cavedog Entertainment` with `Copyright`
present. The four edition bytes between them are not compared, and the year
census is an observation, not a gate `[02 §2]`. A save bank (`ArchiveOptions.
AllowBank`) is the one other accepted version word; that container belongs to
DESIGN_SESSIONS_AI_SAVE.

Automatic discovery continues after `ErrRejectedArchive` header/footer gate
failures and candidate open failures, recording portable provider diagnostics
in `FS.Notes()`. Direct `MountArchive` retains its error. Directory and payload
failures remain fatal; they are not reclassified as harmless container rejection.

Map catalog discovery similarly skips only `ErrMissingOTAHeader`, retaining a
`Catalog.Warnings` diagnostic before reading the rejected candidate's terrain
`[02 R-MAP-01 §2]` `[02 R-MAP-01 §9]`. The parser's existing 16 MiB host limit
governs OTA reads. Read failures, syntax errors and required TNT failures still
abort compilation. Accepted campaign maps remain in the catalog; the browser
owns network-schema filtering. No rejected map receives fabricated metadata.

**C6 — directory cipher.** The key byte is the low byte of the header key
word; the derived byte is `(k>>6) | (k<<2)`; from offset `0x14` onward each
byte is recovered as position XOR key XOR complement of the stored byte
`[02 §2]` `[fmt hpi]`. A stored key word of zero means the blob is plain.

**C7 — directory entries.** Entries are 9 bytes and are scanned so that the
last duplicate wins; names split on backslash only, with no `.` or `..`
handling `[02 §2]` `[fmt hpi]`. The overlay above accepts both slash styles
for host ergonomics (§5), but archive-internal indexing keeps retail's rule. Component selection applies to
entire duplicate directories: a replaced subtree contributes no lookup or
wildcard result. The raw audit index still retains its authored entries.

**C8 — compressed records.** A compressed record is a `u32` chunk-size table
followed by that many chunks, each with the 19-byte `SQSH` header, and every
chunk but the last decodes to exactly 65,536 bytes `[02 §2]` `[fmt hpi]`. That
last property is what makes `ReadFileRange` exact: a chunk's decompressed
offset is its index times the chunk size, so the chunks before a requested
range are stepped over with arithmetic instead of being read and decoded. A
header probe on a multi-megabyte record costs one chunk.

### 3.2 The authored-text grammar (C9–C12)

**C9 — comment blanking preserves offsets.** Line and closed block comments
are overwritten with ASCII spaces. An unterminated block retains its final
body character, which the grammar still consumes `[02 §4]`. Source length and
byte offsets remain unchanged. As a host diagnostic policy, block-comment
line feeds are preserved so reported line numbers stay meaningful; retail
blanks those line feeds as well.

**C10 — duplicate keys.** Keys are compared case-insensitively and the
resolved vector is sorted. An identical duplicate replaces (last wins); case
variants each survive as their own entry and the accessor returns the lower
bound of the run `[02 §4]` `[02 R-CAT-01 §3]`. Section and key names are
trimmed the way the loader trims them `[02 R-CAT-01 §3]`.

**C11 — the five diagnostics.** The parse diagnostics are reproduced verbatim
under the verbatim title, with retail's detail line (§4). A failed parse
yields a valid but empty tree, never a process exit; the caller decides
whether the failure is fatal for its family `[02 §4]` `[02 R-MALF-01 §4]`.

**C12 — typed accessors.** Each accessor locates its key the same way and
applies exactly one conversion. The integer accessor returns the caller's
default verbatim when the key is absent, so an authored zero is
indistinguishable from a missing key. The fixed-point accessor parses an
authored decimal as value × 65536 truncated, and stores its **default**
verbatim — a default of `65536` means 1.0, already in 16.16 `[02 §4]`.

### 3.3 Provenance and identity (C13, C14)

#### C13 — a diagnostic names a provider, never a host path

Every read carries `Provenance`, and every diagnostic that names where content
came from names the *provider* — an archive's file name, or a loose file's
path relative to its mount root — through `Provenance.ProviderID()`. An
absolute host path never reaches a manifest, a manifest hash, a definition
header or an error message. Two consequences: `Manifest()` and
`ManifestHash()` are byte-identical across runs, machines and filesystems
given the same set of archives, so content identity is a property of the
content; and a diagnostic is reproducible and quotable without leaking where a
particular user installed the game. Code cites this contract as
`[PLAN 01 C13]`.

**C14 — the deduplicated view.** `Manifest()` is the identity view: one record
per logical path, sorted, with the winner and the shadowed providers named.
`Entries()` returns one record **per mount** and `EntryInfo.Name` is a base
name, not a logical path — code that groups by `Name`, or that treats
`Entries()` as the unique file set, silently produces nonsense (SC4). Hashing
the winning bytes is opt-in through `ManifestOptions`, because hashing a full
install reads about a gigabyte.

### 3.4 Catalog contracts (C1–C15)

**C1 — two stages.** Discover and parse every family into typed records, then
link. A unit's weapon slots resolve after weapon compilation. Discovery order
still determines same-ID replacement and the point where a missing `UNITINFO`
ends unit parsing `[02 R-CONTENT-02]` `[02 R-CAT-01 §4]`.

The VFS winner is retained throughout discovery (SC24): loose FBI winners are
parsed before the archive gate drops them; loose weapon winners are skipped
before parsing. A shadowed archive is never substituted. Unit files require
`UNITINFO`; there is no first-section fallback. An absent `UNITINFO` ends the
stage, leaving later enumerated files unparsed `[02 R-CAT-01 §4]`.

**C2 — weapon identity.** The `ID` key is read **first**, as an integer with
default −1, and selects the record; the section name becomes the catalog name
and `name` is a separate display string. A later section with the same ID
replaces the ordinary parser-owned fields — including fields whose keys the
later section omits — and its section name becomes the surviving catalog name.
The existing damage-override table is the documented exception: a same-ID
parse contributes to that table. The compiler retains both the per-spelling
values and their lookup order, so a later case variant precedes earlier
fold-equal entries; cloning copies that order alongside the map
`[06 R-DMG-01 §1]`. The superseded name then matches no record `[02 R-CONTENT-02]`. Sections without
an ID share one scratch slot the runtime name scan never reaches, so they are
inert. Duplicates are retained as `WeaponDuplicate` diagnostics in discovery
order, winner last.

**C3 — weapon conversions.** Velocity × 65536/30, acceleration × 65536/900,
durations × 30, turn rate × 1/30, and the minimum barrel angle's −11.25°
default in radians. Each conversion truncates after its multiply and is never
composed in a different order; an authored duration below 1/30 second becomes
0 ticks `[02 §5]` `[02 R-KEYS-01 §6]`.

**C4 — the damage table.** A weapon may carry a nested `DAMAGE` section. Its
`default` key is read with the integer accessor, default 0, and becomes the
fallback damage; **every other key in the section is enumerated**, its name
interned and its integer value stored in a per-weapon sorted map. A weapon
with no such section has fallback damage zero `[02 §5]`. The names are stored
as strings and nothing more: the runtime lookup is a case-insensitive search
against the target definition's exact unit name, not a category lookup
`[06 §9.2]`, and DESIGN_WEAPONS_PROJECTILES owns it.

**C5 — compiled weapon fields and their consumers.** `range` defaults to 32767.
`accuracy` feeds the turret spread; ballistic creation consumes those angles,
while ordinary creation solves again from the aim point. `tolerance` and
`pitchtolerance` feed the angular-drift gate. Combat owns these consumers
`[06 R-WPN-03 §1]` `[06 R-WPN-05 §5]`.

**C6 — movement classes.** Discovery probes exact `CLASS0` through `CLASS31`
in numeric order, skips gaps, and uses the TDF accessor's first matching
section. The catalog preserves the first numeric class for each authored name,
matching FBI resolution's first case-insensitive match
`[02 "Movement class record"]` `[02 §4]`. Every class record starts from the
startup template — 255 on `MaxSlope`, `BadSlope`, `MaxWaterSlope` and
`BadWaterSlope`, 10000 and −10000 on the depth limits — so an omitted key
parses to the template value. The eight keys are read in order with their
chained defaults (`badslope` is half the `maxslope` just read; `badwaterslope`
half the `maxwaterslope` just read), and the three min-clamps then run
**unconditionally**, in order `[04 §6.1 R-DOC04-A]` `[02 R-CONTENT-01]`. With
the template in place the first clamp is the identity for a class that omits
the water fields, which is why the earlier gated-clamp divergence was wrong
(SC5).

**C7 — names and translation.** A unit's display name is language-prefixed
with fallback: the configured language's key, then the bare key `[02 §3]`. A
missing `gamedata/translate.tdf` yields a byte-exact identity mapping and is
not fatal. Translation values retain the first 254 bytes before either lookup
uses them [02 "Translation table"]. Oversized source-key residue remains an
explicit research gap; it does not justify truncating normal keys.

**C8 — sides.** `SIDE0..N` are read up to the first gap. All thirty interface
anchors are mandatory and are stored **verbatim** as `x1,y1,x2,y2` corners,
not normalized, so a rectangle with `x2 < x1` survives to the consumer that
has to deal with it. Side name, prefix, commander and font values retain their
loader byte limits `[02 §6]`. Failed loads for present font keys are fatal.
The existing host rejection of absent or empty font keys is retained while
retail's absent-key lifetime remains unresolved; it is not evidence that the
retail loader rejects absence.

**C9 — cross-reference failure policy.** A feature successor that resolves to
nothing is fatal with the verbatim message (§4). The other misses have their
own documented recoveries `[02 R-MALF-01 §2]` `[02 R-MALF-01 §5]`: a weapon
miss links weapon record 0, the inactive sentinel, and consumers test for
inactivity rather than for a nil pointer; a corpse miss is the no-corpse
sentinel and leaves no wreck; a movement-class miss takes the per-unit scratch
record, which is compiled through the same ordered reads and unconditional
clamps as a pooled class so the two cannot drift; a script miss is a null
program that crashes retail at first creation `[04 R-COB-04 §8]`. Catalog
linking retains that definition with a warning and the attempted logical path;
an existing unreadable or malformed file also retains its winning provenance.
A required missing, empty or malformed program is refused by unit creation and
restore, before allocation — the only admission gate there is (§3.5). Valid programs
remain immutable catalog assets. This user-authorized host refusal boundary
keeps an unrelated broken unit from preventing use of the whole install; it
never substitutes an empty VM. A model miss is fatal, reported
against the `objects3d\<objectname>.3DO` path.

**Feature section names that force a flag.** `nodrawundergray` is not only an
authored key. After the flag is stored, a section whose name matches
`DragonsTeeth`, `DragonsTeeth_Core`, `Fortification` or `Fortification_Core`
case-insensitively has the bit ORed on whatever it authored
`[02 §5 "Four section names force nodrawundergray"]` `[05 R-FEAT-01 §1]`. No
stock section authors the key, so the name is the only producer of the flag on
those records, and the forced bit enters the definition hash exactly as an
authored one would. The consumer is the renderer's feature draw gate: a flagged
definition draws only for the local player's placer nibble or when one of the
two footprint corners is currently visible, so a map-placed wall (placer 10) is
hidden outside current LOS while a player-built wall's corpse keeps drawing for
its owner `[03 §5.1.5]`.

**C10 — the downloadable enforcement.** Only the **first item's product name
of each `download/*.tdf` menu record** participates: a definition whose
`unitname` matches one of those names case-insensitively and whose
`downloadable` bit is clear has the bit forced on and produces the verbatim
warning once (§4). No `CANBUILD` build-menu button name participates — build
menus are not walked by this pass. The warning is collected in
`Catalog.Warnings` and the caller owns display `[02 §5]`
"downloadable enforcement", `[02 R-CAT-01 §8]` step 3. On the stock corpus
every download first product already authors `downloadable=1`, so the pass
forces nothing and warns never.

**C11 — sound categories.** A category is 24 rows indexed by slot, with slot 0
an unused sentinel and slots 1–23 the named events. Variants gather as `K`,
`K1`, `K2`, … and a `<key>text` key supplies each caption; numbering is
contiguous from 1 and a present-but-empty value still counts
`[02 R-SND-01 §1]`. The per-slot priority and cooldown are static and global
across categories; they are compiled in here from `[03 §8.3]` and consumed by
the audio queue. Aliases from `gamedata/allsound.tdf` register in file order,
capped at 255, with 32-byte names `[02 R-CAT-01 §6]`.

Weapon sound admission is retained separately as
`Catalog.WeaponSoundPaths`: every nonempty start, hit and water path from each
accepted weapon section, in discovery/section/field order, including sections
later overwritten by ID and ID-less sections. The compiler preserves the
existing SC3 discovery policy. `CompileWeaponsWithDuplicates` keeps its public
signature; a private richer result supplies this immutable presentation history
to catalog compilation. `Catalog.Clone` copies its slice. Like the weapon
sound strings, this presentation-only history adds no catalog hash bytes.
Audio binds this history after named `AliasOrder` entries, before any weapon
playback; it must not reconstruct admission from the surviving weapon map
`[03 §8.3]`. Missing/empty sound values add no registration.

The categories are also retained in `gamedata/sound.tdf` section order as
`Catalog.SoundCategoryOrder`, because a unit's `soundcategory` is an **ordinal**
whenever its text names no category: an absent key is index 0, and a present
value that matches no category name goes through the ordinary C-runtime decimal
conversion and the result indexes that order — non-numeric text such as `NONE`
or `CORE_KBOT` converts to 0 and selects the first authored section (`ARM_KBOT`
in the reference install). There is no placeholder record and a miss is never
silence; eleven stock definitions take this path
`[02 §5 "Cross-reference failure policy"]` `[02 R-CAT-01 §5]`.
`Catalog.ResolveSoundCategory` is the one implementation, and the session's
audio resolver is its only caller. It reads at most 99 authored bytes and scans
`SoundCategoryOrder` for the first matching retained `Name` (at most 63 bytes),
using the established ASCII comparison. The name map is not this lookup's
source: duplicate and shortened names can differ from its keys. The chosen or
parsed ordinal narrows to unsigned 16 bits before indexing. Retail does not
check that retained ordinal against the category count; the portable resolver
returns no category for an invalid retained ordinal until its observable
outcome is established. Like `AliasOrder`, the order is a presentation-
side sequencing of definitions the hash already covers by name, so it adds no
bytes to `Catalog.Hash` (C12).

**C12 — catalog identity.** `Catalog.Hash` is a digest over canonical
definition bytes including applied defaults and the battle tables. Every map
it walks is walked in sorted canonical-key order with a total tie-break, so
neither provider order nor Go's map randomization can move it, and two
compiles of the same install agree [I1].

**C13 — model identity.** Models are referenced by name only. The distinct
model names are sorted case-insensitively and indexed before any per-unit
pointer is cached, which is what makes piece identity independent of provider
order `[03 §2.4]`. Geometry loading belongs to `internal/model`.

**C14 — inert keys are retained.** Keys the compilers parse but nothing
consumes (`noautofire`, `ovradjust`, `steeringmode`, `ai_limit`, …)
are kept in the definition's `Unknown` map so a later consumer can be wired
without re-parsing, and they affect no behaviour and no identity `[02 §5]`
`[02 R-KEYS-01 §1]` `[02 R-KEYS-01 §2]`.

**C15 — battle tables.** `gamedata/los.tdf` and `gamedata/meteor.tdf` compile
into immutable `LOSTables` and `MeteorDefaults` that retain source precision.
Visibility and combat consume the typed values and never reopen or reparse
those files [I8].

### 3.5 Unit limits and restriction

**Unit limits.** There is no per-definition unit-limit key in an FBI, and one
must not be invented. The definition parser writes −1 (unlimited) into every
definition's limit field and sets its creatable bit; the only other writer is
the multiplayer restriction tree, which a skirmish or campaign battle never
runs `[05 R-SHARE-01 §9]`; the opener's per-player unit limit is the
preferences value `[02 R-CONTENT-03]`. The allocator's limit step is therefore always
passed in single player, and the only bound is the per-player slice size
`[05 R-SHARE-01 §7]`. The computer player's own gate is its profile's per-type
limit table, never the definition field `[05 R-SHARE-01 §10]`. `LimitEnabled`
distinguishes the parser's written −1 from a hand-built fixture's Go zero,
because a written 0 means the definition may not be created at all.

**Restriction.** `RestrictToCreatable` is the campaign restriction: retail
expresses it as a per-definition creatable bit, clears the bit on every record
from index 1 up, sets it again for the first record matching each listed name
case-insensitively, and then compacts every bit-clear record out of the table
and renumbers what is left `[08 R-ENTRY-01 §2]` `[05 R-SHARE-01 §8]`. Because
a compiled table then carries the bit on every record it holds, the bit is not
the mechanism — the removal is. The method performs that compaction, restamps
the category registry's unit indices, and re-digests the catalog. It runs on a
clone, once per battle.

**Preflight.** There is none, and there never was one in retail. A separate
pass that walks a battle's whole content bundle ahead of the session — map,
side, commander, the opening build chain, their models, scripts, sounds and
art — once existed here and was removed: nothing shipped called it, and a
second reading of admission alongside the compiler is exactly the duplicate
this document warns about elsewhere.

Admission failures are refused in two places instead, both on the live path.
The **catalog compile** (§3.2) is the first: a malformed or unreadable
secondary resource leaves the record discovery-only with no gameplay fields
and publishes a `Warnings` line naming the logical path and the providers
searched; an unreadable COB leaves the definition with no program and warns
the same way; a required model that will not parse fails the compile outright.
**Unit creation** is the second: a definition with no program, or one whose
program names a piece the 3DO hierarchy does not have `[04 §4.1]` `[fmt cob]`,
or which lacks a required entry point (`Create`, the primary weapon's
query/aim/fire family for an armed unit, the nanolathe queries for a builder),
is refused where the unit is bound, per §3.4 C9. The refusal therefore names
one definition at the moment it is used, rather than a whole bundle before the
battle; that is the contract callers may rely on.

### 3.6 Not implemented

* **The CD-ROM archive tier** `[02 §2]`. Not scanned. A CD install path is
  supplied as an explicit root overlay instead.
* **Intra-tier enumeration order** `[02 §2]`. Retail inherits the host's
  directory order, which the research itself calls non-portable; the mount
  sorts lexically inside a tier (§5).
* **The OVR content-checksum replacement** `[02 §6]`. The account names and
  the four-accumulator checksum shape are recorded; nothing consumes the
  replacement, because its consumer is the lobby content-identity exchange
  `[08 R-OOS-01 §2]`, which is out of scope. `.OVR` is not a mounted provider
  extension in the installed corpus, so the path is stock-inert.

## 4. Diagnostics

Retail text is reproduced verbatim where the spec quotes it, character for
character, because a user comparing against retail is comparing strings.

| Text | Raised when | Source |
|---|---|---|
| `Parse error in .TDF File!` | the title of every authored-text parse failure, with the detail line ` - <name> = '<value>' from file <path>` | `[02 §4]` `[02 R-MALF-01 §4]` |
| `Data field - '=' not found` | an assignment with no `=` | `[02 §4]` |
| `Data field - ';' not found` | an assignment with no terminator | `[02 §4]` |
| `Sub-record - closing ']' not found` | an unterminated section header | `[02 §4]` |
| `Sub-record - opening '{' not found` | a section header with no body | `[02 §4]` |
| `End of file - nextblock not zero` | an unclosed section at end of file | `[02 §4]` |
| `Record "%s" missing from feature files` | a feature's dead, reclaimed or burnt successor names nothing | `[02 §5]` |
| `Hey!  Somebody forgot to set downloadable=1 for %s` | a download record's first product without the flag (two spaces after `Hey!`) | `[02 §5]`, `[02 R-CAT-01 §8]` |
| `Can't load GAMEDATA.TDF` | raised by a missing `SIDEDATA.TDF`; the message text is simply misnamed and no file of that name is ever opened | `[02 R-MALF-01 §5]`, SC2 |

Errors Nanolathe raises on its own account follow one shape:

```
nanolathe: <what failed>: logical path <path>, providers searched [<a>, <b>], expected <product>
```

`requiredContentError` and `unitScriptMissingError` in `internal/content` build
it; the provider list comes from `FS.Sources` when the overlay offers it and
from a single `Stat` otherwise, and each entry is a `ProviderID` — never a
host path (C13). Mount-time observations that do not stop the mount — a
suppressed duplicate mount and an archive discovery
rejected (C5) — are collected on `FS.Notes()` for the caller to surface.
Nothing in this area logs from inside a tick; the compile happens before the
session exists.

The command surfaces mount notes once after opening content, on standard
error, which the source installer's launcher appends to its run log
(`tools/installer/README.md`). Each note is written as
`nanolathe: content mount: <note>`; then one line in the shape above for each
map file the windowed skirmish map census could not load, naming the archive
that holds it; then the map count with the providers that supplied the listed
maps, as `nanolathe: maps: 96 skirmish maps (btmaps.ccx 6, ccmaps.ccx 53,
totala2.hpi 37); skipped=0`. The report never changes which maps are listed.
It exists because a rejected archive and an unreadable one both leave the list short by
that archive's maps with no other sign, and they need different remedies
(issue #50). The desktop command's `--check-install`, captures and `--headless`
entry also surface mount notes. The separate displayless runner retains its
own report interface.

**Startup report (Nanolathe host policy).** A start writes a UTC timestamp,
OS/architecture, logical CPU count, Go worker budget and compiler version before
opening content, so these survive a load failure. Build context names the
engine profile, VCS revision and modified flag when available, and Ebitengine
version. Source installers omit VCS metadata; their adjacent `release.txt`
supplies the source revision, explicitly labelled as release-manifest metadata.
Missing metadata is reported as unavailable/unknown, never inferred from the
working directory.

After content opens, report its profile/mod, mounted archive and loose-root
counts, indexed file-entry count (including shadowed entries), elapsed load
time, and providers in precedence order with their file counts. Archive base
names and loose-root mount ordinals keep host paths out of this report (C13).
This is index metadata, not a checksum of every asset, and does not read all
payloads. The windowed entry then reports the map census, effective gameplay,
renderer, FPS cap, fullscreen and unit limit, its loading duration and Go heap
allocation. On the first draw, report the actual graphics backend, renderer,
output/logical sizes, fullscreen/VSync and configured audio output rate. The
audio rate does not assert that asynchronous device bring-up has finished.

All startup diagnostics go to standard error. `--list-installs` keeps its
line-oriented output and no startup report; help also stays quiet. JSON reports
and film streams retain ownership of standard output. Checks lock failure
context, effective settings, metadata fallback, portable provider names,
rejection/skip causes, and mounting more than ten archives without a warning.
When saved-mod fallback or save loading replaces the content set, the report
names the replacement when it becomes active, including a startup save whose
mod switch is deferred to the first window step. A set already reported does
not repeat its providers. Unit limits reflect the feature-resolved menu
selection or the active battle's limit, including Strict restore behavior.

## 5. Divergences

**Downloaded community maps** (user-authorized 2026-10-05) live in a separate
map library. Ordinary desktop mounts put its installed map/feature roots
below the base install and the active mod, so existing logical paths keep
their winners. The roots are marked supplementary (`vfs.GameRoot.Supplement`,
carried on each entry's provenance), which changes no lookup: the feature
compiler uses the mark to let base and mod features win by name. The map catalogue and installation boundary are owned by
[DESIGN_MODS_MUTATORS §5.6](DESIGN_MODS_MUTATORS.md#56-community-map-catalogue).
Captures, benchmarks and displayless runs retain explicit-root control.
Downloaded maps never stop a start. The mount-time audit ignores file-manager
clutter inside a package (`.DS_Store`, `Thumbs.db`, `desktop.ini`, AppleDouble
`._*` files and `__MACOSX/` folders), which never counts as a map; installing a
hash-pinned archive stays strict. A package that still fails its identity or
content audit, or whose features no longer compile with the current base and
mod stack, is left unmounted with a startup notice naming
the reason and its directory, while the base game and the other packages
mount; its map stays removable from the catalogue.

**Official add-ons** (user-authorized 2026-10-16 and 2026-10-18) are
Cavedog's bonus archives and community fixes kept in their own library
([DESIGN_MODS_MUTATORS §5.7](DESIGN_MODS_MUTATORS.md#57-official-add-ons)).
An enabled content add-on's archives join the base install's `*.UFO` tier
(C1), ordered among the folder's own `*.UFO` files as if they were in it, so
the patch and `*.CCX` archives still win over them and they still win over
the local `*.HPI` archives `[02 §2]`; an archive of the same name in the
folder is replaced, as copying the add-on's in would. A fix add-on's
patch-tier archive joins the patch tier instead and replaces the folder's
patch archive, and a faction add-on's archives mount one tier above the
patch, after any fix (a Nanolathe layer order: content, fix, faction). The
selected mod mounts above
them and the map library below the base install, as before. Their provider
IDs are their file names, as a folder copy's are, so the mount's manifest is
the one the archives in the folder would give, while the provenance's source
path still names the library copy. As with downloaded maps, displayless
runs, captures, benchmarks and tests discover no add-on implicitly; they
mount one only when `--addon` names it.

Each is a place where the code deliberately departs from the written contract,
with the reason and the resolution. None is a compatibility flag: there is one
behaviour.

* **Configured skirmish unit limit (user-requested policy).** Default 1000
  per player instead of retail's 250, configurable from the Nanolathe
  screen's Unit limit card, top-level JSON `unitLimit` or `--unit-limit`. The
  card names its scope: skirmish, Survival and the online rooms the player
  hosts, never a campaign mission. Both desktop entry (including
  direct `--map`, captures and `--headless`) and the displayless command accept
  the override. Precedence is explicit CLI, saved setting, a feature table's
  `UnitLimit` (outside Strict 3.1; DESIGN_COMMUNITY_PATCH §4.1), default. The
  file records only a limit the player wrote: an absent key is no choice, the
  default is never written for the player, and settings writes return the
  file's own value, so neither a CLI limit nor a restored save's limit is
  ever saved. Earlier builds wrote the live configured word back (usually the
  default, sometimes a CLI or restored limit); such a file keeps that value as
  a choice (no backward compatibility is kept for it). A player's own
  `gameplayFeatures.unitLimit` beats the saved `unitLimit`, and a
  `--gameplay-feature unitLimit=` beats both but not `--unit-limit`
  (DESIGN_COMMUNITY_PATCH §3.2). Settings clamp to 20..3276; CLI values
  outside that range are rejected. Ten player slices at 3276 fit positive
  signed 16-bit occupancy identities (movement's `occupancyWord` rejects
  larger IDs). This replaces only
  the configured default/range in `[08 R-SKIR-01 §6]`; campaign OTA `maxunits`
  retains its own source; Modern save-limit selection is documented in
  DESIGN_SESSIONS_AI_SAVE "Modern save unit limits". The simulation
  benchmark keeps its explicit default of 400 for workload comparability.
* **SC1 — resolved archive-budget interpretation** `[02 §2]`. The budget is
  per-invocation and repeated invocations converge to every valid local archive
  mounted. Mounting all local archives in one pass reproduces that state;
  startup reports provider statistics without a cap warning.
* **SC2 — `GAMEDATA.TDF` does not exist.** No file of that name exists in any
  mounted provider; the hard requirement is the `gamedata/` **directory**.
  `Validate` treats a missing `gamedata/`, `MOVEINFO.TDF` or `SIDEDATA.TDF` as
  fatal, `translate.tdf` as optional, and never requires `GAMEDATA.TDF`.
* **SC3 — intra-tier ordering.** Retail resolves same-tier archives in host
  enumeration order, which is not reproducible; the mount sorts lexically
  inside a tier and records every shadowed provider, so a differing winner can
  be named. Measured blast radius on the reference install: 323 logical paths
  are multiply provided within one tier and exactly two differ in size, one of
  which is not game content.
* **SC4 — `EntryInfo.Name` is a base name.** Not a spec conflict but the same
  class of trap: `Entries()` is per-mount and undeduplicated, and grouping by
  `Name` produces nonsense. `Manifest()` is the deduplicated view (C14).
* **SC7 — sound variants without the bare key.** The spec says an absent bare
  event key contributes no variants; stock data authors `select1`, `ok1`,
  `cant1` and `arrived1` with no bare form anywhere, and following the letter
  would mute those voices on a working install. The loader reads the bare key,
  discards the result and gathers the numbered keys unconditionally — which
  the executable itself does, so this is retail rather than a divergence.

**Unit admission (Nanolathe policy).** Retail runs three drop gates over
every discovered `units\*.FBI` record: a `Version` gate (a version newer than
the executable's 3.1 is rejected, and the surviving pass raises the retail
`Error` box telling the player to download the latest version), a `Copyright`
gate (the line must equal the authored template byte for byte once the four
year characters are normalized, dropping silently), and the loose-file gate
`[02 R-MALF-01 §5]` `[02 R-CAT-01 §4]`.
**Nanolathe implements only the third.** A unit definition is admitted whatever
its `Version` number and `Copyright` string say; the incompatibility report has
no producer and is retired with the gate. This is a deliberate, user-authorized
content-admission departure (2026-09-17), not a parity defect, and it is not a
gameplay-mode toggle: the catalog is compiled before any session exists and is
shared across modes, so a mode-selected gate would mean two catalogs. Reason:
every surveyed community mod already spells the expected copyright line and an
in-range version precisely so the retail gate passes, so the gate rejects
nothing hostile and blocks only honest content that forgot the incantation.

*Boundaries.* The loose-file gate is unchanged: unit content must come from a
mounted archive, so a loose FBI winner is still parsed and then dropped, and no
shadowed archive entry is substituted (C1, SC24). Discovery order, the
end-swap discovery compaction, the compiler's stable sort and the assignment of
definition IDs from 1 are untouched, so a retail-only install — which passed
both dropped gates anyway — keeps its record order, its definition IDs and its
catalog hash. `Version` and `Copyright` stay known FBI keys, so they are not
reported as unknown authored keys. Retail research keeps describing all three
gates as retail behaviour; it is not wrong, it is simply not implemented here.

*Verification.* `internal/content` locks admission of a definition carrying a
foreign copyright line and `Version=9.9`, absence of the incompatibility
diagnostic, the retained loose-file drop, and the unchanged record order and
definition IDs of a retail-shaped fixture set; the retail-tier catalog-hash
test covers the installed corpus.

**Content profiles (Nanolathe policy).** Retail reads its authored families
from fixed directory names — `units`, `weapons`, `gamedata`, `guis`,
`unitpics`, `download`, `ai` — and sizes its definition tables and read caps
for its own content. A content set built for a patched executable moves its
trees so the retail executable ignores them: TA: Escalation ships `unitsE
weaponE gamedatE guiE unitpicE downloadsE aE`, ProTA `weaponP gamedatP guiP
unitpicsP downloadP`, TA Zero `ZUnits ZWeapon ZGameDat ZGui ZUnitPic
ZBuildMenu ZI`. The replaced retail tree is not read at all. The evidence is
those content sets' own archives, readmes and `.ini` files; no patched
executable was examined.
**Nanolathe answers with a content profile**: a load-time description of a
mounted content set carrying a directory table, the limits its content needs
and its front-end art. The engine carries exactly one, the base game's
(`profiles.Retail`: an empty table and the retail limits,
`content.RetailLimits`). A mod's profile is the `content` section of its own
`nanolathe-mod.json` ([DESIGN_MODS_MUTATORS §4.2](DESIGN_MODS_MUTATORS.md#42-mod-metadata-and-config)),
read by `profiles.Parse`; the built-in `escalation`, `prota`, `zero` and
`mayhem` profiles were removed on 2026-09-29 and live on as the hosted mods'
configs in the repository's `modconfigs/`. Nothing detects a layout: a mod
applies its own config, `--mod-config <path>` names one for a manual root
stack or a displayless run (and may stand in for a mod's own), and content
without a config mounts under the base game's profile with a notice that it
may not load correctly. A config's `detect` list selects nothing either: the
mod install check refuses a package whose mounted content lacks a directory
it names, and a mount that lacks one records a note and continues. Directory
prefixes and suffixes are not evidence of which families a tree contains,
which is why the table is authored rather than inferred. Mayhem keeps `units`
and `gamedata` but ships `weaponM`, `guiM`, `unitpicM` and `downloadsM`, and
its config maps exactly those four. The profile's table becomes a
`vfs.Layout`, a read view over the mounted overlay that rewrites the first path segment on the way down and reverses it on
the way back, so the compiler keeps asking for `units/` and provenance, the
catalog hash inputs and every diagnostic stay retail-named. An empty table
returns the overlay unchanged.

A content profile is not a gameplay rule set. It is chosen before a session
exists, it never reaches a tick, and it is orthogonal to Modern and Strict 3.1
[I11]; a mod config keeps its gameplay declarations in a separate `rules`
section that never passes through `internal/content/profiles`. The settings
key `contentProfile` is the saved form of `--mod-config` and applies only
when no mod is selected; the precedence is the explicit flag, then the selected
mod's own config, then the saved path, then the base game's profile. A
saved value naming a removed built-in profile is ignored with the notice, and
mounting never writes the preference. No named-mod check selects simulation
behavior.
The displayless report, the simulation benchmark report, the windowed battle benchmark's scene metadata and the inventory probe
carry the mounted profile's name as `content_profile`: the config's id, or
`retail`.

*Mod range-guide defaults (Nanolathe UI policy).* A config's content section
may also include:

```json
"presentation": {
  "show_ranges": false,
  "placement_weapon_ranges": true
}
```

Omitting these fields gives the values above. `show_ranges` seeds the existing
`+showranges` toggle; Modern's saved `presentation.showRanges` choice takes
precedence once set, while Classic keeps the process-only toggle.
`placement_weapon_ranges` controls the Modern renderer's
automatic weapon guide during building placement. It does not disable explicit
Shift + `+showranges` guides. These fields reach presentation only, never a tick
or the catalog hash. See DESIGN_GPU_RENDERER §20 for the display contract.

*Build page lock (Nanolathe UI policy).* The same block may carry
`"build_menu_page_size": 12`, a positive number of products on each Modern
expanded-sidebar build page; omitted or zero keeps auto-flow and a negative
value refuses the config. The player's settings value takes precedence; no
hosted mod's config sets it. DESIGN_INTERFACE_HUD_INPUT §3.3 "Build page lock" owns the layout contract
and precedence.

*TA Zero presentation resources.* TA Zero's config additionally maps
`music` to the Base package's `tamus` directory. The existing audio enumerator
keeps physical tracks 2–17 and excludes the bonus intro, with logical paths
still under `music`. Its optional `presentation` fields
`main_menu_background`, `single_player_background`, `loading_background`
and `team_logos` select `bitmaps/FrontendZ.pcx`, `bitmaps/SingleZbg.pcx`,
`bitmaps/LoadGameZbg.pcx` and `textures/LogoZ.gaf`. Empty fields retain the
retail paths. These are resource selections at composition, not gameplay
or new VFS alias rules; the directory layout's first-segment contract is
unchanged. Frontend, battle HUD, model registry, standalone captures and
films receive the same selected team bank. Original LOGOS is excluded from
the primary texture index when another bank replaces it, so an old duplicate
cannot override the replacement. Other texture banks keep their existing
primary-before-logo precedence and ten-frame animations remain animations.
Evidence is the Alpha 5 authored archive and Base soundtrack readme
([TA Zero engine](../research/extensions/ta-zero-engine.md#authored-package-factions-and-single-player-coverage));
setup and compatibility boundaries are in [TA_ZERO_SUPPORT](TA_ZERO_SUPPORT.md).

*Main-menu version text.* The optional `presentation.main_menu_version`
replaces the `v3.1` literal the main menu writes into its `DebugString`
label, for a package whose engine replaces that literal. Empty keeps `v3.1`.
ProTA's config names `4.8`, the version string ProTA 4.8's patch list
configures
([ProTA engine package](../research/extensions/prota-engine.md#main-menu-version-label));
the front-end contract is DESIGN_INTERFACE_HUD_INPUT C16.

*Boundaries.* The layout rewrites the **first** segment only, matched
case-insensitively like every other lookup (C7); a later segment of the same
name is untouched. It is a read view: mounting, provider precedence,
`Providers`, `Entries` and the pinned mount report what is on disk and are not
redirected, so a shadowing question is still answered in the mounted set's own
names. The overlay's two optional reports survive wrapping — `Sources` returns
retail-named entries, `ManifestHash` forwards the mount identity — and a
wrapper over a view that has neither answers exactly as that view would. The
overlay's optional byte-range capability survives wrapping too: a wrapper over
a `vfs.RangeReader` forwards `ReadFileRange` under the rewritten path, and one
over a view without it offers no such method, so the map census keeps its
header-range fast path under a profile instead of decompressing every terrain
file whole. The optional `RetailReadDir` capability also survives under mapped
paths and preserves provider enumeration order for download membership's
ordered list extension. A wrapped view without it still takes the ordinary `ReadDir`
fallback. Preserving either capability must not hide the other. A read error's
*logical path* is retail-named; the host cause it wraps names the file that was
actually read, which is what a reader needs to find it on disk.
Both commands apply the table at their one mount boundary: the displayless
runner wraps the overlay it mounts, and the graphical command's content set
holds the wrapped view as the read surface every loader takes — catalog, sides,
sound aliases, GUI, translations, pictures, build menus, maps and saves. Two
surfaces there are still typed on the concrete overlay rather than on a read
view and therefore read unmapped: the presentation model cache
(`objects3d`, `textures`, `anims`) and the skirmish OTA map census (`maps`).
The menu's TNT preview now reads through the layout view. No hosted mod's
config renames those four families, and a test
fails if one ever does, which is what would force those surfaces to be widened
first. The concrete overlay is also what still answers the questions that are
about the disk rather than about content — mounting an override, listing
providers for a diagnostic, and closing.

*Which limits are live.* A config's `content.limits` block is read by the compile it
belongs to, one count at a time as the units that consume them land. Live now:
`units`, the size of the unit-definition ID domain; `weapons`, the size of the
weapon record table; `tnt_bytes`, the largest whole map terrain file a loader
will read; and `los_bytes`, the largest battle-table file the LOS and meteor
compilers will read. `content.Limits` carries exactly those four;
`content.RetailLimits()` is the retail baseline — a 512-bit domain, so IDs
1..511 are usable, a 256-record weapon table, a 128 MiB map read and an 8 MiB
battle-table read — and `content.LimitsFromProfile` converts a profile, keeping
the retail value for any count the profile leaves unset.
`content.CompileWithOptions(fs, content.Options{Limits: ...})` is the entry
point that takes them; `Compile` and any options that leave the counts unset
keep the baseline limits above. The two single-family battle-table
entry points take the limits directly — `content.CompileLOSTables(fs, limits)`
and `content.CompileMeteor(fs, limits)`, with `content.RetailLimits()` as the
baseline — while the map census is reached only through the catalog compile.
The displayless runner, the simulation benchmark and the inventory probe
resolve the profile at mount and compile through it. Both commands compile
under the resolved profile's limits: the graphical command's content set
carries them beside its read view, every compile it runs takes them, and it
passes them to battle entry and to a retail save load, so a constructor handed
a filesystem instead of a catalog compiles under the same policy instead of
falling back to the retail tables. The catalog retains these limits, and both
`world.Load` (shared by skirmish, mission and save entry) and the battle minimap
read its `TNTBytes` cap. The menu preview takes the same limit from the mounted
content set before a catalog exists. The per-player unit limit and the path
step allowance a content set expects are Community feature values
(`rules.communityFeatures.unitLimit` and `pathStepAllowance`), not content
limits; the removed profiles carried them as `unit_limit` and
`search_entries`.

*What the read caps are and are not.* They are host byte budgets, not authored
table sizes. `tnt_bytes` bounds every whole-file terrain read: the catalog's
fallback census, battle terrain, battle minimap and menu preview. A ranged
catalog census is unaffected, because it reads two short header ranges and
never the whole terrain. Consequently a listed map can still exceed the cap
when opened; range support must not bypass the full-load cap. The resolved
base game's profile uses 128 MiB and the hosted mods' configs use 64 MiB.
The base caps are sized for the installs players run rather than a stock 3.1
one: TA Unofficial Patch 3.9.02's `gamedata/los.tdf` is 2,377,872 bytes, and
community map packs carry terrain files up to about 65 MiB, where a TNT with
the full 65536-tile table ends.
Applying this existing profile policy to runtime readers replaces their former
independent 32 MiB terrain/radar and 1 GiB menu limits. Detached callers with
no catalog limit retain the bounded 32 MiB terrain/radar fallback; a menu
fixture with no content-set limit retains its former 1 GiB fallback. These are
host admission limits, not recovered retail mechanics.
`los_bytes` bounds each of the two
battle-table reads, `gamedata/los.tdf` and `gamedata/meteor.tdf`, so a content
set that raises one raises both. Neither cap changes how a byte is parsed, and
a cap a profile leaves unset is the retail cap rather than an unbounded read.

*What the LOS compile now accepts, and what it still refuses.* Table and line
counts select named slots after signed-word narrowing; point counts and
coordinates retain their established consumer widths. A consumed line uses
only the value prefix copied by the retail loader `[03 R-VIS-01 §3]`. Raising
`los_bytes` changes none of these conversions. The compiler preserves full
authored integers as hash metadata, including an unshortened line after the
consumed slots when needed. Neither unused sections nor this metadata add
runtime rays. Negative allocation counts and incomplete coordinate lists have
no established retail safety contract; the host's empty-spoke guard is not a
claim of malformed-input equivalence.

Ninety declared tables remain supported: the positive count fits the consumer
width and is not a stock-size ceiling. TA: Escalation and ProTA's ninety-table
files compile under their profiles' 8 MiB cap; that admission does not establish
that every long line is fully consumed. The read-cap fixture uses complete
compact lines and comment padding to test file admission independently of line
consumption. The compiler still refuses a file the cap refuses, and — above
16 MiB, whatever the cap says — a file the TDF parser's own document bound
refuses, since battle tables use the default TDF limits. The cap does not raise
sensor ranges or footprints; those are authored record fields admitted by their
own families.

*What a raised domain does and does not change.* The domain decides how many
definitions are admitted and how wide a membership mask is; it never changes
what an admitted definition does in a tick, and it is orthogonal to the
gameplay mode [I11]. Membership masks are only as wide as their highest member
needs, and a definition's digest and the catalog hash are computed from a
canonical 32-bit form padded to the retail registry width, so a retail
catalog's hash is bit-for-bit what it was. Two ceilings stand above any
profile. The runtime definition identity a unit carries to the pool and to the
committed frame is a 16-bit field, so `content.MaxDefinitionDomain` refuses a
domain past 65536 rather than truncating an identity (I13: retail record sizes
do not dictate Go layout, but a field that must survive publication does).
The authored CTRL_F type filter is the registry's `CTRL_F` entry [07 §9], so
it is one of these membership sets and widens with them:
`hud.TypeFilterPasses` tests a definition's own bit at any ID. No producer
supplies one, and recall without it applies no filter. Retail's own save and
mission records are not a constraint: a mission trigger's resolved definition
index is 16 bits, the saved restriction list writes a `u32` per definition, and
the build-order side channel carries the definition *name* through the
`UTYPENAME` string table [08 "Save-file organization"], so 16000 fits all three. No
retail save field is widened by this policy.

A weapon section whose `ID` is at or past the end of the record table is
refused rather than aliased into a neighbouring slot: retail's table is fixed
at 256 records and the record a section fills is chosen by its own ID [02
"Weapon record"], so an ID past the end addresses no record and the executable
defines no outcome for it.

*Verification.* The graphical command locks its own mount boundary: an
authored install published under TA Zero's directory names mounts through TA
Zero's config named with `--mod-config`, its catalog, sound-alias and GUI
loaders resolve the retail names through the view while the raw mount does
not, provenance stays retail-named, the same install without a config does
not start (nothing detects it), and an install without a config mounts the
base game's profile and keeps the mounted overlay itself. `vfs` locks the redirection both ways, the untouched later
segment, the two optional reports with and without them underneath, the
unchanged view for an empty table, and one short concatenation per redirected
lookup. `internal/modlibrary` locks the four hosted configs' content sections
against the inventory; `internal/content/profiles` locks the content section's
closed parse, the markers as complete logical trees without archive-name
markers, and — on an authored fixture install published twice, once
retail-named and once under TA: Escalation's names, read through Escalation's
config — an identical catalog hash and retail-named provenance. The retail tier adds the real
content sets when their roots are given by environment variable: TA Zero and
ProTA and Escalation compile through their configs' directory tables and limits.
Escalation's unused corpse sections do not request their absent models;
requested features retain the fatal model policy described below. This is not
a claim of complete historical engine equivalence for any mod. The Escalation
test separately exercises ranged header reads and the deliberately range-less
fallback's rejection under retail caps. Synthetic terrain, menu and radar
fixtures lock exact-size admission, smaller-cap rejection and authored versus
generated minimap selection. A retail install mounts the base game's profile
and its catalog hash is unchanged. `internal/content`
locks the domain itself: an authored set of 600 definitions is refused under
`RetailLimits()` with the unchanged retail diagnostic and compiles under a
profile domain of 16000, with identity, membership and intersection holding on
both sides of ID 511; a definition's digest does not move when the domain is
widened; and a domain past the runtime identity width is refused.

**Requested feature models.** The catalog retains every parsed feature
definition, but compilation validates models only for the compiled units'
corpse roots and their dead/reclaim/burnt successor closure. This matches the
name-driven feature parser [05 R-FEAT-01 §§1, 2]; a feature section's presence
in a TDF does not request its model. `Catalog.FeatureClosure` deduplicates
cycles and shared successors without changing definitions or catalog identity.
`ValidateFeatureModels` preserves fatal errors for absent or invalid named
models [02 "Cross-reference failure policy"]. Terrain loading validates the
resolved TNT feature-table roots, mission entry validates its placed feature
roots, and save staging validates the feature names actually used by saved
records before adopting a restored session. Missing unit corpse names retain
their separate no-wreck policy. Existing unresolved terrain/mission-name
handling remains with those loaders.

The model-texture registry preloads the same battle roots and successors,
including the restored terrain suffix, before binding them in its established
admission order [03 R-CRD-005 §1]. It never loads an unused feature model or
reads a file during a tick. The Gold 10.2.0 case and its authored reachability
evidence are recorded in
[mod-engine compatibility](../research/extensions/mod-engine-compatibility.md#missing-model-and-texture-references).

**Ordered roots and host discovery (Nanolathe policy).** The user-requested
startup extension accepts repeated `--root` in both commands. Command-line
order is load order: root priority is compared before archive/loose tier and
within-tier order. A later root's HPI can therefore shadow an earlier root's
GP3, CCX, or loose file. This precedence divergence applies only when more
than one root is selected; the single-root policy and retail catalog admission
rules are unchanged. An explicit mod root need not contain a base install.
Equal full provider paths still keep the first mount (C3). `--remaster` wins
above all roots, even with many roots. The content context retains the entire
list for battle restarts; the first root remains the default save parent,
unless the host selects an exact `--save-dir` (§5 of DESIGN_SESSIONS_AI_SAVE).

`internal/install.Resolve` owns host discovery, outside simulation and retail
evidence. Explicit flags win, then a nonempty `NANOLATHE_TA_ROOT` selects one
root. Next, when the executable is a source-installer release build
(`<installation>/releases/<release>/`, or reached through the Unix `current`
link), the game folder the installer's launcher validated and remembered
(`root.txt` on Windows, `game-root` elsewhere; tools/installer/README.md
"Files and shortcuts") is the one root, provided it is an absolute path that
still holds `totala1.hpi`; otherwise it is ignored. Launching the installed
executable directly therefore uses the same data as its shortcut (issue #24).
Otherwise bounded searches find likely installed copies, require a
case-insensitive `totala1.hpi` file, deduplicate physical locations, and order
all matches deterministically; the first match is the one root mounted, and
`internal/install.Candidates` returns the whole list. Missing candidates are
skipped; an empty result reports searched paths and requests `--root`. Detection is a candidate
check: normal VFS mounting and required-product checks still validate the data.
No whole-disk recursive scan is performed, and arbitrary custom directories
remain selectable through `--root`. Windows-style custom Steam library paths
inside Wine metadata also require explicit roots; discovery reads native host
paths from Steam metadata.

Discovery checks Windows registry hints and standard/platform installation
locations first, including Steam libraries, GOG game collections, and known
Wine prefixes. It then checks the launch and executable directories (including
nearby named game folders), and finally `~/TotalAnnihilation`, which remains a
convenient place for macOS and Linux users to put their data. Directory children
are visited lexically; Steam libraries follow their metadata order. Detected
installations are never overlaid: two independent copies (for example a Steam
install beside a mod distribution that ships its own `totala1.hpi`, possibly in
a renamed folder) would otherwise shadow each other archive by archive. Use
explicit roots to select another installation or to layer roots deliberately.

| Host | Additional locations searched |
|---|---|
| Windows | Conventional game, Cavedog, GOG and Steam folders on fixed drives; Program Files variants; registered Steam and game installation paths |
| Linux | Steam defaults, XDG and Flatpak Steam directories, configured Steam libraries, Proton prefixes, Lutris and Bottles locations, CrossOver bottles |
| macOS | Steam and configured libraries, system/user Applications folders (including GOG app wrappers), CrossOver and Whisky bottles |
| Wine hosts | `WINEPREFIX`, `~/.wine`, prefixes under home Games directories and `CX_BOTTLE_PATH`; conventional Windows game folders within each prefix |

The macOS Applications search checks `.app` children and recognized game-named
folders, including apps immediately inside those folders. For each wrapper it
checks `drive_c` and `c_drive` at the wrapper root and under `Contents/Resources`,
then applies the conventional Windows game-folder search. A launcher's
`Contents/Resources/game` can itself hold the drive or one level of embedded
`.app` wrappers. These are bounded host-discovery rules, not a recursive search
through arbitrary package contents. Existing archive-marker validation,
physical-directory deduplication, and explicit-root precedence still apply.


**Installer diagnostics (Nanolathe host policy).** `nanolathe --list-installs`
prints the explicit or environment roots, or else every discovered
candidate (`install.Candidates`), one per stdout line, without a profile banner,
content mounting, or game startup. It ignores the installer's remembered
folder, which an installer only lists candidates to replace. Success exits
zero; discovery failure exits one with its searched-path diagnostic on stderr.
Selected roots are candidates; listing does not establish that they contain usable game data.
`--check-install` applies the existing `openContent` mount and startup-product
validation, closes the mounts, and exits zero on success or one with a stderr
diagnostic on failure. It emits no profile banner and opens no game window or
audio device. These diagnostics are mutually exclusive and reject game,
capture, and benchmark modes. An installer selects a single listed root and
passes it explicitly to validation and launch; ordinary callers mount the
single root `Resolve` selects.

Host limits and compatibility boundaries are recorded under [I11]:

* **Path ergonomics.** The overlay accepts both slash styles, folds `.` and
  rejects `..`; retail splits on backslash only and gives `.`/`..` no meaning.
  No shipped archive contains a `/`, `.` or `..` entry, so the window is
  unexercised, and archive-internal indexing keeps retail's rule (C7).
* **Bounds.** Directory offsets must be in range, decompressed size is capped,
  and HPI directory cycles are detected. Format readers have host limits;
  3DO, GAF and TDF bound nesting, 3DO iterates sibling lists, and 3DO/GAF
  budget aggregate geometry or references. These are Nanolathe host-safety
  policy, not recovered retail limits, and must not reject stock assets.
  The whole-install format walk checks that compatibility boundary [I11].
* **Expansion limits — user-authorized host divergence [I11].** Acyclic shared
  references can cause exponential work even when cycles are rejected. HPI
  indexing therefore budgets every traversed entry, including hidden duplicate
  branches, directory depth including the root, and aggregate name scanning and
  path construction. Defaults are 65,536 entries, depth 64 and 16 MiB of string
  work per archive. Both name scans include the terminator; path work charges
  the logical and original joined lengths before normalization/allocation.
  Exceeding a limit fails the archive index instead of publishing a partial
  provider. The existing raw-directory and decoded-file limits remain separate.
* **GAF row compatibility.** Metadata and pixel loading share the bounded
  retail row walk `[fmt gaf]`: clipped run lengths, empty rows, zero-progress
  skips and stored next-row anchors agree in both readers. Zero-size leaves
  retain geometry without pixel reads; composites retain their children.
  File bounds remain mandatory. The host `MaxRLECommands` policy defaults to
  128 Mi commands per bank across unique frames, including zero-progress
  commands and overlapping row scans; zero selects the default.
* **GAF expansion limits.** Metadata validation computes each subtree's full
  traversal cost from cached child costs, counting shared children once per
  reference without actually expanding them. Checked additions reject a graph
  before pixel materialization if it exceeds 65,536 expanded frame visits or
  128 Mi expanded source pixels per bank, summed over distinct top-level frames.
  Repeated top-level pointers share one cached variant and are charged once;
  shared descendants of distinct roots are charged to each root. Existing
  unique-frame storage and depth-64 budgets still apply. Metadata and full
  decoding accept the same inputs. These bounds also constrain downstream
  recursive resampling and drawing of loaded assets; presentation scaling still
  multiplies the source-pixel cost. `GAFLimits` permits explicit overrides;
  zero for either new expansion field selects its default, never unlimited work.
  Accepted frame order and composition remain unchanged.
* **Expansion-limit evidence and remaining unknowns.** The installed-asset
  census found HPI maxima of 1,955 traversed entries, depth 4 and 130,578 string
  bytes across 30 archives. The 426 visible GAF banks used at most 5,183 expanded
  visits (`anims/trees.gaf`) and 78,223,933 expanded source pixels
  (`anims/ur-buildings1.gaf`). These observations justify default headroom, not
  retail limits or a fixed inventory requirement. Authored regressions exercise
  exponential sharing, budget boundaries, cached subtrees and counter overflow.
  Retail acceptance of shared HPI nodes and nested GAF layouts remains
  **Unknown** in `[02 R-MALF-01 §3]` and `[02 R-MALF-01 §6]`; host rejection
  limits do not require those layouts to be classified first.
* **Text terminators.** The parser scans forward to the next semicolon across
  newlines; reaching EOF without one is a fatal syntax error
  `[02 R-MALF-01 §4]`. Empty unit identity is preserved through discovery and
  secondary resource selection as established in [02 R-CAT-01 §5]; there is
  no filename-stem substitution.

## 6. Research map

| Behaviour | Owning research |
|---|---|
| Startup, content discovery, the hard requirements | `[02 §1]` |
| Provider precedence, mount order, dedup, the HPI container, cipher, SQSH chunking | `[02 §2]`, `[fmt hpi]` |
| Wildcard matching, the union enumerator's record and order, first-backing-wins | `[02 R-CAT-01 §1]` |
| Registry primitive access masks, the image-output directory default | `[02 R-CAT-01 §2]` |
| Registry configuration, language and localization; the translation table | `[02 §3]` |
| Authored-text grammar, comment blanking, duplicate policy, the five diagnostics, typed accessors | `[02 §4]`, `[fmt tdf]` |
| Key, value and section-name trimming | `[02 R-CAT-01 §3]` |
| Catalog construction and linking; unit, weapon, feature, movement, sound records | `[02 §5]`, `[fmt fbi]` |
| Unit catalog discovery, the sentinel record, the three drop gates | `[02 R-CAT-01 §4]` |
| The catalog compiler's order of work, name sort, unit indices, build-menu pages, scripts, side build lists | `[02 R-CAT-01 §5]` |
| The alias catalog file and its per-section read | `[02 R-CAT-01 §6]` |
| The unit model's height word and the catalog-time texture bind | `[02 R-CAT-01 §7]` |
| The download-menu compile and the per-builder list extension | `[02 R-CAT-01 §8]` |
| Weapon-family discovery and the same-ID merge | `[02 R-CONTENT-02]` |
| Movement-profile template initialization | `[02 R-CONTENT-01]`, superseded by `[04 §6.1 R-DOC04-A]` |
| Category token registry and membership bitsets | `[02 R-P0-03]` |
| The building heading field audit | `[02 R-P28-ANG-01R §1]` |
| Unit-record and weapon-record consumers not stated elsewhere; the generated key consumer table; the unsigned 16-bit tick words | `[02 R-KEYS-01 §1]`, `[02 R-KEYS-01 §2]`, `[02 R-KEYS-01 §5]`, `[02 R-KEYS-01 §6]` |
| The malformed-input matrix; HPI mount and read checks; the fatal TDF message; catalog-level outcomes; GAF, TNT, 3DO/COB, PCX/PAL/FNT and WAV checks | `[02 R-MALF-01 §2]`, `[02 R-MALF-01 §3]`, `[02 R-MALF-01 §4]`, `[02 R-MALF-01 §5]`, `[02 R-MALF-01 §6]`, `[02 R-MALF-01 §7]`, `[02 R-MALF-01 §8]`, `[02 R-MALF-01 §9]`, `[02 R-MALF-01 §10]` |
| The map-load pipeline, OTA diagnostics, the global header keys, schema selection, terrain load, the feature-name miss policy, the map browser | `[02 R-MAP-01 §1]`–`[02 R-MAP-01 §9]`, `[fmt ota]`, `[fmt tnt]` |
| The sound-category loader: bare and numbered keys, captions | `[02 R-SND-01 §1]` |
| Audio preference values: names, defaults, bit map, write-back | `[02 R-SND-01 §2]` |
| Side and battle interface data; interface panel files; map files; the animation, model and script archives; the content checksum | `[02 §6]`, `[fmt gui]`, `[fmt gaf]`, `[fmt 3do]`, `[fmt cob]` |
| Font, image and sample files | `[02 §7]`, `[fmt fnt]`, `[fmt pcx]`, `[fmt pal]`, `[fmt wav]` |
| Failure, caching and lifetime rules | `[02 §8]` |
| Model catalog sort and piece identity | `[03 §2.4]` |
| Authored sight shapes | `[03 §3.2]` |
| Static per-slot sound priority and cooldown | `[03 §8.3]` |
| Movement class template, ordered reads, unconditional clamps | `[04 §6.1 R-DOC04-A]` |
| A missing script is a null program that crashes at first creation | `[04 R-COB-04 §8]` |
| Weapon fields parsed and left inert; the damage lookup is by unit name | `[06 §4.1]`, `[06 §9.2]` |
| The loading-screen progress surface | `[07 §4]` |
| Preferences, their defaults and their only writer | `[07 §10]`, `[07 R-FE-01 §6]`, `[07 R-FE-01 §11]` |
| Definition limit field, its writers, the allocator gate, the planner's own limits | `[05 R-SHARE-01 §7]`, `[05 R-SHARE-01 §8]`, `[05 R-SHARE-01 §9]`, `[05 R-SHARE-01 §10]` |
| Restriction applied at battle entry | `[08 R-ENTRY-01 §2]` |
| The content-identity exchange that consumes an override checksum | `[08 R-OOS-01 §2]` (out of scope) |

## 7. Not implemented, and open questions

Open questions are maintained at their code sites and in the owning research
category's "Missing and unknown" list. A package-wide absence of markers is
not a completion claim. Current examples include high-byte locale comparison
in the VFS, TDF/GAF readers and content lookup, GAF nested/alternate raster
consumers. These are distinct from the established contracts above.

* **Host-specific enumeration order** remains an explicit deterministic
  substitute (SC3). The manifest identifies the winning provider.
* **Excluded platform/session work** includes the CD-ROM discovery tier and
  multiplayer OVR checksum exchange (§3.6); neither is required for supported
  single-player startup.
* **Behavior owned elsewhere** stays at its owner: model/GAF rendering and
  sound in doc 03; GUI callbacks and localization presentation in doc 07;
  limits and build admission in doc 05. Consult those closures before treating
  an older loader-side question as unresolved.
* **Format follow-ups** remain separate review units: U18 owns the COB trailing
  header wording, and REND-11 owns the WAV wrapper/chunk discrepancy. `[fmt cob]` and `[fmt wav]` own byte layout;
  this design does not restate it.
