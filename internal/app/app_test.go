package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Highfly-Kelevra/hall-monitor/internal/calib"
	"github.com/Highfly-Kelevra/hall-monitor/internal/demo"
	"github.com/Highfly-Kelevra/hall-monitor/internal/pad"
)

// console is a simulated computer with one controller. It is the driver, the controller and the
// virtual controller at the same time.
type console struct {
	*demo.Controller
	findError    error
	readError    error
	replaceError error
	second       pad.Source // another controller
	visible      error      // why games still see the original
	starting     int        // how often the virtual controller isn't ready yet
	deadzone     float64    // that another program has for the sticks

	open    bool // the program uses the controller
	hidden  bool // other programs can't open it
	reveals int  // how often it was revealed
	plugs   int  // how often a virtual controller was created
	plays   bool // games see the virtual controller
	seen    pad.State
}

func (c *console) Find() ([]pad.Source, error) {
	if c.findError != nil || c.readError != nil {
		return nil, c.findError
	}
	c.open = true
	if c.second != nil {
		return []pad.Source{c.second, c}, nil
	}
	return []pad.Source{c}, nil
}

func (c *console) Read() (pad.State, error) {
	if c.readError != nil {
		return pad.State{}, c.readError
	}
	s, err := c.Controller.Read()
	for _, stick := range []*pad.Vec{&s.Left, &s.Right} {
		if stick.Len() < c.deadzone {
			*stick = pad.Vec{}
		}
	}
	return s, err
}

func (c *console) Close() error {
	c.open = false
	return nil
}

func (c *console) Replace(pad.Source) (pad.Sink, error) {
	if c.replaceError != nil {
		return nil, c.replaceError
	}
	c.hidden = c.visible == nil
	c.plays = true
	c.plugs++
	return game{c}, nil
}

func (c *console) Reveal() error {
	c.hidden = false
	c.reveals++
	return nil
}

func (c *console) Diagnose(w io.Writer) { fmt.Fprint(w, "all fine") }

// game is the side of the virtual controller.
type game struct{ *console }

func (g game) Write(s pad.State) error {
	if g.starting > 0 {
		g.starting--
		return pad.ErrStarting
	}
	g.seen = s
	return nil
}

func (g game) Visible() error { return g.visible }

func (g game) Close() error {
	g.plays = false
	return nil
}

// setup returns an App together with a function that lets time pass.
func setup(t *testing.T) (*App, *console, func(time.Duration)) {
	c := &console{Controller: demo.New()}
	a := New(c, Store{t.TempDir()})
	return a, c, timeFor(a)
}

func timeFor(a *App) func(time.Duration) {
	now := time.Now()
	return func(d time.Duration) {
		for range int(d * calib.Rate / time.Second) {
			now = now.Add(time.Second / calib.Rate)
			a.step(now)
		}
	}
}

// calibrate goes through a whole calibration.
func calibrate(t *testing.T, a *App, c *console, pass func(time.Duration)) {
	t.Helper()
	a.Calibrate()
	for range 1000 {
		progress := a.Status().Calibration
		if progress == nil {
			c.Do("")
			return
		}
		c.Do(progress.Task)
		pass(100 * time.Millisecond)
	}
	t.Fatal("the calibration never ends")
}

func TestGamesSeeCorrectedSticks(t *testing.T) {
	a, c, pass := setup(t)
	pass(time.Second)
	if s := a.Status(); s.Controller == "" || s.Settings != nil || s.Raw != s.Corrected {
		t.Fatalf("before the calibration: %+v", s)
	}

	calibrate(t, a, c, pass)
	pass(time.Second)
	s := a.Status()
	if s.Calibrated == nil || s.Settings == nil || !s.Active || s.Problem != nil {
		t.Fatalf("after the calibration: %+v", s)
	}
	if !c.plays || !c.hidden || c.seen != s.Corrected || c.seen.Left.Len() < 0.995 {
		t.Errorf("games see %+v, corrected is %+v", c.seen, s.Corrected)
	}

	a.Correct(false)
	pass(time.Second)
	if s := a.Status(); s.Active || c.plays || c.hidden {
		t.Errorf("without correction: %+v", s)
	}

	a.Correct(true)
	pass(time.Second)
	if s := a.Status(); !s.Active || !c.plays || !c.hidden {
		t.Errorf("with correction again: %+v", s)
	}
}

