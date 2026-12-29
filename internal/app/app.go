// Package app connects the controller, the calibration and the correction.
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/Highfly-Kelevra/hall-monitor/internal/calib"
	"github.com/Highfly-Kelevra/hall-monitor/internal/pad"
)

const (
	// lookAgainAfter is the pause before the next attempt to find a controller. After sleeping,
	// everybody waits for it.
	lookAgainAfter = time.Second / 4
	// retryAfter is the pause before the next attempt to replace a controller.
	retryAfter = time.Second
	// patience is how long these attempts may fail until games get the original back.
	patience = 5 * time.Second
)

// App reads the controller, corrects the sticks and passes them on to the games.
//
// Run does all the work. The other methods tell it what to do and can be called at any time.
type App struct {
	driver pad.Driver
	store  Store

	mutex   sync.Mutex
	source  pad.Source // nil without a controller
	sink    pad.Sink   // nil without a virtual controller
	playing bool       // games see the virtual controller
	session *calib.Session
	profile *calib.Profile // nil before the first calibration
	wish    Wish
	problem error
	next    time.Time // of the next attempt
	plugged time.Time // when the virtual controller was created
	failing time.Time // since when that doesn't work, or zero
	rest    calib.RestWatch
	history history

	raw       pad.State
	corrected pad.State
}

// New returns an App that has not started yet. It continues with what the user wanted the last
// time.
func New(driver pad.Driver, store Store) *App {
	a := &App{driver: driver, store: store, wish: store.LoadWish()}
	a.history.add(time.Now(), "started")
	return a
}

// Run works until the context ends. Then it leaves everything as it was before.
func (a *App) Run(ctx context.Context) {
	if !a.wish.Correct {
		a.driver.Reveal() // in case the last end was not a normal one
	}
	ticker := time.NewTicker(time.Second / calib.Rate)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			a.mutex.Lock()
			defer a.mutex.Unlock()
			a.disconnect()
			a.driver.Reveal()
			return
		case <-ticker.C:
			a.step(time.Now())
		}
	}
}

// step handles one reading.
func (a *App) step(now time.Time) {
	a.mutex.Lock()
	defer a.mutex.Unlock()

	a.history.tick(now)
	if a.source == nil {
		if now.Before(a.next) {
			return
		}
		if a.connect(); a.source == nil {
			a.history.add(now, a.problem.Error())
			a.next = now.Add(lookAgainAfter)
			return
		}
		a.history.add(now, "found the controller")
	}

	var err error
	if a.raw, err = a.source.Read(); err != nil {
		// It was unplugged, or the device went to sleep. A later attempt finds it again.
		a.history.add(now, "lost the controller: "+err.Error())
		a.disconnect()
		a.next = now.Add(lookAgainAfter)
		return
	}
	if a.session != nil {
		a.session.Add(a.raw)
		a.finish()
	}
	a.corrected = a.raw
	if a.profile != nil {
		a.corrected = a.profile.Correct(a.raw)
		if note := a.rest.Add(a.raw, a.corrected); note != "" {
			a.history.add(now, note)
		}
	}
	a.pass(now)
}

// connect looks for a controller and for its profile.
func (a *App) connect() {
	sources, err := a.driver.Find()
	if err == nil {
		a.source, err = a.choose(sources)
	}
	for _, source := range sources {
		if source != a.source {
			source.Close()
		}
	}
	if err == nil {
		a.profile, err = a.store.Load(a.source.ID())
	}
	a.problem = err
}

// choose returns the controller that the user means. If there are several, that is the one that
// was calibrated before. On a handheld, this is the built-in one, no matter what else is plugged
// in.
func (a *App) choose(sources []pad.Source) (pad.Source, error) {
	if len(sources) == 1 {
		return sources[0], nil
	}
	var known []pad.Source
	for _, source := range sources {
		if profile, _ := a.store.Load(source.ID()); profile != nil {
			known = append(known, source)
		}
	}
	switch {
	case len(sources) == 0:
		return nil, pad.ErrNoController
	case len(known) != 1:
		return nil, pad.ErrTooMany
	}
	return known[0], nil
}

