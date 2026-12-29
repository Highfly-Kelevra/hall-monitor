package calib

import (
	"fmt"
	"math"
	"slices"

	"github.com/Highfly-Kelevra/hall-monitor/internal/pad"
)

// Rate is how many readings per second a session expects.
const Rate = 500

const (
	released   = 0.05 // a trigger below this counts as released
	pulled     = 0.9  // and above this as fully pulled
	restJitter = 0.1  // the untouched stick trembles less than this
	restOffset = 0.3  // and rests closer to the center than this
	pullAtMost = 0.45 // no trigger moves a stick this far, so somebody must have touched it
	atRim      = 0.5  // the stick has to be at least this far out to count for the rim
	rounds     = 3    // how often the stick goes around
	pulls      = 3    // how often each trigger is pulled
	perLevel   = 5    // readings that every level of a trigger needs
)

// side is one half of a controller, with one stick and one trigger.
type side int

const (
	left side = iota
	right
)

func (s side) String() string { return [...]string{"left", "right"}[s] }

func (s side) stick(state pad.State) pad.Vec {
	return [...]pad.Vec{state.Left, state.Right}[s]
}

func (s side) trigger(state pad.State) float64 {
	return [...]float64{state.LeftTrigger, state.RightTrigger}[s]
}

func (s side) of(p *Profile) *Stick {
	return [...]*Stick{&p.Left, &p.Right}[s]
}

// other returns the opposite side.
func (s side) other() side { return 1 - s }

// recorder collects the readings of one step.
type recorder interface {
	// add takes one reading and returns how much of the step is done, from 0 to 1. If the
	// user has to do something differently, hint says what.
	add(s pad.State) (done float64, hint string)
	// save writes the result into the profile. Later steps build on it.
	save(p *Profile)
}

// restRecorder finds out where both sticks rest and how much they tremble.
type restRecorder struct {
	// moved says which sticks have moved so far. As long as the controller reports nothing, for example
	// in the desktop mode of a handheld, they seem to rest at exactly zero.
	moved    [2]bool
	readings [2][]pad.Vec
}

func (r *restRecorder) add(s pad.State) (float64, string) {
	for _, side := range []side{left, right} {
		if side.stick(s).Len() > restOffset {
			r.moved[side] = true
		}
	}
	switch {
	case !r.moved[left] && !r.moved[right]:
		return 0, ""
	case !r.moved[left]:
		return 0, "Now the left stick."
	case !r.moved[right]:
		return 0, "Now the right stick."
	}

	for _, side := range []side{left, right} {
		p := side.stick(s)
		if side.trigger(s) > released {
			r.readings = [2][]pad.Vec{}
			return 0, "Let go of the triggers."
		}
		if p.Len() > restOffset || len(r.readings[side]) > 0 && p.Sub(r.readings[side][0]).Len() > restJitter {
			r.readings = [2][]pad.Vec{}
			return 0, "Let go of the sticks."
		}
		r.readings[side] = append(r.readings[side], p)
	}
	return float64(len(r.readings[left])) / (3 * Rate), ""
}

func (r *restRecorder) save(p *Profile) {
	var noise [2]float64
	for _, side := range []side{left, right} {
		// During the first second, the thumbs may still have been on their way.
		readings := r.readings[side][Rate:]

		var sum pad.Vec
		for _, reading := range readings {
			sum = sum.Add(reading)
		}
		center := sum.Scale(1 / float64(len(readings)))
		side.of(p).Center = center

		distances := make([]float64, len(readings))
		for i, reading := range readings {
			distances[i] = reading.Sub(center).Len()
		}
		slices.Sort(distances)
		// Single outliers must not enlarge the deadzone, so the worst 2 percent don't count.
		noise[side] = distances[len(distances)*98/100]
	}
	p.Settings = DefaultSettings(max(noise[left], noise[right]))
}

// pullRecorder measures how far a trigger moves the two sticks while nobody touches them.
type pullRecorder struct {
	trigger side
	profile *Profile
	pulls   int
	down    bool
	sum     [2][levels]pad.Vec
	count   [levels]int
}