func TestCorrectionContinuesAfterTheNextStart(t *testing.T) {
	a, c, pass := setup(t)
	pass(time.Second)
	calibrate(t, a, c, pass)
	pass(time.Second)

	// The computer restarts. The controller stays hidden.
	c.plays, c.open = false, false
	a = New(c, a.store)
	pass = timeFor(a)
	pass(time.Second)
	if s := a.Status(); !s.Wanted || !s.Active || !c.plays || !c.hidden {
		t.Errorf("the correction doesn't continue: %+v", s)
	}
	a.Correct(false)
	if New(c, a.store).Status().Wanted {
		t.Error("the next start doesn't know that the correction was switched off")
	}
}

func TestControllerStaysHiddenWhileItIsAway(t *testing.T) {
	a, c, pass := setup(t)
	pass(time.Second)
	calibrate(t, a, c, pass)
	pass(time.Second)

	c.readError = errors.New("the computer sleeps")
	pass(time.Second / calib.Rate)
	if c.open || c.plays || a.Status().Controller != "" {
		t.Error("the controller is still in use although it is gone")
	}
	pass(5 * time.Second)
	if !c.hidden {
		t.Error("other programs could open the controller before this one when it is back")
	}
	c.readError = nil
	pass(2 * time.Second)
	if !c.open || !c.plays {
		t.Error("doesn't continue after the controller is back")
	}
}

func TestEndRevealsTheController(t *testing.T) {
	a, c, pass := setup(t)
	pass(time.Second)
	calibrate(t, a, c, pass)
	pass(time.Second)
	ctx, stop := context.WithCancel(t.Context())
	stop()
	a.Run(ctx)
	if c.open || c.plays || c.hidden {
		t.Errorf("not everything is as it was before: %+v", c)
	}

	// After a crash, the controller can be hidden although nobody wants that anymore. So it is also
	// revealed at the start, but not if the correction continues.
	for correct, want := range map[bool]int{true: 1, false: 2} {
		a.Correct(correct)
		c.reveals = 0
		New(c, a.store).Run(ctx)
		if c.reveals != want {
			t.Errorf("with correction %v: revealed %d times instead of %d", correct, c.reveals, want)
		}
	}
}

// When the controller gets hidden for the first time, it restarts and is gone for a moment.
func TestRestartOfTheController(t *testing.T) {
	a, c, pass := setup(t)
	pass(time.Second)
	c.replaceError = pad.ErrRestarting
	c.hidden = true
	calibrate(t, a, c, pass)
	pass(time.Second / calib.Rate)
	if p := a.Status().Problem; p == nil || !strings.Contains(p.Text, "restarts") || !c.hidden {
		t.Errorf("got %+v, and the controller is hidden: %v", p, c.hidden)
	}
	c.readError = errors.New("gone")
	pass(time.Second / 2)
	c.readError, c.replaceError = nil, nil
	pass(2 * time.Second)
	if s := a.Status(); !s.Active || s.Problem != nil {
		t.Errorf("doesn't continue after the restart: %+v", s)
	}
}

func TestGamesNeedAtLeastTheOriginal(t *testing.T) {
	a, c, pass := setup(t)
	pass(time.Second)
	c.hidden = true // from the last time, when everything still worked
	c.replaceError = pad.ErrNoViGEm
	calibrate(t, a, c, pass)
	pass(3 * time.Second)
	if !c.hidden {
		t.Error("gives up too early, the next attempt may already work")
	}
	pass(5 * time.Second)
	if c.hidden {
		t.Error("games see no controller at all")
	}
}

