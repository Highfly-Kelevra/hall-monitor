package calib

import (
	"fmt"
	"time"

	"github.com/Highfly-Kelevra/hall-monitor/internal/pad"
)

// Task is what the user has to do in a step.
type Task string

// The tasks in the order in which a session asks for them.
const (
	TaskRest        Task = "rest"
	TaskLeftPull    Task = "left-pull"
	TaskRightPull   Task = "right-pull"
	TaskLeftCircle  Task = "left-circle"
	TaskLeftHeld    Task = "left-circle-held"
	TaskRightCircle Task = "right-circle"
	TaskRightHeld   Task = "right-circle-held"
)

// step is one part of a session.
type step struct {
	task     Task
	text     string
	recorder recorder
}

// Session leads the user through a calibration and collects the readings.
type Session struct {
	profile *Profile
	steps   []step
	current int
	done    float64
	hint    string
}

// NewSession starts a calibration.
func NewSession(controller string) *Session {
	p := &Profile{Controller: controller, Created: time.Now().UTC(), Settings: DefaultSettings(0)}
	for i := range sectors {
		// Without a measurement, the stick is assumed to be fine.
		p.Left.Rim[i], p.Left.PulledRim[i] = 1, 1
		p.Right.Rim[i], p.Right.PulledRim[i] = 1, 1
	}

	pull := func(task Task, s side) step {
		text := fmt.Sprintf("Pull the %s trigger slowly, three times. Don't touch the sticks.", s)
		return step{task, text, &pullRecorder{trigger: s, profile: p}}
	}
	circle := func(task Task, s side) step {
		text := fmt.Sprintf("Push the %s stick against its edge and move it in circles.", s)
		return step{task, text, &circleRecorder{side: s, profile: p}}
	}
	held := func(task Task, s side) step {
		text := fmt.Sprintf("Once more in circles, but keep the %s trigger pulled.", s)
		return step{task, text, &circleRecorder{side: s, held: true, profile: p}}
	}
	return &Session{profile: p, steps: []step{
		{TaskRest, "Move both sticks once. Then let go of them.", &restRecorder{}},
		pull(TaskLeftPull, left),
		pull(TaskRightPull, right),
		circle(TaskLeftCircle, left),
		held(TaskLeftHeld, left),
		circle(TaskRightCircle, right),
		held(TaskRightHeld, right),
	}}
}

// Add takes one reading. It must be called Rate times per second.
func (s *Session) Add(state pad.State) {
	if s.Finished() {
		return
	}
	recorder := s.steps[s.current].recorder
	if s.done, s.hint = recorder.add(state); s.done >= 1 {
		recorder.save(s.profile)
		s.Skip()
	}
}

// Skip continues with the next step. What the current one would have measured is assumed to
// be fine.
func (s *Session) Skip() {
	s.current++
	s.done, s.hint = 0, ""
}

// Finished says whether all steps are done.
func (s *Session) Finished() bool { return s.current >= len(s.steps) }

// Profile returns the result of a finished session.
func (s *Session) Profile() *Profile { return s.profile }

// Progress tells the user interface what to show.
type Progress struct {
	Task  Task    `json:"task"`
	Step  int     `json:"step"` // starts at 1
	Steps int     `json:"steps"`
	Text  string  `json:"text"`
	Hint  string  `json:"hint"`
	Done  float64 `json:"done"`
	// Ring is how often each direction was measured. Only steps with circles have one.
	Ring []int `json:"ring,omitempty"`
}

// Progress returns the current state, or nil if the session is finished.
func (s *Session) Progress() *Progress {
	if s.Finished() {
		return nil
	}
	step := s.steps[s.current]
	p := &Progress{
		Task: step.task, Step: s.current + 1, Steps: len(s.steps),
		Text: step.text, Hint: s.hint, Done: s.done,
	}
	if circle, ok := step.recorder.(*circleRecorder); ok {
		p.Ring = circle.ring()
	}
	return p
}
