// Package demo simulates a controller with typical faults, and the thumbs that move it.
//
// It shows the program to people without a controller, and it lets the tests compare the
// corrected sticks with where the thumbs really are.
package demo

import (
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"sync/atomic"

	"github.com/Highfly-Kelevra/hall-monitor/internal/calib"
	"github.com/Highfly-Kelevra/hall-monitor/internal/pad"
)

// Controller is a simulated controller. It is also its own driver.
type Controller struct {
	// Thumbs is what a flawless controller would have reported at the last reading.
	Thumbs pad.State

	random *rand.Rand
	wanted atomic.Value // the task that the thumbs should do
	task   calib.Task   // the task that they are doing
	clock  float64      // seconds since they started with it
}

// New returns a controller whose thumbs play around.
func New() *Controller {
	c := &Controller{random: rand.New(rand.NewPCG(1, 2))} // the same trembling every time
	c.Do("")
	return c
}

// Do tells the thumbs what to do. With an empty task they play around.
func (c *Controller) Do(task calib.Task) { c.wanted.Store(task) }

// Find implements pad.Driver.
func (c *Controller) Find() ([]pad.Source, error) { return []pad.Source{c}, nil }

// Replace implements pad.Driver.
func (c *Controller) Replace(pad.Source) (pad.Sink, error) { return sink{}, nil }

// Reveal implements pad.Driver.
func (c *Controller) Reveal() error { return nil }

// Diagnose implements pad.Driver.
func (c *Controller) Diagnose(w io.Writer) { fmt.Fprintln(w, "The controller is simulated.") }

// ID implements pad.Source.
func (c *Controller) ID() string { return "demo" }

// Name implements pad.Source.
func (c *Controller) Name() string { return "Simulated controller" }

// Close implements pad.Source.
func (c *Controller) Close() error { return nil }

// Read implements pad.Source. Every call moves the thumbs on by one reading.
func (c *Controller) Read() (pad.State, error) {
	if task := c.wanted.Load().(calib.Task); task != c.task {
		c.task, c.clock = task, 0
	}
	c.clock += 1.0 / calib.Rate
	c.Thumbs = thumbs(c.task, c.clock)

	reported := c.Thumbs
	reported.Left = c.sense(leftFaults, c.Thumbs.Left, c.Thumbs.LeftTrigger, c.Thumbs.RightTrigger)
	reported.Right = c.sense(rightFaults, c.Thumbs.Right, c.Thumbs.RightTrigger, c.Thumbs.LeftTrigger)
	return reported, nil
}

// thumbs returns where both thumbs and both index fingers are.
func thumbs(task calib.Task, clock float64) (s pad.State) {
	circle := pad.Polar(2*math.Pi*0.8*clock, 1)
	pull := (1 - math.Cos(2*math.Pi*clock/1.5)) / 2
	hold := min(1, clock*2)

	switch task {
	case calib.TaskRest:
		if clock < 1 {
			s.Left, s.Right = circle, circle
		}
	case calib.TaskLeftPull:
		s.LeftTrigger = pull
	case calib.TaskRightPull:
		s.RightTrigger = pull
	case calib.TaskLeftCircle:
		s.Left = circle
	case calib.TaskLeftHeld:
		s.Left, s.LeftTrigger = circle, hold
	case calib.TaskRightCircle:
		s.Right = circle
	case calib.TaskRightHeld:
		s.Right, s.RightTrigger = circle, hold
	default:
		s.Left = pad.Polar(clock, 1)
		s.Right = pad.Polar(-0.6*clock, 1)
		s.LeftTrigger = max(0, math.Sin(0.31*clock))
		s.RightTrigger = max(0, math.Sin(0.23*clock+math.Pi))
	}
	return s
}

// faults describes what the sensor of a stick gets wrong.
type faults struct {
	center pad.Vec
	// diagonals is how much less than 1 the stick reaches between two axes.
	diagonals float64
	// near and far are how far the two triggers push the stick.
	near, far pad.Vec
}

var (
	leftFaults = faults{
		center:    pad.Vec{X: 0.035, Y: -0.02},
		diagonals: 0.24,
		near:      pad.Vec{X: -0.06, Y: 0.13},
		far:       pad.Vec{X: 0.05},
	}
	rightFaults = faults{
		center:    pad.Vec{X: -0.015, Y: 0.03},
		diagonals: 0.17,
		near:      pad.Vec{X: 0.09, Y: 0.07},
		far:       pad.Vec{X: -0.04, Y: 0.02},
	}
)

// sense returns what the sensor reports for the true position of a stick.
func (c *Controller) sense(f faults, p pad.Vec, near, far float64) pad.Vec {
	between := math.Pow(math.Sin(2*p.Angle()), 2) // 0 on the axes, 1 on the diagonals
	p = p.Scale(1.02 - f.diagonals*between)
	// Magnets act much more strongly from close by.
	p = p.Add(f.center).Add(f.near.Scale(near * near)).Add(f.far.Scale(far * far))
	p = p.Add(pad.Polar(2*math.Pi*c.random.Float64(), 0.004*c.random.Float64()))
	// The sensor can't report anything beyond the end of its scale.
	return pad.Vec{X: min(1, max(-1, p.X)), Y: min(1, max(-1, p.Y))}
}

// sink stands for the virtual controller. There is no game that could use it.
type sink struct{}

func (sink) Write(pad.State) error { return nil }
func (sink) Visible() error        { return nil }
func (sink) Close() error          { return nil }
