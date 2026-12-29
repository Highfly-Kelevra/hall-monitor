package pad

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// hardware plays the part of a real controller. It answers the requests that the kernel would
// otherwise pass on to the driver of the controller.
type hardware struct {
	file    *os.File
	uploads chan effect
	plays   chan event
}

func plugIn(t *testing.T) *hardware {
	t.Helper()
	file, err := os.OpenFile("/dev/uinput", os.O_RDWR, 0)
	if err != nil {
		t.Skip("this test needs access to /dev/uinput:", err)
	}
	t.Cleanup(func() { file.Close() })
	id := inputID{bus: 3, vendor: 0x1234, product: 0x5678}
	if err := createGamepad(file, "Test controller", id); err != nil {
		t.Fatal(err)
	}

	// The kernel also stops an effect before it erases it, so there may be more than one event.
	h := &hardware{file, make(chan effect, 8), make(chan event, 8)}
	go readEvents(file, func(e event) {
		switch {
		case e.kind == evUinput && e.code == uinputUpload:
			upload := effectUpload{request: uint32(e.value)}
			ioctlWith(file, beginUpload, &upload)
			ioctlWith(file, endUpload, &upload)
			h.uploads <- upload.effect
		case e.kind == evUinput && e.code == uinputErase:
			erase := effectErase{request: uint32(e.value)}
			ioctlWith(file, beginErase, &erase)
			ioctlWith(file, endErase, &erase)
		case e.kind == evFF:
			h.plays <- e
		}
	})
	return h
}

// openByName opens a controller like a game does.
func openByName(t *testing.T, name string) *gamepad {
	t.Helper()
	paths, _ := filepath.Glob("/dev/input/event*")
	for _, path := range paths {
		file, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			continue
		}
		g := &gamepad{file: file, axes: map[uint16]axisInfo{}}
		if g.identify(); g.name == name {
			t.Cleanup(func() { file.Close() })
			go g.follow()
			return g
		}
		file.Close()
	}
	t.Fatalf("there is no %q", name)
	return nil
}

// find returns the real controllers. There have to be exactly as many as the test has plugged in.
func find(t *testing.T, count int) []Source {
	t.Helper()
	sources, err := System("").Find()
	if err != nil || len(sources) != count {
		t.Fatalf("found %d controllers instead of %d: %v", len(sources), count, err)
	}
	return sources
}

// wait gives the kernel some time to pass an event on.
func wait(t *testing.T, what string, happened func() bool) {
	t.Helper()
	for range 200 {
		if happened() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("waited in vain:", what)
}

// sees says whether a controller is in a state, apart from tiny rounding errors.
func sees(source Source, want State) func() bool {
	return func() bool {
		got, err := source.Read()
		return err == nil && got.Buttons == want.Buttons &&
			got.Left.Sub(want.Left).Len() < 0.001 && got.Right.Sub(want.Right).Len() < 0.001 &&
			max(got.LeftTrigger-want.LeftTrigger, want.LeftTrigger-got.LeftTrigger) < 0.003 &&
			max(got.RightTrigger-want.RightTrigger, want.RightTrigger-got.RightTrigger) < 0.003
	}
}

func TestVirtualControllerReplacesTheRealOne(t *testing.T) {
	real := plugIn(t)
	bystander := openByName(t, "Test controller") // a program that opened it before us

	source := find(t, 1)[0]
	defer source.Close()
	if source.ID() != "1234-5678" || source.Name() != "Test controller" {
		t.Errorf("opened %q (%s)", source.Name(), source.ID())
	}

	moved := []event{
		{kind: evAbs, code: absX, value: 32767},
		{kind: evAbs, code: absRY, value: -32768},
		{kind: evAbs, code: absZ, value: 255},
		{kind: evAbs, code: absHat0Y, value: -1},
		{kind: evKey, code: btnSouth, value: 1},
	}
	want := State{Left: Vec{X: 1}, Right: Vec{Y: 1}, LeftTrigger: 1, Buttons: A | DpadUp}
	writeEvents(real.file, moved)
	wait(t, "the state of the real controller", sees(source, want))

	sink, err := System("").Replace(source)
	if err != nil {
		t.Fatal(err)
	}
	if sink.Visible() != nil {
		t.Error("games would see two controllers")
	}
	game := openByName(t, virtualName)

	t.Run("state", func(t *testing.T) {
		want := State{
			Left: Vec{-0.25, 0.5}, Right: Vec{0.75, -1}, LeftTrigger: 0.2, RightTrigger: 1,
			Buttons: B | Y | Start | Guide | LeftStick | RightShoulder | DpadLeft | DpadDown,
		}
		if err := sink.Write(want); err != nil {
			t.Fatal(err)
		}
		wait(t, "the state of the virtual controller", sees(game, want))
	})

	t.Run("exclusive", func(t *testing.T) {
		writeEvents(real.file, []event{{kind: evAbs, code: absX, value: 0}})
		wait(t, "the new state", sees(source, State{
			Right: want.Right, LeftTrigger: 1, Buttons: want.Buttons,
		}))
		if !sees(bystander, want)() {
			t.Error("other programs still see the real controller")
		}
	})

	t.Run("rumble", func(t *testing.T) {
		e := effect{kind: ffRumble, id: -1, length: 500, strong: 0x8000, weak: 0x4000}
		if err := ioctlWith(game.file, uploadEffect, &e); err != nil {
			t.Fatal(err)
		}
		if got := <-real.uploads; got.strong != e.strong || got.weak != e.weak || got.length != e.length {
			t.Errorf("the real controller got %+v, want %+v", got, e)
		}
		writeEvents(game.file, []event{{kind: evFF, code: uint16(e.id), value: 1}})
		if got := <-real.plays; got.value != 1 {
			t.Errorf("the vibration was not started: %+v", got)
		}
		if err := ioctl(game.file, eraseEffect, uintptr(e.id)); err != nil {
			t.Error(err)
		}
	})

	if err := sink.Close(); err != nil {
		t.Error(err)
	}
	wait(t, "the end of the virtual controller", func() bool {
		_, err := game.Read()
		return err != nil
	})
	writeEvents(real.file, []event{{kind: evAbs, code: absX, value: 32767}, {kind: evKey, code: btnSouth}})
	want.Buttons = DpadUp
	wait(t, "the real controller to be visible again", sees(bystander, want))

	real.file.Close()
	wait(t, "an error after unplugging", func() bool {
		_, err := source.Read()
		return err != nil
	})
	find(t, 0)
}

func TestFindReturnsAllControllers(t *testing.T) {
	plugIn(t)
	plugIn(t)
	for _, source := range find(t, 2) {
		source.Close()
	}
}
