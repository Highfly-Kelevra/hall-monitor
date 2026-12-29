package pad

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// buttonCodes are the buttons of an Xbox controller, in the order in which its driver has them.
var buttonCodes = []struct {
	code   uint16
	button Buttons
}{
	{0x130, A}, {0x131, B}, {0x133, X}, {0x134, Y},
	{0x136, LeftShoulder}, {0x137, RightShoulder},
	{0x13a, Back}, {0x13b, Start}, {0x13c, Guide},
	{0x13d, LeftStick}, {0x13e, RightStick},
	// Most controllers have a hat for the directional pad, but some have real buttons.
	{0x220, DpadUp}, {0x221, DpadDown}, {0x222, DpadLeft}, {0x223, DpadRight},
}

// axisCodes are the axes that every supported controller has.
var axisCodes = []uint16{absX, absY, absRX, absRY, absZ, absRZ}

// virtualName is the name of our own controller. It is never opened as a real one.
const virtualName = "Hall Monitor virtual controller"

// steamVirtual is the ID of the controllers that Steam creates for games.
var steamVirtual = inputID{vendor: 0x28de, product: 0x11ff}

// system is the pad.Driver for Linux.
type system struct{}

// System returns the driver for real controllers. It doesn't need the folder, because Linux undoes
// everything by itself when a program ends.
func System(string) Driver { return system{} }

// Find implements Driver.
func (system) Find() ([]Source, error) {
	paths, err := filepath.Glob("/dev/input/event*")
	if err != nil {
		return nil, err
	}
	var found []Source
	for _, path := range paths {
		if g := openGamepad(path); g != nil {
			go g.follow()
			found = append(found, g)
		}
	}
	return found, nil
}

// Reveal implements Driver. There is nothing to do, because Linux gives the controller back to
// other programs as soon as this one closes it.
func (system) Reveal() error { return nil }

// gamepad is a controller that the kernel knows.
type gamepad struct {
	file *os.File
	id   inputID
	name string
	axes map[uint16]axisInfo

	mutex sync.Mutex
	state State
	err   error // set when the controller is gone
}

// openGamepad returns nil if the device is not a controller that this program can use.
func openGamepad(path string) *gamepad {
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil
	}
	g := &gamepad{file: file, axes: map[uint16]axisInfo{}}
	if !g.identify() {
		file.Close()
		return nil
	}
	return g
}

// identify reads what kind of device this is.
func (g *gamepad) identify() bool {
	var buttons bitset
	if err := ioctlWith(g.file, getCodes+evKey, &buttons); err != nil || !buttons.has(btnSouth) {
		return false
	}
	for _, code := range axisCodes {
		var info axisInfo
		if err := ioctlWith(g.file, getAxis+uintptr(code), &info); err != nil || info.maximum <= info.minimum {
			return false
		}
		g.axes[code] = info
	}

	var name [80]byte
	if err := ioctlWith(g.file, getName, &name); err != nil {
		return false
	}
	if err := ioctlWith(g.file, getID, &g.id); err != nil {
		return false
	}
	g.name = string(bytes.TrimRight(name[:], "\x00"))
	return g.name != virtualName &&
		(g.id.vendor != steamVirtual.vendor || g.id.product != steamVirtual.product)
}

// follow keeps the state up to date until the controller is gone.
func (g *gamepad) follow() {
	g.refresh()
	err := readEvents(g.file, func(e event) {
		if e.kind == evSyn && e.code == synDropped {
			g.refresh() // the kernel had to throw events away
			return
		}
		g.mutex.Lock()
		defer g.mutex.Unlock()
		g.apply(e)
	})
	g.mutex.Lock()
	defer g.mutex.Unlock()
	g.err = err
}

// refresh asks for the whole state at once.
func (g *gamepad) refresh() {
	g.mutex.Lock()
	defer g.mutex.Unlock()

	g.state = State{}
	for _, code := range append([]uint16{absHat0X, absHat0Y}, axisCodes...) {
		var info axisInfo
		if err := ioctlWith(g.file, getAxis+uintptr(code), &info); err == nil {
			g.apply(event{kind: evAbs, code: code, value: info.value})
		}
	}
	var pressed bitset
	if err := ioctlWith(g.file, getPressed, &pressed); err == nil {
		for _, b := range buttonCodes {
			if pressed.has(int(b.code)) {
				g.press(b.button, true)
			}
		}
	}
}

// apply changes the state by one event.
func (g *gamepad) apply(e event) {
	switch e.kind {
	case evKey:
		for _, b := range buttonCodes {
			if b.code == e.code {
				g.press(b.button, e.value != 0)
			}
		}
	case evAbs:
		switch e.code {
		case absX:
			g.state.Left.X = g.stick(e)
		case absY:
			g.state.Left.Y = -g.stick(e) // Linux counts downwards
		case absRX:
			g.state.Right.X = g.stick(e)
		case absRY:
			g.state.Right.Y = -g.stick(e)
		case absZ:
			g.state.LeftTrigger = g.trigger(e)
		case absRZ:
			g.state.RightTrigger = g.trigger(e)
		case absHat0X:
			g.press(DpadLeft, e.value < 0)
			g.press(DpadRight, e.value > 0)
		case absHat0Y:
			g.press(DpadUp, e.value < 0)
			g.press(DpadDown, e.value > 0)
		}
	}
}

func (g *gamepad) press(b Buttons, down bool) {
	if down {
		g.state.Buttons |= b
	} else {
		g.state.Buttons &^= b
	}
}

// stick converts the value of an axis to the range from -1 to 1.
func (g *gamepad) stick(e event) float64 { return 2*g.trigger(e) - 1 }

// trigger converts the value of an axis to the range from 0 to 1.
func (g *gamepad) trigger(e event) float64 {
	info := g.axes[e.code]
	return float64(e.value-info.minimum) / float64(info.maximum-info.minimum)
}

// ID implements Source.
func (g *gamepad) ID() string { return fmt.Sprintf("%04x-%04x", g.id.vendor, g.id.product) }

// Name implements Source.
func (g *gamepad) Name() string { return g.name }

// Read implements Source.
func (g *gamepad) Read() (State, error) {
	g.mutex.Lock()
	defer g.mutex.Unlock()
	return g.state, g.err
}

// Close implements Source.
func (g *gamepad) Close() error { return g.file.Close() }
