package calib

import (
	"strings"
	"testing"

	"github.com/Highfly-Kelevra/hall-monitor/internal/pad"
)

// watch passes the same reading on for some seconds, and returns the notes about it.
func watch(w *RestWatch, raw, corrected pad.State, seconds float64) (notes []string) {
	for range int(seconds * Rate) {
		if note := w.Add(raw, corrected); note != "" {
			notes = append(notes, note)
		}
	}
	return notes
}

func TestRestWatch(t *testing.T) {
	var fine pad.State
	off := pad.State{Left: pad.Vec{X: -0.102, Y: -0.057}}
	seen := pad.State{Left: pad.Vec{X: -0.076, Y: -0.043}}

	w := &RestWatch{}
	if notes := watch(w, fine, fine, 60); w.IsOff() || notes != nil {
		t.Errorf("complains although all is fine: %q", notes)
	}
	if notes := watch(w, off, seen, 4.9); w.IsOff() || notes != nil {
		t.Errorf("complains although somebody may still touch the stick: %q", notes)
	}
	notes := watch(w, off, seen, 60)
	if !w.IsOff() || len(notes) != 1 || !strings.Contains(notes[0], "left stick rests at (-0.102, -0.057)") {
		t.Errorf("one minute later, the notes are %q", notes)
	}

	// While somebody plays, there is nothing new to know.
	if notes := watch(w, pad.State{Left: pad.Vec{X: 1}}, pad.State{Left: pad.Vec{X: 1}}, 60); !w.IsOff() || notes != nil {
		t.Errorf("forgets it during the game: %q", notes)
	}
	if notes := watch(w, fine, fine, 6); w.IsOff() || len(notes) != 1 {
		t.Errorf("complains although the stick is in its center again: %q", notes)
	}
}

func TestRestWatchIgnoresThumbs(t *testing.T) {
	for name, reading := range map[string]func(i int) pad.State{
		"the stick is at its edge": func(int) pad.State {
			return pad.State{Right: pad.Vec{Y: 1}}
		},
		"a thumb holds the stick": func(i int) pad.State {
			return pad.State{Right: pad.Vec{X: 0.15 + 0.03*float64(i/Rate%2)}}
		},
		"a trigger is pulled": func(int) pad.State {
			return pad.State{Right: pad.Vec{X: 0.1}, LeftTrigger: 0.5}
		},
	} {
		w := &RestWatch{}
		for i := range 60 * Rate {
			if s := reading(i); w.Add(s, s) != "" || w.IsOff() {
				t.Errorf("complains although %s", name)
				break
			}
		}
	}
}

func TestRestWatchAtTheEdgeOfTheDeadzone(t *testing.T) {
	w := &RestWatch{}
	raw := pad.State{Left: pad.Vec{X: 0.03}, Right: pad.Vec{X: 0.03}}
	notes := 0
	for i := range 60 * Rate {
		var corrected pad.State
		if i%2 == 0 {
			corrected.Left.X = 0.001
		}
		if w.Add(raw, corrected) != "" {
			notes++
		}
	}
	if notes != 0 {
		t.Errorf("changes its mind %d times", notes)
	}

	// Both sticks can be off at the same time.
	if notes := watch(w, raw, raw, 11); len(notes) != 2 {
		t.Errorf("the notes are %q", notes)
	}
	if watch(w, raw, pad.State{Right: raw.Right}, 11); !w.IsOff() {
		t.Error("forgets the right stick as soon as the left one is fine")
	}
}
