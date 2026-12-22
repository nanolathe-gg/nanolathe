//go:build retail

package session

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/community"
	"github.com/nanolathe-gg/nanolathe/internal/gameplay"
)

// A campaign mission sizes its unit pool from its own `maxunits`, default 200
// when absent; the configured limit reaches only skirmish entry
// [05 R-SHARE-01 §7][08 R-SKIR-01 §6]. A player who raised the limit to 3000
// therefore still gets the mission's own limit, under every rule set, while a
// skirmish on the same settings gets 3000 (issue #229). The settings card says
// so (cmd/nanolathe TestUnitLimitCardNamesItsScope).
func TestFreshCampaignKeepsAuthoredUnitLimit(t *testing.T) {
	f := loadRetailFixture(t)
	limit := 3000
	player := CommunitySources{Player: community.Overrides{UnitLimit: &limit}}
	modes := []gameplay.Mode{gameplay.Modern, gameplay.Community39, gameplay.Strict31}
	for _, tc := range []struct {
		name, mission string
		want          int
	}{
		// Battle Tactics authors maxunits=250 in every mission.
		{"authored", "camps/Battle Tactics - Arm Long.tdf:MISSION3", 250},
		// The base Arm campaign authors no maxunits: the default applies.
		{"default", "camps/Arm Campaign.tdf:MISSION0", 200},
	} {
		for _, mode := range modes {
			s, err := NewMissionWithEntryOptions(f.fs, f.cat, tc.mission, 1, 7, 7, MissionEntryOptions{Gameplay: mode, CommunitySources: player}, nil)
			if err != nil {
				t.Skipf("%s is not loadable from this install: %v", tc.mission, err)
			}
			if got := s.Units.UnitLimit(); got != tc.want {
				t.Fatalf("%s %s: campaign pool limit %d, want the mission's %d whatever the player's %d", tc.name, mode, got, tc.want, limit)
			}
		}
	}
	for _, mode := range modes {
		cfg := f.cfg
		cfg.Gameplay = mode
		cfg.UnitLimit = limit
		s, err := NewSkirmishWithEntryOptions(f.fs, f.cat, cfg, SkirmishEntryOptions{CommunitySources: player})
		if err != nil {
			t.Fatal(err)
		}
		if got := s.Units.UnitLimit(); got != limit {
			t.Fatalf("%s: skirmish pool limit %d, want the player's %d", mode, got, limit)
		}
	}
}
