// The feature compiler.

package content

import (
	"fmt"
	"sort"
	"strings"

	"github.com/nanolathe-gg/nanolathe/formats"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/vfs"
)

// FeatureDef is a compiled feature definition [02 "Feature record"].
// DefinitionHeader must be the first field per catalog convention [02 §5].
type FeatureDef struct {
	DefinitionHeader
	// Description — string, default empty [02 "Feature record"].
	Description string // Description string empty [02 "Feature record"]
	// Footprint in cells [02 "Feature record"].
	FootprintX int32 // footprintx integer default 0, wrapped to a signed 16-bit store [02 R-KEYS-01 §5]
	FootprintZ int32 // footprintz integer default 0, wrapped to a signed 16-bit store [02 R-KEYS-01 §5]
	Height     int32 // height integer default 0, wrapped to an unsigned 8-bit store [02 R-KEYS-01 §5]
	// Asset names [02 "Feature record"].
	Object   string // object string empty — 3DO model name [02 "Feature record"]
	Filename string // filename string empty — sprite source, used when no model [02 "Feature record"]
	// Animation sequences [02 "Feature record"].
	SeqName              string // seqname string empty [02 "Feature record"]
	SeqNameShad          string // seqnameshad string empty [02 "Feature record"]
	SeqNameBurn          string // seqnameburn string empty [02 "Feature record"]
	SeqNameBurnShad      string // seqnameburnshad string empty [02 "Feature record"]
	SeqNameDie           string // seqnamedie string empty [02 "Feature record"]
	SeqNameDieShad       string // seqnamedieshad string empty [02 "Feature record"]
	SeqNameReclamate     string // seqnamereclamate string empty [02 "Feature record"]
	SeqNameReclamateShad string // seqnamereclamateshad string empty [02 "Feature record"]
	// Economy / combat [02 "Feature record"].
	Metal  int32 // metal integer default 0, masked to an unsigned 16-bit value before the single-float store [05 "Feature catalog and placement"]
	Energy int32 // energy integer default 0, masked to an unsigned 16-bit value before the single-float store [05 "Feature catalog and placement"]
	Damage int32 // damage integer default 0, wrapped to an unsigned 16-bit store [02 R-KEYS-01 §5]
	// Fire / regrowth [02 "Feature record"] [03 §5.1.2].
	SpreadChance  int32  // spreadchance integer default 0, wrapped to an unsigned 8-bit store [02 R-KEYS-01 §5]
	Reproduce     int32  // reproduce integer default 0, wrapped to an unsigned 8-bit store [02 R-KEYS-01 §5] [GAP T14]
	ReproduceArea int32  // reproducearea integer default 0, wrapped to an unsigned 8-bit store [02 R-KEYS-01 §5] [GAP T14]
	SparkTime     int32  // sparktime floating default 0.0 *30 truncated ticks [02 "Feature record"]
	BurnWeapon    string // burnweapon string empty [02 "Feature record"]
	// Animation flags [02 "Feature record"].
	Animating int32 // animating integer default 0 [02 "Feature record"]
	AnimTrans int32 // animtrans integer default 0 [02 "Feature record"]
	ShadTrans int32 // shadtrans integer default 0 [02 "Feature record"]
	// Behaviour flags [02 "Feature record"].
	Flamable        bool // flamable integer 0 — spelled with one m [02 "Feature record"]
	Geothermal      bool // geothermal integer 0 — has no registry, enforced by footprint validator [05 "Geothermal requirement"] [02 "Feature record"]
	Blocking        bool // blocking integer 0 [02 "Feature record"]
	Reclaimable     bool // reclaimable integer 0 [02 "Feature record"]
	Autoreclaimable bool // autoreclaimable integer 1 — the only feature flag that defaults on [02 "Feature record"]
	Indestructible  bool // indestructible integer 0 [02 "Feature record"]
	NoDisplayInfo   bool // nodisplayinfo integer 0 [02 "Feature record"]
	NoDrawUnderGray bool // nodrawundergray integer 0 [02 "Feature record"]

	// Successor hops — authored names, empty means no successor [02 "Feature record"].
	// Second pass resolves these to catalog identities [GAP T14].
	FeatureDead      string // featuredead string empty — next feature when destroyed [02 "Feature record"]
	FeatureReclamate string // featurereclamate string empty — feature left after reclaiming [02 "Feature record"]
	FeatureBurnt     string // featureburnt string empty — burnt successor [02 "Feature record"]

	// Resolved successor pointers, nil if no successor.
	// Populated by LinkFeatureSuccessors; fatal if authored name missing [GAP T14] C9.
	FeatureDeadDef      *FeatureDef
	FeatureReclamateDef *FeatureDef
	FeatureBurntDef     *FeatureDef

	// Unknown retains inert parsed keys so a later phase can consume without re-parsing [02 §5] C14.
	Unknown map[string]string
}

