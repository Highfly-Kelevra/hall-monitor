package calib

import (
	"fmt"

	"github.com/Highfly-Kelevra/hall-monitor/internal/pad"
)

// No thumb keeps a stick this still for so many readings, except at its edge.
const (
	stillWithin = 0.02
	stillFor    = 5 * Rate
)

// RestWatch notices when the untouched sticks don't rest where they did during the calibration. For
// example, another program may have changed their deadzone since then.
type RestWatch [2]struct {
	place    pad.Vec // where the stick is since it was moved
	readings int     // since then
	tilted   int     // how many of them were tilted for games
	isOff    bool
}

// Add takes one reading and its corrected version. It must be called Rate times per second. If
// something has changed, it returns a note about it.
func (w *RestWatch) Add(raw, corrected pad.State) (note string) {
	isPulled := max(raw.LeftTrigger, raw.RightTrigger) > released
	for _, side := range []side{left, right} {
		stick, p, seen := &w[side], side.stick(raw), side.stick(corrected)
		if isPulled || p.Len() > restOffset || p.Sub(stick.place).Len() > stillWithin {
			stick.place, stick.readings, stick.tilted = p, 0, 0
			continue
		}
		stick.readings++
		if seen != (pad.Vec{}) {
			stick.tilted++
		}
		if stick.readings < stillFor {
			continue
		}

		// At the edge of the deadzone, a trembling stick is only tilted now and then. That says nothing.
		isOff, isFine := stick.tilted == stick.readings, stick.tilted == 0
		stick.readings, stick.tilted = 0, 0
		if isOff && !stick.isOff || isFine && stick.isOff {
			stick.isOff = isOff
			return fmt.Sprintf("the untouched %s stick rests at (%.3f, %.3f), and games see (%.3f, %.3f)",
				side, p.X, p.Y, seen.X, seen.Y)
		}
	}
	return ""
}

// IsOff says whether games see at least one stick tilted although nobody touches it.
func (w *RestWatch) IsOff() bool { return w[left].isOff || w[right].isOff }
