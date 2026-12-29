package calib_test

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"

	"github.com/Highfly-Kelevra/hall-monitor/internal/calib"
	"github.com/Highfly-Kelevra/hall-monitor/internal/demo"
	"github.com/Highfly-Kelevra/hall-monitor/internal/pad"
)

// calibrate runs a whole session with the simulated controller.
func calibrate(t *testing.T) (*demo.Controller, *calib.Profile) {
	t.Helper()
	controller := demo.New()
	session := calib.NewSession("demo")
	for range 2 * 60 * calib.Rate {
		if session.Finished() {
			controller.Do("")
			return controller, session.Profile()
		}
		controller.Do(session.Progress().Task)
		session.Add(read(t, controller))
	}
	t.Fatalf("not finished after two minutes, stuck at %+v", session.Progress())
	return nil, nil
}

func read(t *testing.T, controller *demo.Controller) pad.State {
	t.Helper()
	state, err := controller.Read()
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func TestCalibrationCorrectsEveryFault(t *testing.T) {
	controller, profile := calibrate(t)

	for range 60 * calib.Rate {
		raw := read(t, controller)
		thumbs, corrected := controller.Thumbs, profile.Correct(raw)
		for _, stick := range []struct {
			name           string
			want, got, raw pad.Vec
		}{
			{"left", thumbs.Left, corrected.Left, raw.Left},
			{"right", thumbs.Right, corrected.Right, raw.Right},
		} {
			// The thumbs keep both sticks at the rim, so nothing less than full tilt will do.
			if length := stick.got.Len(); length < 0.995 || length > 1.000001 {
				t.Fatalf("%s stick: tilt is %.3f instead of 1, reported %+v with triggers %.2f and %.2f",
					stick.name, length, stick.raw, raw.LeftTrigger, raw.RightTrigger)
			}
			off := math.Abs(math.Remainder(stick.got.Angle()-stick.want.Angle(), 2*math.Pi))
			if off > 4*math.Pi/180 {
				t.Fatalf("%s stick: direction is off by %.1f degrees", stick.name, off*180/math.Pi)
			}
		}
	}
}

func TestTriggersDontMoveRestingSticks(t *testing.T) {
	controller, profile := calibrate(t)

	for _, task := range []calib.Task{calib.TaskRest, calib.TaskLeftPull, calib.TaskRightPull} {
		controller.Do(task)
		for i := range 5 * calib.Rate {
			raw := read(t, controller)
			if task == calib.TaskRest && i < 2*calib.Rate {
				continue // at first, the thumbs still move the sticks
			}
			corrected := profile.Correct(raw)
			if corrected.Left != (pad.Vec{}) || corrected.Right != (pad.Vec{}) {
				t.Fatalf("%s: sticks move to %+v and %+v", task, corrected.Left, corrected.Right)
			}
			if corrected.LeftTrigger != raw.LeftTrigger || corrected.RightTrigger != raw.RightTrigger {
				t.Fatalf("%s: the triggers were changed", task)
			}
		}
	}
}

func TestSkippedStepsChangeNothing(t *testing.T) {
	session := calib.NewSession("demo")
	steps := session.Progress().Steps
	for range steps {
		if session.Finished() {
			t.Fatal("finished too early")
		}
		session.Skip()
	}
	if !session.Finished() || session.Progress() != nil {
		t.Fatal("not finished after skipping every step")
	}

	profile := session.Profile()
	profile.Settings = calib.Settings{Deadzone: 0, Edge: 1}
	want := pad.State{
		Left: pad.Vec{X: 0.3, Y: -0.4}, Right: pad.Vec{X: -0.6, Y: 0.1},
		LeftTrigger: 0.5, RightTrigger: 1, Buttons: pad.A | pad.Guide,
	}
	got := profile.Correct(want)
	if got.Left.Sub(want.Left).Len() > 1e-9 || got.Right.Sub(want.Right).Len() > 1e-9 {
		t.Errorf("sticks changed: got %+v, want %+v", got, want)
	}
	got.Left, got.Right = want.Left, want.Right
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestProfileSurvivesSaving(t *testing.T) {
	_, profile := calibrate(t)
	data, err := json.Marshal(profile)
	if err != nil {
		t.Fatal(err)
	}
	var loaded calib.Profile
	if err := json.Unmarshal(data, &loaded); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(*profile, loaded) {
		t.Error("the loaded profile is not the saved one")
	}
}