// UnknownKeysSorted returns inert keys sorted for hash stability (I1).
func (f *FeatureDef) UnknownKeysSorted() []string {
	return sortedFoldedKeys(f.Unknown, CanonicalKey)
}

// knownFeatureKeys is the set of lower-cased keys that have a typed reader [02 "Feature record"].
// Anything not in this set is retained in Unknown (C14).
var knownFeatureKeys = map[string]struct{}{
	"description": {}, "footprintx": {}, "footprintz": {}, "height": {},
	"object": {}, "filename": {}, "seqname": {}, "seqnameshad": {},
	"seqnameburn": {}, "seqnameburnshad": {}, "seqnamedie": {}, "seqnamedieshad": {},
	"seqnamereclamate": {}, "seqnamereclamateshad": {},
	"metal": {}, "energy": {}, "damage": {},
	"spreadchance": {}, "reproduce": {}, "reproducearea": {}, "sparktime": {}, "burnweapon": {},
	"animating": {}, "animtrans": {}, "shadtrans": {},
	"flamable": {}, "geothermal": {}, "blocking": {}, "reclaimable": {}, "autoreclaimable": {},
	"indestructible": {}, "nodisplayinfo": {}, "nodrawundergray": {},
	"featuredead": {}, "featurereclamate": {}, "featureburnt": {},
}

// noDrawUnderGrayForcedNames are the four feature section names whose records
// carry `nodrawundergray` whether or not they author it, compared
// case-insensitively [02 §5 "Four section names force nodrawundergray"]
// [05 R-FEAT-01 §1]. They are stored canonically so the comparison is the
// catalog's one folding rule.
var noDrawUnderGrayForcedNames = map[string]struct{}{
	CanonicalKey("DragonsTeeth"):       {},
	CanonicalKey("DragonsTeeth_Core"):  {},
	CanonicalKey("Fortification"):      {},
	CanonicalKey("Fortification_Core"): {},
}

// forcesNoDrawUnderGray reports whether a feature section name is one of the
// four the parser forces the flag on for.
func forcesNoDrawUnderGray(sectionName string) bool {
	_, forced := noDrawUnderGrayForcedNames[CanonicalKey(sectionName)]
	return forced
}

