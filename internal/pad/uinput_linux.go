package pad

import (
	"errors"
	"fmt"
	"math"
	"os"
	"syscall"
)

// virtualID makes games treat the virtual controller like one for the Xbox One.
var virtualID = inputID{bus: 3, vendor: 0x045e, product: 0x02ea, version: 0x0301}

// virtualGamepad is a controller that exists only in software.
type virtualGamepad struct {
	file *os.File
	real *gamepad
	last map[uint16]int32 // the axes and buttons as games know them
	done chan struct{}    // closed when no more vibration is forwarded

	// effects translates the vibrations that games upload to those of the real controller.
	effects map[int16]int16
}

// Replace implements Driver.
func (system) Replace(source Source) (Sink, error) {
	file, err := os.OpenFile("/dev/uinput", os.O_RDWR, 0)
	if errors.Is(err, os.ErrPermission) {
		return nil, ErrNoUinput
	} else if err != nil {
		return nil, err
	}
	v := &virtualGamepad{
		file:    file,
		real:    source.(*gamepad),
		last:    map[uint16]int32{},
		done:    make(chan struct{}),
		effects: map[int16]int16{},
	}
	if err := createGamepad(file, virtualName, virtualID); err != nil {
		file.Close()
		return nil, fmt.Errorf("can't create a virtual controller: %w", err)
	}
	// From now on, the real controller only talks to this program.
	if err := ioctl(v.real.file, grab, 1); err != nil {
		file.Close()
		return nil, fmt.Errorf("another program already uses the controller: %w", err)
	}
	go v.forwardRumble()
	return v, nil
}

// createGamepad tells the kernel what the controller can do, and connects it. It disappears when
// the file is closed.
func createGamepad(file *os.File, name string, id inputID) error {
	allow := func(request uintptr, codes ...uintptr) (err error) {
		for _, code := range codes {
			err = errors.Join(err, ioctl(file, request, code))
		}
		return err
	}
	err := allow(allowType, evKey, evAbs, evFF)
	err = errors.Join(err, allow(allowEffect, ffRumble))
	for _, b := range buttonCodes {
		if b.button&(DpadUp|DpadDown|DpadLeft|DpadRight) == 0 { // these are on the hat
			err = errors.Join(err, allow(allowButton, uintptr(b.code)))
		}
	}

	axis := func(info axisInfo, codes ...uint16) {
		for _, code := range codes {
			err = errors.Join(err, allow(allowAxis, uintptr(code)))
			err = errors.Join(err, ioctlWith(file, setupAxis, &axisSetup{code, info}))
		}
	}
	axis(axisInfo{minimum: math.MinInt16, maximum: math.MaxInt16}, absX, absY, absRX, absRY)
	axis(axisInfo{maximum: math.MaxUint8}, absZ, absRZ)
	axis(axisInfo{minimum: -1, maximum: 1}, absHat0X, absHat0Y)

	setup := deviceSetup{id: id, effects: 16}
	copy(setup.name[:], name)
	err = errors.Join(err, ioctlWith(file, setupDevice, &setup))
	return errors.Join(err, ioctl(file, createDevice, 0))
}

// Write implements Sink. It sends only what has changed.
func (v *virtualGamepad) Write(s State) error {
	var events []event
	set := func(kind, code uint16, value int32) {
		if v.last[code] != value {
			v.last[code] = value
			events = append(events, event{kind: kind, code: code, value: value})
		}
	}
	pressed := func(b Buttons) int32 {
		if s.Buttons&b != 0 {
			return 1
		}
		return 0
	}

	set(evAbs, absX, int32(floatToAxis(s.Left.X)))
	set(evAbs, absY, -int32(floatToAxis(s.Left.Y))) // Linux counts downwards
	set(evAbs, absRX, int32(floatToAxis(s.Right.X)))
	set(evAbs, absRY, -int32(floatToAxis(s.Right.Y)))
	set(evAbs, absZ, int32(floatToTrigger(s.LeftTrigger)))
	set(evAbs, absRZ, int32(floatToTrigger(s.RightTrigger)))
	set(evAbs, absHat0X, pressed(DpadRight)-pressed(DpadLeft))
	set(evAbs, absHat0Y, pressed(DpadDown)-pressed(DpadUp))
	for _, b := range buttonCodes {
		if b.button&(DpadUp|DpadDown|DpadLeft|DpadRight) == 0 {
			set(evKey, b.code, pressed(b.button))
		}
	}
	if len(events) == 0 {
		return nil
	}
	return writeEvents(v.file, events)
}

// Visible implements Sink. Games may still list the real controller, but it stays silent.
func (v *virtualGamepad) Visible() error { return nil }

// Close implements Sink.
func (v *virtualGamepad) Close() error {
	err := v.file.Close() // this also removes the virtual controller
	<-v.done
	for _, id := range v.effects {
		ioctl(v.real.file, eraseEffect, uintptr(id))
	}
	ioctl(v.real.file, grab, 0)
	return err
}

// forwardRumble passes vibrations on to the real controller. Games first upload an effect, then
// start and stop it, and erase it in the end.
func (v *virtualGamepad) forwardRumble() {
	defer close(v.done)
	readEvents(v.file, func(e event) {
		switch {
		case e.kind == evUinput && e.code == uinputUpload:
			upload := effectUpload{request: uint32(e.value)}
			if err := ioctlWith(v.file, beginUpload, &upload); err != nil {
				return
			}
			upload.result = v.upload(upload.effect)
			ioctlWith(v.file, endUpload, &upload)

		case e.kind == evUinput && e.code == uinputErase:
			erase := effectErase{request: uint32(e.value)}
			if err := ioctlWith(v.file, beginErase, &erase); err != nil {
				return
			}
			if id, ok := v.effects[int16(erase.id)]; ok {
				ioctl(v.real.file, eraseEffect, uintptr(id))
				delete(v.effects, int16(erase.id))
			}
			ioctlWith(v.file, endErase, &erase)

		case e.kind == evFF:
			if id, ok := v.effects[int16(e.code)]; ok {
				writeEvents(v.real.file, []event{{kind: evFF, code: uint16(id), value: e.value}})
			}
		}
	})
}

// upload hands an effect to the real controller. It returns 0 or an error number.
func (v *virtualGamepad) upload(e effect) int32 {
	virtual := e.id
	e.id = -1 // a new effect
	if id, ok := v.effects[virtual]; ok {
		e.id = id // a change of a known one
	}
	if err := ioctlWith(v.real.file, uploadEffect, &e); err != nil {
		var errno syscall.Errno
		if errors.As(err, &errno) {
			return -int32(errno)
		}
		return -int32(syscall.EIO)
	}
	v.effects[virtual] = e.id
	return 0
}
