package pad

import (
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

// vigemInterface belongs to ViGEmBus, the driver that creates virtual Xbox 360 controllers.
var vigemInterface = syscall.GUID{
	Data1: 0x96e42b22, Data2: 0xf5e9, Data3: 0x42f8,
	Data4: [8]byte{0xb0, 0x43, 0xed, 0x0f, 0x93, 0x2f, 0x01, 0x4f},
}

// Requests to the driver.
var (
	vigemPlugIn       = controlCode(0x2a, 0x801, writeAccess)
	vigemUnplug       = controlCode(0x2a, 0x802, writeAccess)
	vigemCheckVersion = controlCode(0x2a, 0x803, writeAccess)
	vigemAwaitRumble  = controlCode(0x2a, 0xa01, readAccess|writeAccess)
	vigemSubmit       = controlCode(0x2a, 0xa02, writeAccess)
)

// vigemVersion is the version of the messages below.
const vigemVersion = 1

// setUpTime is how long Windows may take to set up a virtual controller. Usually that is less than a
// second, but after sleeping it has a lot to do at once.
const setUpTime = 20 * time.Second

// errNotFetched is ERROR_NO_MORE_ITEMS. ViGEmBus returns it if Windows has not fetched the last
// state yet, because the computer is busy.
const errNotFetched syscall.Errno = 259

// Virtual controllers look like the original one for the Xbox 360, which all games know.
const (
	virtualVendor  = 0x045e
	virtualProduct = 0x028e
)

// vigemTarget starts all messages about one virtual controller. Size is the length of the
// whole message in bytes, and Serial is a number of our choice.
type vigemTarget struct {
	Size   uint32
	Serial uint32
}

type vigemPlugInMessage struct {
	vigemTarget
	Kind    uint32 // 0 is an Xbox 360 controller
	Vendor  uint16
	Product uint16
}

type vigemReport struct {
	vigemTarget
	Buttons      Buttons
	LeftTrigger  uint8
	RightTrigger uint8
	LeftX        int16
	LeftY        int16
	RightX       int16
	RightY       int16
}

type vigemRumble struct {
	vigemTarget
	Large uint8
	Small uint8
	_     [2]uint8
}

// openViGEm connects to the driver.
func openViGEm() (*device, error) {
	for _, path := range interfaces(vigemInterface) {
		bus, err := openDevice(path)
		if err != nil {
			return nil, fmt.Errorf("can't open ViGEmBus: %w", err)
		}
		if err := bus.call(vigemCheckVersion, [2]uint32{8, vigemVersion}, nil); err != nil {
			bus.close()
			return nil, fmt.Errorf("this version of ViGEmBus is not supported: %w", err)
		}
		return bus, nil
	}
	return nil, ErrNoViGEm
}

// virtualController is an Xbox 360 controller that exists only in software.
type virtualController struct {
	bus     *device
	serial  uint32
	plugged time.Time
	ready   bool // Windows has set it up
	real    *xboxController
	closed  chan struct{}
	done    chan struct{} // receives a value from each goroutine that has ended

	hidden  []string // everything that HidHide hides
	visible error    // why other programs still see the real controller

	// outdated is set when there is more to hide than before, or when that is possible after all.
	// Then everything has to start again.
	outdated atomic.Bool
}

// Replace implements Driver.
func (s *system) Replace(source Source) (Sink, error) {
	real := source.(*xboxController)
	bus, err := openViGEm()
	if err != nil {
		return nil, err
	}

	var hidden, exposed []string
	hidden, exposed, s.hideError = s.cloak.hide(real.instance, nodeOf(real.instance).family())
	if s.hideError == nil && len(exposed) > 0 {
		if len(without(exposed, s.restarted...)) > 0 {
			// Programs that already use the controller would simply keep it. After a restart
			// they have to open it again, and then HidHide turns them away.
			bus.close()
			s.restarted = exposed
			s.restart(real.instance)
			return nil, ErrRestarting
		}
		s.hideError = errors.New("it doesn't keep its settings")
	}

	v := &virtualController{
		bus:     bus,
		real:    real,
		hidden:  hidden,
		visible: s.hideError,
		closed:  make(chan struct{}),
		done:    make(chan struct{}, 2),
	}
	if v.visible == nil && contains(nodeOf(real.instance).drivers(), steamDriver) {
		v.visible = ErrSteamDriver
	} else if v.visible == nil && s.restartError != nil {
		v.visible = ErrStillOpen
	}
	if err := v.plugIn(s.lastSerial); err != nil {
		bus.close()
		return nil, fmt.Errorf("can't create a virtual controller: %w", err)
	}
	s.lastSerial = v.serial
	keepResponsive()
	go v.forwardRumble()
	go v.lookAfter()
	return v, nil
}

// plugIn connects the virtual controller. The serial numbers may be in use by other programs, so it
// takes the first one that works.
//
// It takes turns between 1 and 4. A program that has slept as well still has the last controller
// open, and until it lets go, Windows can't set up another one with the same number.
func (v *virtualController) plugIn(last uint32) (err error) {
	for i := range uint32(16) {
		v.serial = (last%4+i)%16 + 1
		message := vigemPlugInMessage{
			vigemTarget: vigemTarget{16, v.serial},
			Vendor:      virtualVendor,
			Product:     virtualProduct,
		}
		if err = v.bus.call(vigemPlugIn, message, nil); err == nil {
			v.plugged = time.Now()
			return nil
		}
	}
	return err
}

// Write implements Sink.
func (v *virtualController) Write(s State) error {
	if v.outdated.Load() {
		return ErrRestarting
	}
	return v.submit(s)
}

func (v *virtualController) submit(s State) error {
	report := vigemReport{
		vigemTarget:  vigemTarget{20, v.serial},
		Buttons:      s.Buttons,
		LeftTrigger:  floatToTrigger(s.LeftTrigger),
		RightTrigger: floatToTrigger(s.RightTrigger),
		LeftX:        floatToAxis(s.Left.X),
		LeftY:        floatToAxis(s.Left.Y),
		RightX:       floatToAxis(s.Right.X),
		RightY:       floatToAxis(s.Right.Y),
	}
	if !v.ready && report == (vigemReport{vigemTarget: report.vigemTarget}) {
		// ViGEmBus begins with a state in which nothing is pressed. If it gets the same one again, it
		// says that all is well, even if Windows has not set up the controller yet.
		report.LeftX = 1
	}
	err := v.bus.call(vigemSubmit, report, nil)
	switch {
	case err == nil:
		v.ready = true
	case !v.ready && time.Since(v.plugged) < setUpTime:
		return ErrStarting
	case errors.Is(err, errNotFetched):
		return nil // the next state replaces this one
	}
	return err
}

// Visible implements Sink.
func (v *virtualController) Visible() error { return v.visible }

// open connects to the virtual controller like a game does. It returns nil as long as that doesn't
// work.
func (v *virtualController) open() *device {
	instance := fmt.Sprintf(`USB\VID_%04X&PID_%04X\%02d`, virtualVendor, virtualProduct, v.serial)
	for _, path := range interfaces(xusbInterface) {
		if strings.EqualFold(instanceOf(path), instance) {
			if d, err := openDevice(path); err == nil {
				return d
			}
		}
	}
	return nil
}

// Close implements Sink.
func (v *virtualController) Close() error {
	close(v.closed)
	for running := 2; running > 0; {
		v.bus.cancel() // more than once, because they may just start another request
		select {
		case <-v.done:
			running--
		case <-time.After(10 * time.Millisecond):
		}
	}
	v.real.rumble(0, 0)
	setPlayer(v.real.device, 0)

	if v.ready {
		return v.unplug()
	}
	// ViGEmBus can't unplug what Windows has not set up yet. It would stay forever.
	go func() {
		for errors.Is(v.submit(State{}), ErrStarting) {
			time.Sleep(time.Second / 20)
		}
		v.unplug()
	}()
	return nil
}

func (v *virtualController) unplug() error {
	defer v.bus.close()
	return v.bus.call(vigemUnplug, vigemTarget{8, v.serial}, nil)
}

// forwardRumble passes the vibration on to the real controller. The driver answers each time a
// game changes it.
func (v *virtualController) forwardRumble() {
	defer func() { v.done <- struct{}{} }()
	for {
		message := vigemRumble{vigemTarget: vigemTarget{12, v.serial}}
		if err := v.bus.call(vigemAwaitRumble, message, &message); err == nil {
			v.real.rumble(message.Large, message.Small)
			continue
		}
		select { // Windows may not have set it up yet
		case <-v.closed:
			return
		case <-time.After(lookEvery):
		}
	}
}

// lookEvery is the pause between two looks after the virtual controller.
const lookEvery = time.Second / 4

// lookAfter does what has to be repeated now and then.
//
// It makes the virtual controller player 1 and the real one player 2, because many games only
// listen to player 1. Windows numbers controllers in the order in which they appear, and a built-in
// one is always there first. Any program that uses controllers may do the numbering.
//
// It also notices when HidHide becomes available, because the user has installed it or closed its
// window, and when Windows finds another part of the controller.
func (v *virtualController) lookAfter() {
	defer func() { v.done <- struct{}{} }()
	waiting := len(v.hidden) == 0 && !hidHideReady()
	var own *device
	for {
		select {
		case <-v.closed:
			if own != nil {
				own.close()
			}
			return
		case <-time.After(lookEvery):
		}
		if own == nil {
			own = v.open()
		}
		if own != nil && player(own) != 0 {
			setPlayer(v.real.device, 1)
			setPlayer(own, 0)
		}
		if waiting && hidHideReady() || len(v.hidden) > 0 &&
			len(without(nodeOf(v.real.instance).family(), v.hidden...)) > 0 {
			v.outdated.Store(true)
		}
	}
}

// keepResponsive stops Windows from slowing this program down while a game is in front of it.
func keepResponsive() {
	const (
		highPriority          = 0x80
		powerThrottling       = 4
		executionSpeed        = 1
		ignoreTimerResolution = 4
	)
	self, err := syscall.GetCurrentProcess()
	if err != nil {
		return
	}
	setPriorityClass.Call(uintptr(self), highPriority)
	// Named by the second value, switched off by the third.
	state := [3]uint32{1, executionSpeed | ignoreTimerResolution, 0}
	setProcessInformation.Call(uintptr(self), powerThrottling, uintptr(unsafe.Pointer(&state)), 12)
}