// compileFeatureSection compiles a single feature section into a FeatureDef.
// It uses typed accessors only from formats/tdf_typed.go [02 §4].
func compileFeatureSection(section *formats.Section, featureName string, prov Provenance) *FeatureDef {
	// Identity / asset strings.
	description, _ := section.StringValue("Description", "")
	object, _ := section.StringValue("object", "")
	filename, _ := section.StringValue("filename", "")
	seqname, _ := section.StringValue("seqname", "")
	seqnameshad, _ := section.StringValue("seqnameshad", "")
	seqnameburn, _ := section.StringValue("seqnameburn", "")
	seqnameburnshad, _ := section.StringValue("seqnameburnshad", "")
	seqnamedie, _ := section.StringValue("seqnamedie", "")
	seqnamedieshad, _ := section.StringValue("seqnamedieshad", "")
	seqnamereclamate, _ := section.StringValue("seqnamereclamate", "")
	seqnamereclamateshad, _ := section.StringValue("seqnamereclamateshad", "")
	burnweapon, _ := section.StringValue("burnweapon", "")
	description = boundedString(description, 19)
	object = boundedString(object, 255)
	filename = boundedString(filename, 255)
	seqname = boundedString(seqname, 255)
	seqnameshad = boundedString(seqnameshad, 255)
	seqnameburn = boundedString(seqnameburn, 255)
	seqnameburnshad = boundedString(seqnameburnshad, 255)
	seqnamedie = boundedString(seqnamedie, 255)
	seqnamedieshad = boundedString(seqnamedieshad, 255)
	seqnamereclamate = boundedString(seqnamereclamate, 255)
	seqnamereclamateshad = boundedString(seqnamereclamateshad, 255)
	burnweapon = boundedString(burnweapon, 255)

	// Numeric scalars — integer accessor default 0 [02 "Feature record"].
	//
	// The record's fields are narrower than the accessor's 32-bit conversion
	// result, and each is wrapped here once, so the compiled definition already
	// holds the value retail's readers see. The widening back to int32 is the
	// extension that field's own readers apply, named per key
	// [02 R-KEYS-01 §5][05 R-FEAT-01 §1].
	//
	// The footprint pair is a 16-bit store that every occupancy reader
	// sign-extends. Everything else in the group is a store that its readers
	// zero-extend.
	footprintx := int32(int16(section.IntValue("footprintx", 0)))
	footprintz := int32(int16(section.IntValue("footprintz", 0)))
	// height is an 8-bit store read zero-extended. It is load-bearing for the
	// simulation: it is the bound of the reclaim/resurrect approach-point draw
	// (see the note below), so the byte, not the authored integer, is what the
	// simulation RNG is handed. 27 stock decorations author 260..490
	// [05 R-FEAT-01 §1][03 R-TERR-01 §4].
	height := int32(uint8(section.IntValue("height", 0)))
	// metal and energy are not stored as the authored integer. The conversion
	// result is masked to its low sixteen bits and that unsigned value is what
	// is converted into the record's single-precision yield, so an authored
	// value above 65,535 wraps and an authored negative becomes a large
	// positive yield [05 "Feature catalog and placement"] ("float(uint16(value))")
	// [02 "Feature record"]. Four stock sections depend on it — the two Gate
	// wreck/heap pairs author six-figure metal — so the mask belongs here, at
	// the compile step, where every consumer (reclaim payout, area reclaim and
	// the reclaim work budget) already reads the compiled field.
	metal := int32(uint16(section.IntValue("metal", 0)))
	energy := int32(uint16(section.IntValue("energy", 0)))
	// damage is a 16-bit store; the fire-damage accumulator compares it
	// zero-extended [05 R-FEAT-01 §1].
	damage := int32(uint16(section.IntValue("damage", 0)))
	// spreadchance, reproduce and reproducearea are byte stores, each read
	// zero-extended: spreadchance and reproduce are compared against a
	// simulation-RNG draw and reproducearea bounds one [05 R-FEAT-01 §1]
	// [03 §5.1.2].
	spreadchance := int32(uint8(section.IntValue("spreadchance", 0)))
	reproduce := int32(uint8(section.IntValue("reproduce", 0)))
	reproducearea := int32(uint8(section.IntValue("reproducearea", 0)))
	animating := section.IntValue("animating", 0) & 1
	animtrans := section.IntValue("animtrans", 0) & 1
	shadtrans := section.IntValue("shadtrans", 0) & 1

	// sparktime is the signed 16-bit seconds-to-ticks store [05 R-FEAT-01 §1].
	sparktimeFloat := section.FloatValue("sparktime", 0)
	sparktime := int32(int16(numeric.TruncateFloat64ToLow32(sparktimeFloat * 30)))

	// Retired (WU-19-143): this used to probe `resurrectspread` then
	// `jitterspread` as a guess ladder for "the retail FBI/TDF key spelling
	// for the feature resurrection spread byte" (an accepted-blocked marker).
	// Both guesses
	// are dead: the feature parser's exhaustive key census reads no such key
	// at all [05 R-FEAT-01 §1], and a full census of every stock feature
	// section (177 files, 1645 sections) confirms neither spelling nor any
	// other `*spread*` key is ever authored — the census's only `*spread*`
	// hit is the unrelated, already-modeled `spreadchance`. There is no
	// separate authored spread/jitter byte to find: the resurrection order's
	// sole simulation-RNG draw is bounded by the feature's ordinary `height`
	// byte (already read above) during the order's approach phase, and it is
	// an approach-point draw, not a placement draw — the earlier "placement
	// jitter" framing named the wrong phase entirely
	// [05 "Resurrection"][05 R-WORK-01 §7]. Nanolathe therefore carries no
	// `ResurrectSpread` field; `Height` is the byte that mattered all along.

	// Stored flag bits retain only the parsed low bit; autoreclaimable defaults
	// to one [02 R-KEYS-01 §5][05 R-FEAT-01 §1].
	flamable := storedFlag(section, "flamable", false)
	geothermal := storedFlag(section, "geothermal", false)
	blocking := storedFlag(section, "blocking", false)
	reclaimable := storedFlag(section, "reclaimable", false)
	autoreclaimable := storedFlag(section, "autoreclaimable", true)
	indestructible := storedFlag(section, "indestructible", false)
	nodisplayinfo := storedFlag(section, "nodisplayinfo", false)
	nodrawundergray := storedFlag(section, "nodrawundergray", false)
	// Four section names force the bit on after the authored flag is stored,
	// whatever the section authored — the parser ORs it in on a
	// case-insensitive name match [02 §5 "Four section names force
	// nodrawundergray"][05 R-FEAT-01 §1]. None of the four stock sections
	// authors the key, so without this every dragon's-teeth and fortification
	// wall took the renderer's draw-unconditionally arm instead of the
	// placer-or-LOS gate.
	nodrawundergray = nodrawundergray || forcesNoDrawUnderGray(featureName)

	// Successor hops — string default empty [02 "Feature record"] [GAP T14].
	//
	// Retail reads only `featurereclamate`. The misspelling
	// `featurereclamamate` (authored ten times in features/acid/acidplants.tdf,
	// with zero correct spellings) therefore leaves those records without a
	// reclaim successor in retail, and we reproduce that: the typo key is
	// retained as an inert Unknown entry only. Accepting it as an alias would
	// invent successors retail does not have (I11).
	featuredead, _ := section.StringValue("featuredead", "")
	featurereclamate, _ := section.StringValue("featurereclamate", "")
	featureburnt, _ := section.StringValue("featureburnt", "")

	// Unknown inert keys retained per C14 [02 §5]. This includes the
	// `featurereclamamate` typo, which is data retail ignores.
	unknown := make(map[string]string)
	for _, item := range section.Items {
		if item.Kind != formats.Assignment {
			continue
		}
		fold := CanonicalKey(item.Key)
		if _, ok := knownFeatureKeys[fold]; ok {
			continue
		}
		unknown[item.OriginalKey] = item.Value
	}
	if len(unknown) == 0 {
		unknown = nil
	}

	fd := &FeatureDef{
		DefinitionHeader: DefinitionHeader{
			CanonicalKey: CanonicalKey(featureName),
			Provenance:   prov,
		},
		Description:          description,
		FootprintX:           footprintx,
		FootprintZ:           footprintz,
		Height:               height,
		Object:               object,
		Filename:             filename,
		SeqName:              seqname,
		SeqNameShad:          seqnameshad,
		SeqNameBurn:          seqnameburn,
		SeqNameBurnShad:      seqnameburnshad,
		SeqNameDie:           seqnamedie,
		SeqNameDieShad:       seqnamedieshad,
		SeqNameReclamate:     seqnamereclamate,
		SeqNameReclamateShad: seqnamereclamateshad,
		Metal:                metal,
		Energy:               energy,
		Damage:               damage,
		SpreadChance:         spreadchance,
		Reproduce:            reproduce,
		ReproduceArea:        reproducearea,
		SparkTime:            sparktime,
		BurnWeapon:           burnweapon,
		Animating:            animating,
		AnimTrans:            animtrans,
		ShadTrans:            shadtrans,
		Flamable:             flamable,
		Geothermal:           geothermal,
		Blocking:             blocking,
		Reclaimable:          reclaimable,
		Autoreclaimable:      autoreclaimable,
		Indestructible:       indestructible,
		NoDisplayInfo:        nodisplayinfo,
		NoDrawUnderGray:      nodrawundergray,
		FeatureDead:          trimTDFSemantic(featuredead),
		FeatureReclamate:     trimTDFSemantic(featurereclamate),
		FeatureBurnt:         trimTDFSemantic(featureburnt),
		Unknown:              unknown,
	}

	// Hash over canonical bytes including defaults, independent of map iteration (I1) [02 §5] C12.
	var b strings.Builder
	fmt.Fprintf(&b, "%s|", fd.CanonicalKey)
	fmt.Fprintf(&b, "%s|%d|%d|%d|", fd.Description, fd.FootprintX, fd.FootprintZ, fd.Height)
	fmt.Fprintf(&b, "%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|", fd.Object, fd.Filename, fd.SeqName, fd.SeqNameShad, fd.SeqNameBurn, fd.SeqNameBurnShad, fd.SeqNameDie, fd.SeqNameDieShad, fd.SeqNameReclamate, fd.SeqNameReclamateShad)
	fmt.Fprintf(&b, "%d|%d|%d|%d|%d|%d|", fd.Metal, fd.Energy, fd.Damage, fd.SpreadChance, fd.Reproduce, fd.ReproduceArea)
	fmt.Fprintf(&b, "%d|%s|%d|%d|%d|", fd.SparkTime, fd.BurnWeapon, fd.Animating, fd.AnimTrans, fd.ShadTrans)
	// Flags as 0/1 in fixed order.
	flags := []bool{fd.Flamable, fd.Geothermal, fd.Blocking, fd.Reclaimable, fd.Autoreclaimable, fd.Indestructible, fd.NoDisplayInfo, fd.NoDrawUnderGray}
	for _, f := range flags {
		if f {
			b.WriteString("1|")
		} else {
			b.WriteString("0|")
		}
	}
	fmt.Fprintf(&b, "%s|%s|%s|", fd.FeatureDead, fd.FeatureReclamate, fd.FeatureBurnt)
	b.WriteString("unknown|")
	for _, k := range fd.UnknownKeysSorted() {
		fmt.Fprintf(&b, "%s=%s|", k, fd.Unknown[k])
	}
	fd.Hash = HashDefinition([]byte(b.String()))
	return fd
}