// After sleeping, Windows needs some time to set up a virtual controller.
func TestSlowStart(t *testing.T) {
	a, c, pass := setup(t)
	pass(time.Second)
	c.starting = 4 * calib.Rate
	calibrate(t, a, c, pass)
	pass(time.Second)
	if s := a.Status(); s.Active || s.Problem != nil {
		t.Errorf("games don't see the controller yet, but the page shows %+v", s)
	}
	pass(4 * time.Second)
	if s := a.Status(); !s.Active || s.Problem != nil || c.seen != s.Corrected {
		t.Errorf("games see %+v, and the page shows %+v", c.seen, s)
	}
	if c.plugs != 1 {
		t.Errorf("created %d virtual controllers instead of waiting for one", c.plugs)
	}
	var report strings.Builder
	a.Diagnose(&report)
	if !strings.Contains(report.String(), "after 4s") {
		t.Errorf("the diagnosis doesn't tell how long it has taken:\n%s", &report)
	}
}

// other is a controller of another model.
type other struct {
	*demo.Controller
	id   string
	open bool
}

func (o *other) ID() string { return o.id }

func (o *other) Close() error {
	o.open = false
	return nil
}

func TestSeveralControllers(t *testing.T) {
	a, c, pass := setup(t)
	second := &other{demo.New(), "other", true}
	c.second = second
	pass(time.Second)
	if p := a.Status().Problem; p == nil || !strings.Contains(p.Text, "More than one") || c.open || second.open {
		t.Errorf("got %+v although nobody knows which one is meant", p)
	}

	c.second = nil
	pass(2 * time.Second)
	calibrate(t, a, c, pass)
	a = New(c, a.store)
	c.second, second.open = second, true
	timeFor(a)(time.Second)
	if s := a.Status(); s.Calibrated == nil || s.Problem != nil || !c.open || second.open {
		t.Errorf("doesn't take the calibrated controller: %+v", s)
	}
}

func TestNewCalibrationKeepsMattersOfTaste(t *testing.T) {
	a, c, pass := setup(t)
	if a.Adjust(calib.Settings{Edge: 1}) == nil {
		t.Error("accepts settings without a profile")
	}
	pass(time.Second)
	calibrate(t, a, c, pass)
	before := *a.Status().Settings

	if err := a.Adjust(calib.Settings{Deadzone: 0.2, Edge: 0.9, Diagonals: 0.3}); err != nil {
		t.Fatal(err)
	}
	if a.Adjust(calib.Settings{Edge: 2}) == nil {
		t.Error("accepts impossible settings")
	}
	calibrate(t, a, c, pass)
	want := calib.Settings{Deadzone: before.Deadzone, Edge: 0.9, Diagonals: 0.3}
	if got := *a.Status().Settings; got.Edge != want.Edge || got.Diagonals != want.Diagonals || got.Deadzone > 0.1 {
		t.Errorf("got %+v, want about %+v", got, want)
	}
}

