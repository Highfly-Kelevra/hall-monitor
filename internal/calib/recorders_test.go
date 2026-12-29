package calib

import (
	"math"
	"testing"

	"github.com/Highfly-Kelevra/hall-monitor/internal/pad"
)

// feed gives a recorder the same reading several times and returns its last answer.
func feed(r recorder, s pad.State, times int) (done float64, hint string) {
	for range times {
		done, hint = r.add(s)
	}
	return done, hint
}

// flawless returns the profile of a controller without faults.
func flawless() *Profile { return NewSession("").Profile() }

func TestRestNeedsAControllerThatReports(t *testing.T) {
	// In the desktop mode of a handheld, the sticks are always at zero.
	r := &restRecorder{}
	if done, hint := feed(r, pad.State{}, 10*Rate); done != 0 || hint != "" {
		t.Fatalf("got %.2f and %q although no stick has ever moved", done, hint)
	}
	if done, hint := feed(r, pad.State{Left: pad.Vec{Y: -0.9}}, 10); done != 0 || hint != "Now the right stick." {
		t.Errorf("got %.2f and %q after the left stick has moved", done, hint)
	}
	if done, _ := feed(r, pad.State{}, 5*Rate); done != 0 {
		t.Errorf("got %.2f although the right stick has not moved", done)
	}
	if done, hint := r.add(pad.State{Right: pad.Vec{X: 0.9}}); done != 0 || hint != "Let go of the sticks." {
		t.Errorf("got %.2f and %q while the right stick is moved", done, hint)
	}
	off := pad.State{Left: pad.Vec{X: -0.1, Y: -0.06}, Right: pad.Vec{X: -0.1}}
	if done, _ := feed(r, off, 3*Rate); done < 1 {
		t.Fatalf("done is %.2f after three seconds", done)
	}
	profile := flawless()
	if r.save(profile); profile.Left.Center.Sub(off.Left).Len() > 1e-9 || profile.Right.Center.Sub(off.Right).Len() > 1e-9 {
		t.Errorf("the centers are %+v and %+v", profile.Left.Center, profile.Right.Center)
	}
}

func TestRestStartsAgainWhenSomethingIsTouched(t *testing.T) {
	r := &restRecorder{}
	r.add(pad.State{Left: pad.Vec{X: 1}, Right: pad.Vec{X: 1}})
	if done, _ := feed(r, pad.State{}, 2*Rate); done < 0.6 || done >= 1 {
		t.Fatalf("done is %.2f after two of three seconds", done)
	}
	for hint, touched := range map[string]pad.State{
		"Let go of the sticks.":   {Right: pad.Vec{X: 0.2}},
		"Let go of the triggers.": {LeftTrigger: 0.2},
	} {
		feed(r, pad.State{}, Rate)
		if done, got := r.add(touched); done != 0 || got != hint {
			t.Errorf("got %.2f and %q, want 0 and %q", done, got, hint)
		}
	}
	if _, hint := r.add(pad.State{Left: pad.Vec{Y: 0.8}}); hint == "" {
		t.Error("a stick that is held still counts as untouched")
	}
}

func TestPullNeedsUntouchedSticks(t *testing.T) {
	r := &pullRecorder{trigger: left, profile: flawless()}
	feed(r, pad.State{LeftTrigger: 1}, 10)
	feed(r, pad.State{}, 10)
	if done, hint := r.add(pad.State{LeftTrigger: 1, Left: pad.Vec{X: 0.9}}); done != 0 || hint == "" {
		t.Errorf("got %.2f and %q although the stick is touched", done, hint)
	}
	if _, hint := r.add(pad.State{RightTrigger: 1}); hint != "Let go of the right trigger." {
		t.Errorf("got %q although the wrong trigger is pulled", hint)
	}
}

func TestPullAcceptsTriggersThatAreSwitches(t *testing.T) {
	profile := flawless()
	r := &pullRecorder{trigger: right, profile: profile}
	pushed := pad.State{RightTrigger: 1, Right: pad.Vec{Y: 0.2}}
	for pull := 1; pull <= 2*pulls; pull++ {
		feed(r, pushed, perLevel)
		done, hint := feed(r, pad.State{}, perLevel)
		switch {
		case pull < pulls && (done >= 1 || hint != ""):
			t.Fatalf("pull %d: got %.2f and %q", pull, done, hint)
		case pull >= pulls && pull < 2*pulls && (done >= 1 || hint == ""):
			t.Fatalf("pull %d: doesn't ask for slower pulls", pull)
		case pull == 2*pulls && done < 1:
			t.Fatal("never finishes")
		}
	}
	r.save(profile)
	if got := profile.Right.Near.shift(0.5); math.Abs(got.Y-0.1) > 1e-9 {
		t.Errorf("the gap is not filled with a straight line: %+v", got)
	}
}

