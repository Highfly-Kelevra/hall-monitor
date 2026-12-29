package pad

import (
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"syscall"
)

// xusbInterface belongs to the driver of Xbox controllers. XInput is built on top of it.
//
// This program uses the driver directly. XInput only knows players 1 to 4, and these numbers
// can change as soon as the virtual controller appears.
var xusbInterface = syscall.GUID{
	Data1: 0xec87f1e3, Data2: 0xc13b, Data3: 0x4100,
	Data4: [8]byte{0xb5, 0xf7, 0x8b, 0x84, 0xd5, 0x42, 0x60, 0xcb},
}

// steamDriver is the Xbox Extended Feature Support Driver, which users can install in Steam. It gives
// Steam its own way to Xbox controllers, and HidHide can't block that one.
const steamDriver = `\Driver\steamxbox`

// Requests to the driver.
var (
	xusbGetInfo  = controlCode(0x8000, 0x800, readAccess)
	xusbGetLight = controlCode(0x8000, 0x802, readAccess|writeAccess)
	xusbGetState = controlCode(0x8000, 0x803, readAccess|writeAccess)
	xusbSetState = controlCode(0x8000, 0x804, writeAccess)
)

// xusbRequest asks for something about one device. The version selects the format of the answer.
type xusbRequest struct {
	Version uint16
	Device  uint8
}

var xusbFirst = xusbRequest{Version: 0x0101}

type xusbInfo struct {
	Version uint16
	Devices uint8
	_       [5]uint8
	Vendor  uint16
	Product uint16
}

type xusbState struct {
	_            [11]uint8
	Buttons      Buttons
	LeftTrigger  uint8
	RightTrigger uint8
	LeftX        int16
	LeftY        int16
	RightX       int16
	RightY       int16
	_            [6]uint8
}

type xusbLight struct {
	Version uint16
	Light   uint8
}

// xusbCommand changes the light, the motors, or both.
type xusbCommand struct {
	Device uint8
	Light  uint8
	Large  uint8
	Small  uint8
	What   uint8
}

const (
	setLight  = 1
	setMotors = 2
)

// system is the pad.Driver for Windows.
type system struct {
	cloak cloak
	found []*xboxController // by the last call of Find

	lastSerial uint32 // of the last virtual controller

	// restarted are the parts of the controller that were visible before it restarted. A second
	// time wouldn't help.
	restarted []string

	// What went wrong with hiding the controller. The correction also works without that.
	hideError, restartError error
}

// System returns the driver for real controllers. In the folder, it notes what it has to undo
// one day.
func System(folder string) Driver {
	return &system{cloak: cloak{filepath.Join(folder, "hidden.json")}}
}

// Find implements Driver.
func (s *system) Find() ([]Source, error) {
	if err := s.cloak.trust(); err != nil {
		return nil, fmt.Errorf("can't get access to the hidden controller: %w", err)
	}
	s.found = nil
	var sources []Source
	var refused error
	for _, path := range interfaces(xusbInterface) {
		c := &xboxController{instance: instanceOf(path)}
		if !c.real() {
			continue
		}
		var err error
		if c.device, err = openDevice(path); err != nil {
			refused = fmt.Errorf("can't open the controller: %w", err)
			continue
		}
		if err = c.device.call(xusbGetInfo, nil, &c.info); err != nil {
			c.device.close()
			continue
		}
		s.found = append(s.found, c)
		sources = append(sources, c)
	}
	if len(sources) > 0 {
		refused = nil
	} else if refused == nil {
		s.restartError = nil // the controller is gone, so nobody has kept it open
	}
	return sources, refused
}

// Reveal implements Driver.
func (s *system) Reveal() error {
	s.restarted = nil
	controller, err := s.cloak.lift()
	if controller != "" {
		s.restart(controller) // most programs only look at a controller when it appears
	}
	return err
}

// restart makes all programs let go of a controller. That includes this one: its next reading
// fails, and then it has to find the controller again.
func (s *system) restart(instance string) {
	for _, c := range s.found {
		if c.instance == instance {
			c.Close()
		}
	}
	s.restartError = nodeOf(instance).restart()
}

// xboxController is a controller that works with XInput. That includes the built-in ones of
// handhelds.
type xboxController struct {
	device   *device
	instance string
	info     xusbInfo
}

// real says whether the controller hangs on a USB port. The ones that programs create hang directly
// on the root of the device tree, and one that is just disappearing hangs nowhere.
func (c *xboxController) real() bool {
	parent := nodeOf(c.instance).relative(getParent).instance()
	return parent != "" && !strings.HasPrefix(parent, `ROOT\`)
}

// ID implements Source.
func (c *xboxController) ID() string {
	return fmt.Sprintf("%04x-%04x", c.info.Vendor, c.info.Product)
}

// Name implements Source.
func (c *xboxController) Name() string { return "Xbox controller" }

// Read implements Source.
func (c *xboxController) Read() (State, error) {
	var s xusbState
	if err := c.device.call(xusbGetState, xusbFirst, &s); err != nil {
		return State{}, err
	}
	return State{
		Left:         Vec{axisToFloat(s.LeftX), axisToFloat(s.LeftY)},
		Right:        Vec{axisToFloat(s.RightX), axisToFloat(s.RightY)},
		LeftTrigger:  float64(s.LeftTrigger) / math.MaxUint8,
		RightTrigger: float64(s.RightTrigger) / math.MaxUint8,
		Buttons:      s.Buttons,
	}, nil
}

// rumble sets the strength of the large and the small motor.
func (c *xboxController) rumble(large, small uint8) {
	c.device.call(xusbSetState, xusbCommand{Large: large, Small: small, What: setMotors}, nil)
}

// Close implements Source.
func (c *xboxController) Close() error {
	c.device.close()
	return nil
}

// player returns which player a controller belongs to, or -1 if nobody knows. The first one
// is 0. Windows stores this number in the ring of lights around the guide button, even if the
// controller doesn't have one.
func player(d *device) int {
	var l xusbLight
	if err := d.call(xusbGetLight, xusbFirst, &l); err != nil {
		return -1
	}
	switch {
	case l.Light >= 2 && l.Light <= 5: // blink and stay on
		return int(l.Light) - 2
	case l.Light >= 6 && l.Light <= 9: // on
		return int(l.Light) - 6
	}
	return -1
}

// setPlayer changes the number for all programs that are started from now on.
func setPlayer(d *device, player int) {
	d.call(xusbSetState, xusbCommand{Light: uint8(player + 2), What: setLight}, nil)
}
