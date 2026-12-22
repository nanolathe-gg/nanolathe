package client

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/formats"
	"github.com/nanolathe-gg/nanolathe/internal/drawlist"
	"github.com/nanolathe-gg/nanolathe/internal/frame"
)

type messageOrderCollector struct {
	messageGlyphCollector
	order []string
}

func (s *messageOrderCollector) Glyphs(v drawlist.Glyphs) { s.order = append(s.order, "column") }
func (s *messageOrderCollector) Fill(drawlist.Fill)       { s.order = append(s.order, "window") }

type messageOrderStage struct{ early bool }

func (s messageOrderStage) DrawUI(c *Client, _ UIFrame) {
	if s.early {
		c.DrawMessageColumn()
	}
	c.UIFillRect(0, 0, 4, 4, 1)
}

// Established: the column is painted before the in-battle options unfold, so
// a battle window covers the lines beneath it [07 R-HUD-03 §14.4]. A stage
// that never places the column still gets it, once, above its own pixels.
func TestMessageColumnPaintsWhereTheStagePlacesIt(t *testing.T) {
	for _, tc := range []struct {
		early bool
		want  [2]string
	}{{true, [2]string{"column", "window"}}, {false, [2]string{"window", "column"}}} {
		b := &frame.Buffer{}
		b.BeginWrite()
		if err := b.Publish(1); err != nil {
			t.Fatal(err)
		}
		c := &Client{width: 8, height: 8, indexed: make([]byte, 64), buffer: b, messageFNT: &formats.FNT{Height: 9}, messages: *frame.NewMessageRing()}
		c.messages.Append("caption", 1, 0, 10, 1)
		c.SetUIStage(messageOrderStage{early: tc.early})
		c.drawInterface(b.Current())
		var got messageOrderCollector
		c.list.Replay(&got)
		if len(got.order) != 2 || [2]string(got.order) != tc.want {
			t.Fatalf("early=%v: order=%v, want %v", tc.early, got.order, tc.want)
		}
	}
}