// If another program had a deadzone during the calibration, the result only fits as long as it stays.
func TestTheSticksRestSomewhereElse(t *testing.T) {
	a, c, pass := setup(t)
	pass(time.Second)
	c.deadzone = 0.1
	calibrate(t, a, c, pass)
	c.Do(calib.TaskRest)
	pass(20 * time.Second)
	if p := a.Status().Problem; p != nil {
		t.Errorf("all is fine, but the page shows %+v", p)
	}

	c.deadzone = 0
	pass(11 * time.Second)
	if p := a.Status().Problem; p == nil || !strings.Contains(p.Text, "calibrate again") {
		t.Errorf("the sticks are off their center, but the page shows %+v", p)
	}
	c.readError = errors.New("unplugged")
	pass(time.Second)
	c.readError = nil
	pass(time.Second)
	if s := a.Status(); s.Controller == "" || s.Problem != nil {
		t.Errorf("the controller is back, but the page already shows %+v", s.Problem)
	}
	pass(11 * time.Second)
	var report strings.Builder
	a.Diagnose(&report)
	if !strings.Contains(report.String(), "the untouched left stick rests at (0.03") {
		t.Errorf("the diagnosis doesn't tell where the stick rests:\n%s", &report)
	}
	a.Calibrate()
	if p := a.Status().Problem; p != nil {
		t.Errorf("the user is calibrating again, but the page still shows %+v", p)
	}
	c.Do("")
	pass(time.Second)
	calibrate(t, a, c, pass)
	if p := a.Status().Problem; p != nil {
		t.Errorf("right after the new calibration, the page shows %+v", p)
	}
	c.Do(calib.TaskRest)
	pass(20 * time.Second)
	if p := a.Status().Problem; p != nil {
		t.Errorf("after the new calibration, the page shows %+v", p)
	}
}

func TestSkipAndCancel(t *testing.T) {
	a, _, pass := setup(t)
	a.Calibrate()
	if a.Status().Calibration != nil {
		t.Error("calibrates without a controller")
	}
	pass(time.Second)

	a.Calibrate()
	a.Skip()
	if step := a.Status().Calibration.Step; step != 2 {
		t.Errorf("step %d after skipping one", step)
	}
	a.Cancel()
	if s := a.Status(); s.Calibration != nil || s.Calibrated != nil {
		t.Errorf("after canceling: %+v", s)
	}

	a.Calibrate()
	for a.Status().Calibration != nil {
		a.Skip()
	}
	if a.Status().Calibrated == nil {
		t.Error("no profile after skipping everything")
	}
}

func TestProblemsAreExplained(t *testing.T) {
	a, c, pass := setup(t)
	for _, test := range []struct {
		err  error
		want string
	}{
		{pad.ErrNoController, "No controller"},
		{errors.New("strange"), "strange"},
	} {
		c.findError = test.err
		pass(2 * time.Second)
		if p := a.Status().Problem; p == nil || !strings.Contains(p.Text, test.want) {
			t.Errorf("%v: got %+v", test.err, p)
		}
	}

	c.findError = nil
	pass(2 * time.Second)
	if p := a.Status().Problem; p != nil {
		t.Errorf("the problem is solved, but the page still shows %+v", p)
	}
	for _, test := range []struct {
		err  error
		link string
	}{
		{pad.ErrNoViGEm, "releases"},
		{pad.ErrNoUinput, "#linux"},
	} {
		c.replaceError = test.err
		for a.Calibrate(); a.Status().Calibration != nil; {
			a.Skip()
		}
		pass(2 * time.Second)
		if p := a.Status().Problem; p == nil || !strings.Contains(p.Link, test.link) {
			t.Errorf("%v: got %+v", test.err, p)
		}
	}

	// As soon as the driver is installed, the correction starts by itself.
	c.replaceError = nil
	pass(2 * time.Second)
	if p := a.Status().Problem; !c.plays || p != nil {
		t.Errorf("the correction works, but the page shows %+v", p)
	}
}

func TestVisibleOriginal(t *testing.T) {
	a, c, pass := setup(t)
	pass(time.Second)
	calibrate(t, a, c, pass)
	pass(time.Second)
	for _, test := range []struct {
		err        error
		want, link string
	}{
		{pad.ErrNoHidHide, "setup", "releases"},
		{pad.ErrHidHideBusy, "window", ""},
		{pad.ErrStillOpen, "Restart", ""},
		{pad.ErrSteamDriver, "in Steam", ""},
		{errors.New("strange"), "strange", ""},
		{errors.New("Wrong parameter."), "Wrong parameter.", ""}, // like Windows says it
	} {
		c.visible = test.err
		p := a.Status().Problem
		if p == nil || !strings.Contains(p.Text, test.want) || !strings.Contains(p.Link, test.link) {
			t.Fatalf("%v: got %+v", test.err, p)
		}
		if strings.HasSuffix(p.Text, "..") {
			t.Errorf("%q ends with two dots", p.Text)
		}
		if test.link == "" && p.Link != "" {
			t.Errorf("%v: the link %s doesn't help", test.err, p.Link)
		}
		var report strings.Builder
		a.Diagnose(&report)
		if !strings.Contains(report.String(), p.Text) {
			t.Errorf("the page shows %q, but the diagnosis is %q", p.Text, &report)
		}
	}
}

