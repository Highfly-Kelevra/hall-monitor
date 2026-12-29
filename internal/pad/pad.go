// Package pad reads real controllers and creates virtual ones.
//
// Everything that depends on the operating system lives here. The rest of the program only
// knows the types in this file.
package pad

import (
	"errors"
	"io"
	"math"
)

// Vec is the position of a stick. Both axes go from -1 to 1, right and up are positive.
type Vec struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// Add returns v + w.
func (v Vec) Add(w Vec) Vec { return Vec{v.X + w.X, v.Y + w.Y} }

// Sub returns v - w.
func (v Vec) Sub(w Vec) Vec { return Vec{v.X - w.X, v.Y - w.Y} }

// Scale returns v times f.
func (v Vec) Scale(f float64) Vec { return Vec{v.X * f, v.Y * f} }

// Len returns the distance from the center.
func (v Vec) Len() float64 { return math.Hypot(v.X, v.Y) }

// Angle returns the direction in radians. Right is 0, up is pi/2.
func (v Vec) Angle() float64 { return math.Atan2(v.Y, v.X) }

// Polar returns the position with a direction in radians and a distance from the center.
func Polar(angle, length float64) Vec {
	sin, cos := math.Sincos(angle)
	return Vec{cos * length, sin * length}
}

// Buttons is a set of pressed buttons. The bits are the ones that XInput uses.
type Buttons uint16

// The buttons of an Xbox 360 controller.
const (
	DpadUp Buttons = 1 << iota
	DpadDown
	DpadLeft
	DpadRight
	Start
	Back
	LeftStick
	RightStick
	LeftShoulder
	RightShoulder
	Guide
	_ // unused in XInput
	A
	B
	X
	Y
)

// State is everything a controller reports at one moment. Triggers go from 0 to 1.
type State struct {
	Left         Vec     `json:"left"`
	Right        Vec     `json:"right"`
	LeftTrigger  float64 `json:"leftTrigger"`
	RightTrigger float64 `json:"rightTrigger"`
	Buttons      Buttons `json:"buttons"`
}

// Driver finds controllers and replaces them with virtual ones. There is one driver for each
// operating system and one for the demo.
type Driver interface {
	// Find returns all connected controllers. The ones that are not needed have to be closed.
	Find() ([]Source, error)
	// Replace creates a virtual controller and hides the real one from other programs. It stays
	// hidden until somebody calls Reveal, even if it is unplugged or the computer restarts.
	Replace(Source) (Sink, error)
	// Reveal shows the real controller to all programs again.
	Reveal() error
	// Diagnose writes down everything that helps to find a problem from afar.
	Diagnose(io.Writer)
}

// Source is a real controller.
type Source interface {
	// ID is the same for all controllers of the same model.
	ID() string
	// Name tells the user which controller this is.
	Name() string
	// Read returns the current state. It never waits for a change.
	Read() (State, error)
	// Close releases the controller.
	Close() error
}

// Sink is a virtual controller. Games see it instead of the real one.
type Sink interface {
	// Write passes a state on to the games. It returns ErrStarting until they can see it.
	Write(State) error
	// Visible tells why other programs still see the real controller, or nil if they don't.
	Visible() error
	// Close removes the virtual controller.
	Close() error
}

// Reasons why no controller can be opened, replaced or hidden.
var (
	ErrNoController = errors.New("no controller found")
	ErrTooMany      = errors.New("more than one controller found")
	ErrRestarting   = errors.New("the controller is restarting") // it will be back in a moment
	ErrStarting     = errors.New("the virtual controller is not ready yet")
	ErrNoViGEm      = errors.New("the driver ViGEmBus is not installed")
	ErrNoUinput     = errors.New("no permission to create a virtual controller")
	ErrNoHidHide    = errors.New("the driver HidHide is not installed")
	ErrHidHideBusy  = errors.New("another program uses HidHide") // most likely its own window
	ErrStillOpen    = errors.New("other programs have kept the real controller open")
	ErrSteamDriver  = errors.New("the Xbox driver of Steam reads the real controller")
)

// axisToFloat converts a signed 16 bit axis. The range has one more negative value than
// positive ones, so both ends are clamped to exactly -1 and 1.
func axisToFloat(v int16) float64 {
	return max(-1, float64(v)/math.MaxInt16)
}

// floatToAxis is the opposite of axisToFloat.
func floatToAxis(v float64) int16 {
	return int16(math.Round(min(1, max(-1, v)) * math.MaxInt16))
}

// floatToTrigger converts a trigger to its 8 bit value.
func floatToTrigger(v float64) uint8 {
	return uint8(math.Round(min(1, max(0, v)) * math.MaxUint8))
}
