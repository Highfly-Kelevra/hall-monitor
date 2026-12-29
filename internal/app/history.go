package app

import (
	"fmt"
	"io"
	"time"
)

// history remembers the last events. In the diagnosis, it shows how long everything has taken, for
// example until the controller was back after sleeping.
type history struct {
	events []event
	last   time.Time // when tick was called
}

type event struct {
	time time.Time
	text string
}

const maxEvents = 30

// add notes an event. If it repeats itself, only the first time counts.
func (h *history) add(now time.Time, text string) {
	if n := len(h.events); n > 0 && h.events[n-1].text == text {
		return
	} else if n == maxEvents {
		h.events = h.events[1:]
	}
	h.events = append(h.events, event{now, text})
}

// tick has to be called all the time. It notices when the computer was asleep.
func (h *history) tick(now time.Time) {
	// The clock for durations may stand still during sleep. Round leaves only the one on the wall.
	pause := now.Round(0).Sub(h.last.Round(0))
	if !h.last.IsZero() && pause > 3*time.Second {
		h.add(now, fmt.Sprintf("went on after a pause of %v", pause.Round(time.Second)))
	}
	h.last = now
}

func (h *history) print(w io.Writer) {
	for _, e := range h.events {
		fmt.Fprintf(w, "  %s %s\n", e.time.Format("15:04:05.000"), e.text)
	}
}