func TestDiagnosis(t *testing.T) {
	a, _, _ := setup(t)
	var report strings.Builder
	a.Diagnose(&report)
	if got := report.String(); !strings.Contains(got, "all fine") || !strings.Contains(got, "wanted true") {
		t.Errorf("the diagnosis is %q", got)
	}
}

// The diagnosis shows how long everything takes, for example after sleeping.
func TestHistory(t *testing.T) {
	c := &console{Controller: demo.New()}
	a := New(c, Store{t.TempDir()})
	now := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	pass := func(d time.Duration) {
		for range int(d * calib.Rate / time.Second) {
			now = now.Add(time.Second / calib.Rate)
			a.step(now)
		}
	}
	pass(time.Second)
	calibrate(t, a, c, pass)
	now = time.Date(2026, 1, 2, 11, 0, 0, 0, time.UTC)
	c.readError = errors.New("unplugged")
	c.findError = pad.ErrNoController
	pass(3 * time.Second)
	c.findError = errors.New("not ready yet")
	pass(2 * time.Second)
	c.readError, c.findError = nil, nil
	pass(5 * time.Second)

	var report strings.Builder
	a.Diagnose(&report)
	rest := report.String()
	for _, want := range []string{
		"10:00:00", "found the controller",
		"10:0", "games see the corrected controller",
		"11:00:00", "a pause of",
		"11:00:00", "lost the controller: unplugged",
		"11:00:00", "no controller found",
		"11:00:03", "not ready yet",
		"11:00:05", "found the controller",
		"11:00:05", "games see the corrected controller",
	} {
		_, after, ok := strings.Cut(rest, want)
		if !ok {
			t.Fatalf("%q is missing or in the wrong place:\n%s", want, &report)
		}
		rest = after
	}
	if n := strings.Count(report.String(), "lost"); n != 1 {
		t.Errorf("the controller was lost once, not %d times:\n%s", n, &report)
	}
}

func TestLongHistory(t *testing.T) {
	a, c, pass := setup(t)
	for range 100 {
		c.readError = nil
		pass(2 * time.Second)
		c.readError = errors.New("unplugged")
		pass(2 * time.Second)
	}
	var report strings.Builder
	a.Diagnose(&report)
	if n := strings.Count(report.String(), "\n"); n < 20 || n > 60 {
		t.Errorf("the diagnosis has %d lines", n)
	}
}

func TestSwitchThatCantBeSaved(t *testing.T) {
	c := &console{Controller: demo.New()}
	file := filepath.Join(t.TempDir(), "file")
	os.WriteFile(file, nil, 0o644)
	a := New(c, Store{file}) // a file can't contain other files
	a.Correct(false)
	if s := a.Status(); !s.Wanted || s.Problem == nil {
		t.Errorf("the page doesn't show the problem: %+v", s)
	}
}

func TestDamagedProfiles(t *testing.T) {
	store := Store{t.TempDir()}
	if p, err := store.Load("new"); p != nil || err != nil {
		t.Errorf("got %v and %v for a new controller", p, err)
	}
	for name, content := range map[string]string{
		"broken": "{", "empty": "{}",
	} {
		os.WriteFile(filepath.Join(store.Folder, name+".json"), []byte(content), 0o644)
		if p, err := store.Load(name); p != nil || err == nil {
			t.Errorf("%s: got %v and %v", name, p, err)
		}
	}
}
