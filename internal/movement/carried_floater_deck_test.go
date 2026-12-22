package movement

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/cob"
	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/model"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
	"github.com/nanolathe-gg/nanolathe/internal/world"
)

// A floater carried on a factory pad never sits below the deck a free floater
// rests at, (seaLevel - waterline) << 16 [04 R-FAC-02 §2][04 R-MOV-01 §9].
// Retail reaches that value through a wrapping 32-bit identity; evaluating its
// literal form in 64 bits put a waterline-2 nanoframe on a sea-level-85 map at
// 131155 units, which the retail save then refused (issue #225). Stock
// buildable floaters author waterline 0, where both forms agree.
func TestCarriedFloaterRestsOnTheRetailDeck(t *testing.T) {
	const seaLevel = 85
	for _, tc := range []struct {
		name      string
		waterline int32
		padY      int64 // pad piece offset from the factory, whole units
		want      int64 // product Y, whole units
	}{
		{"waterline 0 lifts the hang to the sea", 0, 0, 85},
		{"a hang above the deck stays", 2, 0, 84},
		{"a hang below the deck rests on it", 2, -5, 83},
	} {
		t.Run(tc.name, func(t *testing.T) {
			terrain := syntheticTerrainFlat()
			terrain.SeaLevel = seaLevel
			grid := NewOccupancyGrid()
			system := NewSystem(terrain, Profile{FootPrintX: 1, FootPrintZ: 1}, grid)
			w := newMovementFixtureWorld(8)
			yardDef := &content.UnitDef{UnitName: "yard", FootprintX: 2, FootprintZ: 2, MaxDamage: 100}
			shipDef := &content.UnitDef{UnitName: "ship", FootprintX: 1, FootprintZ: 1, MaxDamage: 100, BMCode: 1, Floater: true, Waterline: tc.waterline}
			fh, _ := w.Create(yardDef, 5, world.CellToWorld(6), numeric.FixedFromInt(84), world.CellToWorld(7))
			ph, _ := w.Create(shipDef, 5, world.CellToWorld(6), numeric.FixedFromInt(84), world.CellToWorld(7))
			factory, product := w.Unit(fh), w.Unit(ph)
			mdl := &model.Model{Name: "yard", Root: 0, Pieces: []model.Piece{
				{Name: "base", Parent: -1},
				{Name: "pad", Parent: 0, Translate: [3]numeric.Fixed{0, numeric.FixedFromInt(tc.padY), 0}},
			}}
			vm := cob.NewVM(&cob.Program{Pieces: []string{"base", "pad"}})
			binding := &cob.Binding{VM: vm, Model: mdl, PieceMap: []int{0, 1}}
			factory.ScriptState = &units.ScriptState{VM: vm, Binding: binding}
			factory.Script = vm
			system.BindWorld(w)
			system.EnsureUnit(factory)
			system.EnsureUnit(product)
			if !AttachFactoryProduct(w, factory.Handle, product.Handle, 1) {
				t.Fatal("the product did not attach to the pad")
			}
			system.SyncCarriedMotion(w)
			if want := numeric.FixedFromInt(tc.want); product.Y != want {
				t.Fatalf("carried floater Y = %d raw, want %d (%d units)", product.Y.Raw(), want.Raw(), tc.want)
			}
			if coll := handleRow(system.Collisions, product.Handle); int64(coll.Y) != product.Y.Raw() {
				t.Fatalf("collision row Y = %d, unit Y = %d: the two disagree", coll.Y, product.Y.Raw())
			}
			resolve := func(h pool.Handle) (uint16, bool) { return uint16(h), h != 0 && w.Unit(h) != nil }
			if _, err := units.RetailUnitImage(product, 0, resolve, resolve, units.RetailUnitWriterScratch{}); err != nil {
				t.Fatalf("the retail save refused the carried floater: %v", err)
			}
		})
	}
}