// disconnect gives the controller back.
func (a *App) disconnect() {
	a.uncorrect()
	if a.source != nil {
		a.source.Close()
	}
	a.source, a.session, a.profile = nil, nil, nil
	a.raw, a.corrected, a.rest = pad.State{}, pad.State{}, calib.RestWatch{}
}

// pass sends the corrected state to the games, if the user wants that.
func (a *App) pass(now time.Time) {
	if !a.wish.Correct || a.profile == nil {
		return
	}
	if a.sink == nil && !a.replace(now) {
		return
	}
	switch err := a.sink.Write(a.corrected); {
	case errors.Is(err, pad.ErrStarting):
		// It comes in a moment. To start again would only make it take longer.
	case err != nil:
		a.history.add(now, "took the corrected controller away: "+err.Error())
		a.uncorrect()
		a.problem = err
		a.next = now.Add(retryAfter)
	case !a.playing:
		a.playing = true
		took := now.Sub(a.plugged).Round(time.Millisecond)
		a.history.add(now, fmt.Sprintf("games see the corrected controller after %v", took))
	}
}

// replace creates the virtual controller. It returns whether that has worked.
func (a *App) replace(now time.Time) bool {
	if now.Before(a.next) {
		return false
	}
	if a.sink, a.problem = a.driver.Replace(a.source); a.problem == nil {
		a.plugged, a.failing = now, time.Time{}
		return true
	}
	a.history.add(now, "can't replace it yet: "+a.problem.Error())
	a.sink = nil
	a.next = now.Add(retryAfter)
	if errors.Is(a.problem, pad.ErrRestarting) {
		return false
	}
	if a.failing.IsZero() {
		a.failing = now
	} else if now.Sub(a.failing) > patience {
		a.driver.Reveal() // games need at least the original
	}
	return false
}

// uncorrect takes the virtual controller away.
func (a *App) uncorrect() {
	if a.sink != nil {
		a.sink.Close()
		a.sink, a.playing = nil, false
	}
}

// finish takes over the result once a calibration is complete.
func (a *App) finish() {
	if !a.session.Finished() {
		return
	}
	profile := a.session.Profile()
	a.session = nil
	if a.profile != nil {
		// The deadzone depends on the measurement, but the rest is a matter of taste.
		profile.Settings.Edge = a.profile.Settings.Edge
		profile.Settings.Diagonals = a.profile.Settings.Diagonals
	}
	a.profile, a.rest = profile, calib.RestWatch{}
	a.problem = a.store.Save(profile)
}

// Calibrate starts a calibration, or starts it again.
func (a *App) Calibrate() {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if a.source != nil {
		a.session = calib.NewSession(a.source.ID())
	}
}

// Skip leaves out the current step of the calibration.
func (a *App) Skip() {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if a.session != nil {
		a.session.Skip()
		a.finish()
	}
}

// Cancel stops the calibration. The profile from before stays.
func (a *App) Cancel() {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	a.session = nil
}

// Correct says whether games should see the corrected sticks, from now on and also after the next
// start.
func (a *App) Correct(on bool) {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if a.problem = a.store.SaveWish(Wish{on}); a.problem != nil {
		return
	}
	a.wish.Correct, a.next, a.failing = on, time.Time{}, time.Time{}
	if !on {
		a.uncorrect()
		a.problem = a.driver.Reveal()
	}
}

// Diagnose writes down everything that helps to find a problem from afar.
func (a *App) Diagnose(w io.Writer) {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	fmt.Fprintf(w, "Correction: wanted %v, works %v\n", a.wish.Correct, a.playing)
	if p := a.shownProblem(); p != nil {
		fmt.Fprintf(w, "Problem:    %s\n", p.Text)
	}
	a.driver.Diagnose(w)
	fmt.Fprintln(w, "\nLast events:")
	a.history.print(w)
}

// Adjust changes the settings of the current profile.
func (a *App) Adjust(settings calib.Settings) error {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if !settings.Valid() {
		return errors.New("these settings are out of range")
	}
	if a.profile == nil {
		return errors.New("there is no profile yet")
	}
	a.profile.Settings = settings
	return a.store.Save(a.profile)
}