func (r *pullRecorder) add(s pad.State) (float64, string) {
	moved := [2]pad.Vec{s.Left.Sub(r.profile.Left.Center), s.Right.Sub(r.profile.Right.Center)}
	if max(moved[left].Len(), moved[right].Len()) > pullAtMost {
		*r = pullRecorder{trigger: r.trigger, profile: r.profile}
		return 0, "Don't touch the sticks."
	}
	if r.trigger.other().trigger(s) > released {
		return float64(r.pulls) / pulls, fmt.Sprintf("Let go of the %s trigger.", r.trigger.other())
	}

	pull := r.trigger.trigger(s)
	if pull > pulled {
		r.down = true
	} else if pull < released && r.down {
		r.down = false
		r.pulls++
	}

	// Readings halfway between two levels would blur both of them.
	position := pull * (levels - 1)
	if level := int(math.Round(position)); math.Abs(position-float64(level)) < 0.35 {
		r.sum[left][level] = r.sum[left][level].Add(moved[left])
		r.sum[right][level] = r.sum[right][level].Add(moved[right])
		r.count[level]++
	}

	if r.pulls < pulls {
		return float64(r.pulls) / pulls, ""
	}
	// Some triggers are plain switches. They never report the levels in between, so after
	// twice as many pulls it is time to stop asking.
	if slices.Min(r.count[:]) < perLevel && r.pulls < 2*pulls {
		return 0.95, "Once more, but slower."
	}
	return 1, ""
}

func (r *pullRecorder) save(p *Profile) {
	r.trigger.of(p).Near = average(r.sum[r.trigger], r.count)
	r.trigger.other().of(p).Far = average(r.sum[r.trigger.other()], r.count)
}

// average turns sums into a Pull. Levels without readings are taken from a straight line
// between their neighbors.
func average(sum [levels]pad.Vec, count [levels]int) (pull Pull) {
	last := 0
	for i := range pull {
		if count[i] == 0 {
			continue
		}
		pull[i] = sum[i].Scale(1 / float64(count[i]))
		for gap := last + 1; gap < i; gap++ {
			part := float64(gap-last) / float64(i-last)
			pull[gap] = pull[last].Scale(1 - part).Add(pull[i].Scale(part))
		}
		last = i
	}
	return pull
}

// circleRecorder measures how far a stick gets in every direction.
type circleRecorder struct {
	side    side
	held    bool // the trigger next to the stick stays pulled
	profile *Profile
	// visits holds the farthest reading of each visit to each sector.
	visits [sectors][]float64
	// away is set once the stick has been on the opposite side. Until then, a stick that
	// trembles between two sectors doesn't start new visits.
	away [sectors]bool
}

func (r *circleRecorder) add(s pad.State) (float64, string) {
	trigger := r.side.trigger(s)
	if r.held && trigger < pulled {
		return r.done(), fmt.Sprintf("Pull the %s trigger all the way and keep it there.", r.side)
	}
	if !r.held && trigger > released {
		return r.done(), fmt.Sprintf("Let go of the %s trigger.", r.side)
	}

	stick := r.side.of(r.profile)
	p := r.side.stick(s).Sub(stick.Center).Sub(stick.Near.shift(trigger))
	if p.Len() < atRim {
		return r.done(), ""
	}

	i := sectorOf(p.Angle())
	r.away[wrap(i+sectors/2)] = true
	if r.away[i] || len(r.visits[i]) == 0 {
		r.away[i] = false
		r.visits[i] = append(r.visits[i], 0)
	}
	farthest := &r.visits[i][len(r.visits[i])-1]
	*farthest = max(*farthest, p.Len())
	return r.done(), ""
}

func (r *circleRecorder) done() float64 {
	sum, seen, most := 0, 0, 0
	for _, visits := range r.visits {
		sum += min(len(visits), rounds)
		seen += min(len(visits), 1)
		most = max(most, len(visits))
	}
	// Some controllers jump over directions close to an axis. If only a few are missing after
	// twice as many rounds, it is time to stop asking.
	if most > 2*rounds && seen > sectors*3/4 {
		return 1
	}
	return float64(sum) / (sectors * rounds)
}

// ring returns how often each sector was visited, but not more than necessary.
func (r *circleRecorder) ring() []int {
	ring := make([]int, sectors)
	for i, visits := range r.visits {
		ring[i] = min(len(visits), rounds)
	}
	return ring
}

func (r *circleRecorder) save(p *Profile) {
	var rim Rim
	for i, visits := range r.visits {
		if len(visits) > 0 {
			// The median ignores a visit during which the thumb slipped.
			slices.Sort(visits)
			rim[i] = visits[len(visits)/2]
		}
	}
	rim.fillGaps()

	stick := r.side.of(p)
	stick.PulledRim = rim
	if !r.held {
		stick.Rim = rim // PulledRim is replaced in the next step, unless the user skips it
	}
}

// fillGaps replaces each missing distance by a point on the straight line between its neighbors.
func (r *Rim) fillGaps() {
	measured := *r
	for i := range r {
		before, after := 0, 0
		for measured[wrap(i-before)] == 0 {
			before++
		}
		for measured[wrap(i+after)] == 0 {
			after++
		}
		if before > 0 {
			part := float64(before) / float64(before+after)
			r[i] = measured[wrap(i-before)]*(1-part) + measured[wrap(i+after)]*part
		}
	}
}