// LinkFeatureSuccessors resolves featuredead/featurereclamate/featureburnt hops.
// It is the second pass of the two-stage catalog construction [02 §5].
// Missing links are fatal with the verbatim message `Record "%s" missing from feature files` [GAP T14] C9.
func LinkFeatureSuccessors(features map[string]*FeatureDef) error {
	// Sort keys for deterministic error ordering (I1).
	keys := make([]string, 0, len(features))
	for k := range features {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fd := features[k]
		if trimTDFSemantic(fd.FeatureDead) != "" {
			ck := CanonicalKey(fd.FeatureDead)
			if target, ok := features[ck]; ok {
				fd.FeatureDeadDef = target
			} else {
				//lint:ignore ST1005 retail diagnostic text, reproduced verbatim [02 "Feature record"]
				return fmt.Errorf(`Record "%s" missing from feature files`, fd.FeatureDead)
			}
		}
		if trimTDFSemantic(fd.FeatureReclamate) != "" {
			ck := CanonicalKey(fd.FeatureReclamate)
			if target, ok := features[ck]; ok {
				fd.FeatureReclamateDef = target
			} else {
				//lint:ignore ST1005 retail diagnostic text, reproduced verbatim [02 "Feature record"]
				return fmt.Errorf(`Record "%s" missing from feature files`, fd.FeatureReclamate)
			}
		}
		if trimTDFSemantic(fd.FeatureBurnt) != "" {
			ck := CanonicalKey(fd.FeatureBurnt)
			if target, ok := features[ck]; ok {
				fd.FeatureBurntDef = target
			} else {
				//lint:ignore ST1005 retail diagnostic text, reproduced verbatim [02 "Feature record"]
				return fmt.Errorf(`Record "%s" missing from feature files`, fd.FeatureBurnt)
			}
		}
	}
	return nil
}

