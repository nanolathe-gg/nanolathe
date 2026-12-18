package main

import (
	"strings"
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/settings"
)

// The configured unit limit sizes skirmish, Survival and the online rooms the
// player hosts; a campaign mission sizes its pool from its own `maxunits`, as
// retail does [05 R-SHARE-01 §7][08 R-SKIR-01 §6]. Every description the card
// shows names that scope, so a player who raised the limit is not surprised by
// a mission's own (issue #229; the session contract is
// TestFreshCampaignKeepsAuthoredUnitLimit).
func TestUnitLimitCardNamesItsScope(t *testing.T) {
	_, s := settingsRegressionScreen(nil, settings.Defaults())
	var card *nlCard
	for _, page := range s.pages() {
		for i := range page.cards {
			if page.cards[i].key == "unitlimit" {
				c := page.cards[i]
				card = &c
			}
		}
	}
	if card == nil {
		t.Fatal("Unit limit is missing from the Nanolathe screen")
	}
	for _, limit := range []int{0, 3000} {
		s.draft.unitLimit = limit
		text := card.desc(&s.draft, 0)
		for _, scope := range []string{"skirmish", "Survival", "online rooms you host", "Campaign missions keep their own limit"} {
			if !strings.Contains(text, scope) {
				t.Fatalf("unit limit %d: description %q omits %q", limit, text, scope)
			}
		}
	}
}
