package combat

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/cob"
	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// The saved request latch and readiness word are independent. Restoring
// either must not dispatch a replacement callback or manufacture a return
// [08 R-SAVE-WEAPON-01][04 R-CB-01 §6].
func TestRestoredAimPreservesNextWeaponDecision(t *testing.T) {
	for _, ready := range []bool{false, true} {
		name := "pending"
		if ready {
			name = "ready"
		}
		t.Run(name, func(t *testing.T) {
			w, terrain, u, target := newTestWorldAndUnits(t)
			attachTestCOB(u, cob.NewVM(progWithAim([]uint32{0x10021001, 1, 0x10065000}, "AimPrimary", 0)))
			weapon := weaponTurret(1)
			weapon.Range = 1000
			u.InstallWeapon(0, weapon)
			slot := u.SlotAt(0)
			slot.Flags |= units.SlotFlagEnabled
			slot.Target = units.Target{Kind: units.TargetUnit, Unit: target.Handle}
			cat := &content.Catalog{Weapons: map[string]*content.WeaponDef{"w": weapon}}
			cat.RebuildWeaponIndex()
			var before Service
			if sum := before.StepWeaponsForUnit(u, 1, w, nil, terrain, nil, cat, nil, nil); !sum.Dispatched {
				t.Fatal("fixture did not dispatch its initial Aim")
			}
			if ready {
				drainTestUnitCOB(t, u)
			}
			resolve := func(h pool.Handle) (uint16, bool) { return uint16(h), true }
			data, err := units.RetailUnitImage(u, 0, resolve, resolve, units.RetailUnitWriterScratch{})
			if err != nil {
				t.Fatal(err)
			}
			slot.Aim = cob.AimSlot{}
			if err := units.RetailUnitBase(u, data); err != nil {
				t.Fatal(err)
			}
			if err := units.RetailUnitWeaponTargets(u, func(id uint16) (pool.Handle, bool) { return pool.Handle(id), true }); err != nil {
				t.Fatal(err)
			}
			if !slot.Aim.IssueBit || slot.Aim.Ready != ready {
				t.Fatalf("restored Aim=%+v, want held request with ready=%t", slot.Aim, ready)
			}
			var svc Service
			sum := svc.StepWeaponsForUnit(u, 1, w, nil, terrain, nil, cat, nil, nil)
			if sum.Dispatched || (sum.Fired != 0) != ready {
				t.Fatalf("next weapon decision=%+v, want no new Aim and firing=%t", sum, ready)
			}
		})
	}
}

// A unit saved while its Aim script is still running loses that script's
// answer: the load restores the thread without its completion receiver
// [08 R-SAVE-02 §9]. Strict keeps the unanswerable request, so the slot holds
// its target without firing [08 R-SAVE-WEAPON-01]. Community and Modern ask
// again and fire (issue #235).
// Nanolathe Modern policy: DESIGN_UNITS_ORDERS_COB "Modern aim re-issue".
func TestLoadMidAimFiresAgainExceptUnderStrict(t *testing.T) {
	for _, tc := range []struct {
		name  string
		rules Rules
		fires bool
	}{
		{"unbound", nil, false},
		{"strict", StrictRules{}, false},
		{"community", CommunityRules{}, true},
		{"modern", &ModernRules{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, terrain, u, target := newTestWorldAndUnits(t)
			// Sleep, then return 1, as a turret still turning would.
			program := progWithAim([]uint32{0x10021001, 100, 0x10013000, 0x10021001, 1, 0x10065000}, "AimPrimary", 0)
			attachTestCOB(u, cob.NewVM(program))
			weapon := weaponTurret(1)
			u.InstallWeapon(0, weapon)
			slot := u.SlotAt(0)
			// An order holds the slot, as the idle stationary guard does, so no
			// autonomous scan can replace the target.
			slot.Flags = slot.Flags&^units.SlotFlagAutonomous | units.SlotFlagEnabled
			slot.Target = units.Target{Kind: units.TargetUnit, Unit: target.Handle}
			cat := &content.Catalog{Weapons: map[string]*content.WeaponDef{"w": weapon}}
			cat.RebuildWeaponIndex()
			before := Service{Rules: tc.rules}
			if sum := before.StepWeaponsForUnit(u, 1, w, nil, terrain, nil, cat, nil, nil); !sum.Dispatched {
				t.Fatal("fixture did not dispatch its initial Aim")
			}
			drainTestUnitCOB(t, u)
			if slot.Aim.Ready {
				t.Fatal("fixture Aim answered before the save")
			}

			resolve := func(h pool.Handle) (uint16, bool) { return uint16(h), true }
			data, err := units.RetailUnitImage(u, 0, resolve, resolve, units.RetailUnitWriterScratch{})
			if err != nil {
				t.Fatal(err)
			}
			script, err := cob.RetailScriptImage(u.Script)
			if err != nil {
				t.Fatal(err)
			}
			attachTestCOB(u, cob.NewVM(program))
			slot.Aim = cob.AimSlot{}
			if err := cob.RetailScriptRestore(u.Script, script); err != nil {
				t.Fatal(err)
			}
			if err := units.RetailUnitWeapons(u, data); err != nil {
				t.Fatal(err)
			}
			if err := units.RetailUnitWeaponTargets(u, func(id uint16) (pool.Handle, bool) { return pool.Handle(id), true }); err != nil {
				t.Fatal(err)
			}
			after := Service{Rules: tc.rules}
			after.SettleRestoredAims(u)

			fired := 0
			for tick := uint32(2); tick < 60; tick++ {
				fired += after.StepWeaponsForUnit(u, tick, w, nil, terrain, nil, cat, nil, nil).Fired
				drainTestUnitCOB(t, u)
			}
			if (fired != 0) != tc.fires {
				t.Fatalf("shots after load = %d, want firing=%t (slot %+v)", fired, tc.fires, slot)
			}
		})
	}
}

// Only an unanswered request is dropped. An answered one keeps its latch and
// readiness word, so a unit saved ready to fire does not aim twice.
func TestSettleRestoredAimsKeepsAnsweredRequests(t *testing.T) {
	u := &units.Unit{}
	for idx, ready := range []bool{false, true, false} {
		slot := u.SlotAt(idx)
		slot.Flags = units.SlotFlagEnabled | units.SlotFlagAimLatch
		slot.Aim.IssueBit = true
		if ready {
			slot.Aim.RestoreReadyWord(7)
		}
	}
	(&Service{Rules: &ModernRules{}}).SettleRestoredAims(u)
	for idx, ready := range []bool{false, true, false} {
		slot := u.SlotAt(idx)
		if slot.Aim.IssueBit != ready || (slot.Flags&units.SlotFlagAimLatch != 0) != ready || slot.Aim.Ready != ready || slot.Flags&units.SlotFlagEnabled == 0 {
			t.Fatalf("slot %d ready=%t: aim=%+v flags=%#x", idx, ready, slot.Aim, slot.Flags)
		}
	}
	if got := u.SlotAt(1).Aim.ReadyWord(); got != 7 {
		t.Fatalf("readiness word = %d, want the saved 7", got)
	}
}