// CompileFeatures compiles features from the VFS. Discovery is recursive over
// features/<group>/*.tdf (17 group directories in retail) [PLAN 02 Discovery].
// It returns a map keyed by CanonicalKey(feature name) [02 §5].
// The helper uses only typed accessors from formats/tdf_typed.go [02 §4].
//
// Files of a supplementary root (vfs.GameRoot.Supplement, a downloaded map
// package) are read after every other file, whatever their paths. A feature
// name the base install or the selected mod defines therefore keeps that
// definition, and a package only adds names (docs/DESIGN_MODS_MUTATORS.md
// §5.6). This is host content policy, not a retail finding; with no
// supplementary root the order is retail's alone.
func CompileFeatures(fs vfs.FSOps) (map[string]*FeatureDef, error) {
	if fs == nil {
		return nil, fmt.Errorf("content: nil VFS")
	}
	result := make(map[string]*FeatureDef)

	compileFile := func(e vfs.EntryInfo) error {
		// The parser's own byte budget is the admission bound; a smaller
		// read cap silently dropped otherwise valid feature packs [fmt tdf].
		prov := ProvenanceFrom(e)
		data, err := fs.ReadFileLimit(e.Path, int64(formats.DefaultTDFLimits().MaxBytes))
		if err != nil {
			return fmt.Errorf("nanolathe: feature definition read: logical path %s, providers searched [%s], expected readable feature definitions: %w", e.Path, prov.ProviderID, portableContentCause(err))
		}
		doc, err := formats.ParseTDF(data)
		if err != nil {
			return formats.WithTDFContext(fs, err, e.Path)
		}
		for _, section := range doc.Root.Sections() {
			name := trimTDFSemantic(section.OriginalName)
			if name == "" {
				name = trimTDFSemantic(section.Name)
			}
			if name == "" {
				continue
			}
			fd := compileFeatureSection(section, name, prov)
			key := CanonicalKey(name)
			// Duplicate section names retain the first parsed record [02
			// "Feature record"]. ReadDir and section order are deterministic.
			if _, exists := result[key]; !exists {
				result[key] = fd
			}
		}
		return nil
	}

	// Supplementary files wait until the walk has read every other file.
	var supplements []vfs.EntryInfo

	// Recursive discovery — features is a directory with subdirs [PLAN 02 Discovery].
	var walk func(dir string) error
	walk = func(dir string) error {
		entries, err := fs.ReadDir(dir)
		if err != nil {
			// Missing features directory is not silent; caller decides fatal vs empty.
			// For the top-level features dir, propagate error.
			return requiredContentError(fs, dir, "readable feature directory", err)
		}
		// ReadDir already sorts by Path [vfs.ReadDir], so iteration is stable (I1).
		for _, e := range entries {
			if e.IsDir {
				if err := walk(e.Path); err != nil {
					return err
				}
				continue
			}
			// Filter by extension — only *.tdf are definitions.
			if !strings.HasSuffix(asciiFoldContent(e.Path), ".tdf") {
				continue
			}
			if e.Source.Supplement {
				supplements = append(supplements, e)
				continue
			}
			if err := compileFile(e); err != nil {
				return err
			}
		}
		return nil
	}

	if err := walk("features"); err != nil {
		return nil, err
	}
	for _, e := range supplements {
		if err := compileFile(e); err != nil {
			return nil, err
		}
	}

	// Second pass: resolve successor hops, fatal on missing [GAP T14] C9.
	if err := LinkFeatureSuccessors(result); err != nil {
		return nil, err
	}
	return result, nil
}