func TestCircleIgnoresTremblingAndSlips(t *testing.T) {
	profile := flawless()
	r := &circleRecorder{side: left, profile: profile}

	// Exactly between two sectors, the noise decides which one it is.
	between := 2.5 * 2 * math.Pi / sectors
	for i := range 1000 {
		r.add(pad.State{Left: pad.Polar(between+0.01*float64(i%2*2-1), 1)})
	}
	if n := r.ring(); n[2] != 1 || n[3] != 1 {
		t.Fatalf("trembling counts as %d and %d rounds", n[2], n[3])
	}

	r = &circleRecorder{side: left, profile: profile}
	var done float64
	for round := range rounds {
		for degree := range 360 {
			length := 0.8
			if round == 1 && degree < 90 {
				length = 0.55 // the thumb slips
			}
			done, _ = r.add(pad.State{Left: pad.Polar(float64(degree)*math.Pi/180, length)})
		}
	}
	if done < 1 {
		t.Fatalf("not finished after %d rounds: %.2f", rounds, done)
	}
	r.save(profile)
	for i, distance := range profile.Left.Rim {
		if math.Abs(distance-0.8) > 1e-9 {
			t.Errorf("sector %d: the rim is at %.2f instead of 0.8", i, distance)
		}
	}
	if profile.Left.PulledRim != profile.Left.Rim {
		t.Error("without its own measurement, the pulled rim must be the normal one")
	}
}

func TestCircleFillsDirectionsThatNeverCome(t *testing.T) {
	profile := flawless()
	r := &circleRecorder{side: left, profile: profile}
	circle := func(skipped int) (done float64) {
		for i := range sectors {
			if i >= skipped {
				done, _ = r.add(pad.State{Left: pad.Polar(2*math.Pi*float64(i)/sectors, 0.6+0.4*float64(i)/sectors)})
			}
		}
		return done
	}
	for range 4 * rounds {
		if circle(sectors/3) >= 1 {
			t.Fatal("finished although a third of the directions is missing")
		}
	}

	r = &circleRecorder{side: left, profile: profile}
	n := 0
	for circle(3) < 1 {
		if n++; n > 4*rounds {
			t.Fatal("never finishes")
		}
	}
	r.save(profile)
	// The gap lies between the last sector and the fourth one.
	last, fourth := profile.Left.Rim[sectors-1], profile.Left.Rim[3]
	for i, part := range []float64{0.25, 0.5, 0.75} {
		if want := last*(1-part) + fourth*part; math.Abs(profile.Left.Rim[i]-want) > 1e-9 {
			t.Errorf("sector %d: got %.3f, want %.3f", i, profile.Left.Rim[i], want)
		}
	}
}

func TestCircleWatchesTheTrigger(t *testing.T) {
	rim := pad.State{Right: pad.Vec{X: 1}}
	pulled := pad.State{Right: pad.Vec{X: 1}, RightTrigger: 1}
	for _, test := range []struct {
		held  bool
		state pad.State
		want  string
	}{
		{false, rim, ""},
		{false, pulled, "Let go of the right trigger."},
		{true, pulled, ""},
		{true, rim, "Pull the right trigger all the way and keep it there."},
	} {
		r := &circleRecorder{side: right, held: test.held, profile: flawless()}
		if done, hint := r.add(test.state); hint != test.want || (done > 0) != (hint == "") {
			t.Errorf("held=%v: got %.3f and %q, want %q", test.held, done, hint, test.want)
		}
	}
}

func TestSettings(t *testing.T) {
	diagonal := math.Sqrt2 / 2
	for _, test := range []struct {
		name     string
		settings Settings
		in, want pad.Vec
	}{
		{"nothing to do", Settings{Edge: 1}, pad.Vec{X: 0.5}, pad.Vec{X: 0.5}},
		{"inside the deadzone", Settings{Deadzone: 0.1, Edge: 1}, pad.Vec{Y: 0.1}, pad.Vec{}},
		{"no jump behind the deadzone", Settings{Deadzone: 0.1, Edge: 1}, pad.Vec{Y: 0.19}, pad.Vec{Y: 0.1}},
		{"full tilt at the edge", Settings{Edge: 0.9}, pad.Vec{X: -0.9}, pad.Vec{X: -1}},
		{"never more than full tilt", Settings{Edge: 0.9}, pad.Vec{X: 1.3}, pad.Vec{X: 1}},
		{"round diagonals", Settings{Edge: 1}, pad.Polar(math.Pi/4, 1), pad.Vec{X: diagonal, Y: diagonal}},
		{"square diagonals", Settings{Edge: 1, Diagonals: 1}, pad.Polar(math.Pi/4, 1), pad.Vec{X: 1, Y: 1}},
		{"a square has the same axes", Settings{Edge: 1, Diagonals: 1}, pad.Vec{Y: 1}, pad.Vec{Y: 1}},
	} {
		if got := test.settings.shape(test.in); got.Sub(test.want).Len() > 1e-9 {
			t.Errorf("%s: got %+v, want %+v", test.name, got, test.want)
		}
	}
}

func TestSettingsRange(t *testing.T) {
	for _, noise := range []float64{0, 0.01, 1} {
		if s := DefaultSettings(noise); !s.Valid() {
			t.Errorf("the default for noise %.2f is invalid: %+v", noise, s)
		}
	}
	for _, s := range []Settings{
		{Deadzone: -0.1, Edge: 1}, {Deadzone: 0.6, Edge: 1},
		{Edge: 0.4}, {Edge: 1.1},
		{Edge: 1, Diagonals: -0.1}, {Edge: 1, Diagonals: 1.1},
		{Deadzone: math.NaN(), Edge: 1},
	} {
		if s.Valid() {
			t.Errorf("%+v counts as valid", s)
		}
	}
}