// Status is everything that the user interface shows.
type Status struct {
	Controller  string          `json:"controller"` // empty without a controller
	Raw         pad.State       `json:"raw"`
	Corrected   pad.State       `json:"corrected"`
	Calibration *calib.Progress `json:"calibration,omitempty"`
	Calibrated  *time.Time      `json:"calibrated,omitempty"`
	Settings    *calib.Settings `json:"settings,omitempty"`
	Wanted      bool            `json:"wanted"`
	Active      bool            `json:"active"`
	Problem     *Problem        `json:"problem,omitempty"`
}

// Status returns the current status.
func (a *App) Status() Status {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	s := Status{
		Raw:       a.raw,
		Corrected: a.corrected,
		Wanted:    a.wish.Correct,
		Active:    a.playing,
		Problem:   a.shownProblem(),
	}
	if a.source != nil {
		s.Controller = a.source.Name()
	}
	if a.session != nil {
		s.Calibration = a.session.Progress()
	}
	if a.profile != nil {
		created, settings := a.profile.Created, a.profile.Settings
		s.Calibrated, s.Settings = &created, &settings
	}
	return s
}

// Problem tells the user what is wrong and where to find help.
type Problem struct {
	Text string `json:"text"`
	Link string `json:"link,omitempty"`
}

// setupPage is where users find the setup, which also installs the drivers.
const setupPage = "https://github.com/Highfly-Kelevra/hall-monitor/releases/latest"

// shownProblem returns what the user should know now, or nil if everything is fine.
func (a *App) shownProblem() *Problem {
	if a.sink != nil {
		if reason := a.sink.Visible(); reason != nil {
			return explainVisible(reason)
		}
	}
	if a.problem == nil && a.session == nil && a.rest.IsOff() {
		return &Problem{Text: "The sticks don't rest where they did during the calibration, so " +
			"characters may drift. If another program has a deadzone for them, for example Armoury " +
			"Crate, set it to 0 there. Then calibrate again."}
	}
	return explain(a.problem)
}

// explainVisible is for the case that the correction works, but games still see the original
// controller too.
func explainVisible(reason error) *Problem {
	const two = "Games see two controllers now, the original and the corrected one. "
	switch {
	case errors.Is(reason, pad.ErrStillOpen):
		return &Problem{Text: "Programs that were already open may still see the original controller, " +
			"next to the corrected one. Restart Windows once to be sure."}
	case errors.Is(reason, pad.ErrSteamDriver):
		return &Problem{Text: "Steam sees two controllers now, the original and the corrected one, " +
			"because its Xbox Extended Feature Support Driver reads the original directly. Uninstall " +
			"this driver in Steam under Settings > Controller, and restart Windows."}
	case errors.Is(reason, pad.ErrNoHidHide):
		return &Problem{two + "The setup can install the driver HidHide, which hides the original.", setupPage}
	case errors.Is(reason, pad.ErrHidHideBusy):
		return &Problem{Text: two + "HidHide can't hide the original as long as its window is open."}
	}
	return &Problem{Text: two + "HidHide can't hide the original: " + sentence(reason)}
}

// explain puts an error into words that help.
func explain(err error) *Problem {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, pad.ErrRestarting):
		return &Problem{Text: "The controller restarts, so that games let go of the original."}
	case errors.Is(err, pad.ErrNoController):
		return &Problem{Text: "No controller found. On a handheld, make sure that it is in gamepad " +
			"mode and that its built-in controller is switched on."}
	case errors.Is(err, pad.ErrTooMany):
		return &Problem{Text: "More than one controller found. Please unplug the ones that you don't want to calibrate."}
	case errors.Is(err, pad.ErrNoViGEm):
		return &Problem{
			"Games get the corrected sticks from a virtual controller. To create one, this program " +
				"needs the driver ViGEmBus. The setup installs it.",
			setupPage,
		}
	case errors.Is(err, pad.ErrNoUinput):
		return &Problem{
			"Linux doesn't let this program create a virtual controller yet.",
			"https://github.com/Highfly-Kelevra/hall-monitor#linux",
		}
	}
	return &Problem{Text: "Something went wrong: " + sentence(err)}
}

// sentence ends an error with a dot. The ones from Windows already have it.
func sentence(err error) string { return strings.TrimSuffix(err.Error(), ".") + "." }
