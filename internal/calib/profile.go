// Package calib measures what is wrong with the sticks of a controller and corrects it.
//
// Hall effect sticks measure a magnetic field. On many controllers this causes three faults:
//
//   - The untouched stick doesn't rest at exactly zero.
//   - The rim isn't round, so some directions never reach full tilt.
//   - The triggers contain magnets too, and pulling one moves the stick next to it.
//
// All three can be measured once and calculated away afterwards. This package contains only
// the mathematics. It knows neither drivers nor the user interface.
package calib

import (
	"math"
	"slices"
	"time"

	"github.com/Highfly-Kelevra/hall-monitor/internal/pad"
)

const (
	// sectors divides the rim of a stick into steps of 5 degrees.
	sectors = 72
	// levels divides the travel of a trigger into steps of 10 percent, both ends included.
	levels = 11
)

// Profile is the result of a calibration. It belongs to one controller.
type Profile struct {
	Controller string    `json:"controller"`
	Created    time.Time `json:"created"`
	Left       Stick     `json:"left"`
	Right      Stick     `json:"right"`
	Settings   Settings  `json:"settings"`
}

// Correct returns what a flawless controller would have reported.
func (p *Profile) Correct(s pad.State) pad.State {
	s.Left = p.Settings.shape(p.Left.tilt(s.Left, s.LeftTrigger, s.RightTrigger))
	s.Right = p.Settings.shape(p.Right.tilt(s.Right, s.RightTrigger, s.LeftTrigger))
	return s
}

// Valid says whether the profile makes sense. A file could contain anything.
func (p *Profile) Valid() bool {
	for _, rim := range []*Rim{&p.Left.Rim, &p.Left.PulledRim, &p.Right.Rim, &p.Right.PulledRim} {
		if slices.Min(rim[:]) < 0.1 {
			return false
		}
	}
	return p.Settings.Valid()
}

// Settings are the matters of taste. Everything goes from 0 to 1.
type Settings struct {
	// Deadzone is the part of the way around the center that is ignored.
	Deadzone float64 `json:"deadzone"`
	// Edge is the part of the way after which the stick counts as fully tilted. Slightly
	// less than 1 forgives a tired thumb.
	Edge float64 `json:"edge"`
	// Diagonals is how far diagonals go beyond the circle. At 0 the rim is a circle, at 1 it
	// is a square. Some games only run if a single axis is almost at its end.
	Diagonals float64 `json:"diagonals"`
}

// DefaultSettings suits a stick that trembles by the given amount while nobody touches it.
func DefaultSettings(noise float64) Settings {
	return Settings{Deadzone: clamp(0.02+2*noise, 0, 0.15), Edge: 0.95}
}

// Valid says whether all settings are in their range.
func (s Settings) Valid() bool {
	return s.Deadzone >= 0 && s.Deadzone <= 0.5 &&
		s.Edge >= 0.5 && s.Edge <= 1 &&
		s.Diagonals >= 0 && s.Diagonals <= 1
}

// shape turns the true tilt of a stick into what games receive.
func (s Settings) shape(p pad.Vec) pad.Vec {
	length := p.Len()
	if length <= s.Deadzone {
		return pad.Vec{}
	}
	// The rest of the way is stretched over the gap that the deadzone leaves. So the stick
	// starts to move smoothly and not with a jump.
	wanted := clamp((length-s.Deadzone)/(s.Edge-s.Deadzone), 0, 1)

	// In every direction, the square is this much larger than the circle.
	square := length / max(math.Abs(p.X), math.Abs(p.Y))
	wanted *= 1 + s.Diagonals*(square-1)
	return p.Scale(wanted / length)
}

// Stick describes the faults of one stick.
type Stick struct {
	// Center is where the untouched stick rests.
	Center pad.Vec `json:"center"`
	// Rim is how far the stick gets from there.
	Rim Rim `json:"rim"`
	// Near is what the trigger on the same side does to the stick, Far the other one.
	Near Pull `json:"near"`
	Far  Pull `json:"far"`
	// PulledRim is how far the stick gets while the near trigger is fully pulled.
	PulledRim Rim `json:"pulledRim"`
}

// tilt returns how far the stick is really tilted. A length of 1 is the rim.
func (s *Stick) tilt(p pad.Vec, near, far float64) pad.Vec {
	p = p.Sub(s.Center).Sub(s.Near.shift(near)).Sub(s.Far.shift(far))

	// The trigger moves the rim as well, and not everywhere by the same amount.
	angle := p.Angle()
	part := s.Near.strength(near)
	rim := s.Rim.at(angle)*(1-part) + s.PulledRim.at(angle)*part
	return p.Scale(1 / rim)
}

// Rim is the distance from the center to the rim in every direction. It starts on the right
// and goes counterclockwise.
type Rim [sectors]float64

// at returns the distance in one direction, interpolated between two sectors.
func (r *Rim) at(angle float64) float64 {
	position := angle / (2 * math.Pi) * sectors
	below := math.Floor(position)
	part := position - below
	return r[wrap(int(below))]*(1-part) + r[wrap(int(below)+1)]*part
}

// Pull is how far a trigger moves the center of a stick, from released to fully pulled.
type Pull [levels]pad.Vec

// shift returns how far the center moves when the trigger is pulled this far.
func (p *Pull) shift(trigger float64) pad.Vec {
	position := clamp(trigger, 0, 1) * (levels - 1)
	below := min(int(position), levels-2)
	part := position - float64(below)
	return p[below].Scale(1 - part).Add(p[below+1].Scale(part))
}

// strength returns how much of its full effect the trigger has when it is pulled this far.
// Magnets act much more strongly from close by, so half the way is not half the effect.
func (p *Pull) strength(trigger float64) float64 {
	full := p[levels-1].Len()
	if full < 0.01 {
		return clamp(trigger, 0, 1) // the center hardly moves, so there is nothing to go by
	}
	return clamp(p.shift(trigger).Len()/full, 0, 1)
}

// clamp limits v to the range from low to high.
func clamp(v, low, high float64) float64 { return min(high, max(low, v)) }

// wrap turns any number into a valid sector.
func wrap(i int) int { return ((i % sectors) + sectors) % sectors }

// sectorOf returns the sector whose middle is closest to a direction.
func sectorOf(angle float64) int {
	return wrap(int(math.Round(angle / (2 * math.Pi) * sectors)))
}
