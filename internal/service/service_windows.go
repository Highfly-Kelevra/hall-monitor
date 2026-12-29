// Package service lets Windows run the program in the background, from the start of the computer
// until it is switched off.
package service

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

// The functions of Windows that the standard library doesn't offer.
var (
	advapi32        = syscall.NewLazyDLL(filepath.Join(os.Getenv("SystemRoot"), "System32", "advapi32.dll"))
	startDispatcher = advapi32.NewProc("StartServiceCtrlDispatcherW")
	registerHandler = advapi32.NewProc("RegisterServiceCtrlHandlerExW")
	setStatus       = advapi32.NewProc("SetServiceStatus")
)

// What Windows can ask for.
const (
	stop     = 1
	shutdown = 5
)

// The states of a service.
const (
	stopped     = 1
	stopPending = 3
	running     = 4
)

// status tells Windows what the service is doing.
type status struct {
	kind         uint32
	state        uint32
	accepts      uint32
	exitCode     uint32
	specificCode uint32
	checkPoint   uint32
	waitHint     uint32 // in milliseconds
}

// entry is a line in the table of services that a program contains.
type entry struct {
	name *uint16
	main uintptr
}

// Run runs a function as a service until Windows stops it. If Windows didn't start this program
// as a service, it returns false right away.
func Run(program func(context.Context) error) bool {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var handle uintptr
	report := func(state uint32) {
		const ownProcess, acceptStop, acceptShutdown = 0x10, 1, 4
		s := status{kind: ownProcess, state: state}
		switch state {
		case running:
			s.accepts = acceptStop | acceptShutdown
		case stopPending:
			s.waitHint = 10_000
		}
		setStatus.Call(handle, uintptr(unsafe.Pointer(&s)))
	}

	control := syscall.NewCallback(func(request, _, _, _ uintptr) uintptr {
		switch uint32(request) {
		case stop:
			report(stopPending)
			cancel()
		case shutdown:
			// The program ends on the spot and undoes nothing. So the real controller is still
			// hidden when the computer starts the next time.
			report(stopped)
			os.Exit(0)
		}
		return 0
	})
	name := new(uint16) // is ignored, because the service has a program for itself
	main := syscall.NewCallback(func(_, _ uintptr) uintptr {
		handle, _, _ = registerHandler.Call(uintptr(unsafe.Pointer(name)), control, 0)
		report(running)
		if err := program(ctx); err != nil {
			log.Fatal(err) // Windows notices that and starts the service again
		}
		report(stopped)
		return 0
	})

	table := []entry{{name, main}, {}}
	ok, _, _ := startDispatcher.Call(uintptr(unsafe.Pointer(&table[0])))
	return ok != 0
}
