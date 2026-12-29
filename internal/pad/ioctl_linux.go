package pad

import (
	"os"
	"syscall"
	"unsafe"
)

// Directions of a request, seen from the program.
const (
	none      = 0
	write     = 1
	read      = 2
	readWrite = read | write
)

// request returns the number of an ioctl, like the macro _IOC of Linux.
func request(direction, group, number, size uintptr) uintptr {
	return direction<<30 | size<<16 | group<<8 | number
}

// Requests to an input device (E) and to uinput (U).
var (
	getID        = request(read, 'E', 0x02, unsafe.Sizeof(inputID{}))
	getName      = request(read, 'E', 0x06, 80)
	getPressed   = request(read, 'E', 0x18, unsafe.Sizeof(bitset{}))
	getCodes     = request(read, 'E', 0x20, unsafe.Sizeof(bitset{}))   // plus the event type
	getAxis      = request(read, 'E', 0x40, unsafe.Sizeof(axisInfo{})) // plus the axis
	uploadEffect = request(write, 'E', 0x80, unsafe.Sizeof(effect{}))
	eraseEffect  = request(write, 'E', 0x81, 4)
	grab         = request(write, 'E', 0x90, 4)
	createDevice = request(none, 'U', 1, 0)
	setupDevice  = request(write, 'U', 3, unsafe.Sizeof(deviceSetup{}))
	setupAxis    = request(write, 'U', 4, unsafe.Sizeof(axisSetup{}))
	allowType    = request(write, 'U', 100, 4)
	allowButton  = request(write, 'U', 101, 4)
	allowAxis    = request(write, 'U', 103, 4)
	allowEffect  = request(write, 'U', 107, 4)
	beginUpload  = request(readWrite, 'U', 200, unsafe.Sizeof(effectUpload{}))
	endUpload    = request(write, 'U', 201, unsafe.Sizeof(effectUpload{}))
	beginErase   = request(readWrite, 'U', 202, unsafe.Sizeof(effectErase{}))
	endErase     = request(write, 'U', 203, unsafe.Sizeof(effectErase{}))
)

// Types and codes of events. The names are the ones of linux/input-event-codes.h.
const (
	evSyn    = 0x00
	evKey    = 0x01
	evAbs    = 0x03
	evFF     = 0x15
	evUinput = 0x0101

	synReport  = 0
	synDropped = 3

	absX     = 0x00
	absY     = 0x01
	absZ     = 0x02
	absRX    = 0x03
	absRY    = 0x04
	absRZ    = 0x05
	absHat0X = 0x10
	absHat0Y = 0x11

	btnSouth = 0x130

	ffRumble = 0x50

	uinputUpload = 1
	uinputErase  = 2
)

// The structures below have the same layout as the ones of the kernel on 64 bit systems.

type event struct {
	time  syscall.Timeval
	kind  uint16
	code  uint16
	value int32
}

type inputID struct {
	bus, vendor, product, version uint16
}

type axisInfo struct {
	value, minimum, maximum, fuzz, flat, resolution int32
}

type axisSetup struct {
	axis uint16
	info axisInfo
}

type deviceSetup struct {
	id      inputID
	name    [80]byte
	effects uint32
}

type effect struct {
	kind      uint16
	id        int16
	direction uint16
	trigger   [2]uint16
	length    uint16
	delay     uint16
	_         uint16
	strong    uint16
	weak      uint16
	_         [28]byte
}

type effectUpload struct {
	request uint32
	result  int32
	effect  effect
	old     effect
}

type effectErase struct {
	request uint32
	result  int32
	id      uint32
}

// bitset has one bit for each code of an event type.
type bitset [96]byte

func (b *bitset) has(code int) bool { return b[code/8]&(1<<(code%8)) != 0 }

// ioctl sends a request whose argument is a plain number.
func ioctl(f *os.File, request, argument uintptr) error {
	return control(f, func(fd uintptr) error {
		_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, request, argument)
		return result(errno)
	})
}

// ioctlWith sends a request with a structure, which the kernel may change.
func ioctlWith[T any](f *os.File, request uintptr, argument *T) error {
	return control(f, func(fd uintptr) error {
		_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, request, uintptr(unsafe.Pointer(argument)))
		return result(errno)
	})
}

// control runs a function with the number of an open file.
func control(f *os.File, run func(fd uintptr) error) (err error) {
	connection, err := f.SyscallConn()
	if err != nil {
		return err
	}
	if failed := connection.Control(func(fd uintptr) { err = run(fd) }); failed != nil {
		return failed
	}
	return err
}

func result(errno syscall.Errno) error {
	if errno != 0 {
		return errno
	}
	return nil
}

// readEvents waits for events and passes them on until the device is gone.
func readEvents(f *os.File, handle func(event)) error {
	var events [64]event
	buffer := unsafe.Slice((*byte)(unsafe.Pointer(&events)), unsafe.Sizeof(events))
	for {
		n, err := f.Read(buffer)
		if err != nil {
			return err
		}
		for _, e := range events[:n/int(unsafe.Sizeof(events[0]))] {
			handle(e)
		}
	}
}

// writeEvents sends events followed by the mark that ends a report.
func writeEvents(f *os.File, events []event) error {
	events = append(events, event{kind: evSyn, code: synReport})
	_, err := f.Write(unsafe.Slice((*byte)(unsafe.Pointer(&events[0])),
		uintptr(len(events))*unsafe.Sizeof(events[0])))
	return err
}
