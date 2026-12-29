package pad

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

// hidHidePath belongs to HidHide, a driver that keeps programs from opening certain devices.
// Connections that are already open keep working.
const hidHidePath = `\\.\HidHide`

// Requests to the driver.
var (
	hidHideGetPrograms = controlCode(0x8001, 2048, readAccess)
	hidHideSetPrograms = controlCode(0x8001, 2049, readAccess)
	hidHideGetDevices  = controlCode(0x8001, 2050, readAccess)
	hidHideSetDevices  = controlCode(0x8001, 2051, readAccess)
	hidHideGetActive   = controlCode(0x8001, 2052, readAccess)
	hidHideSetActive   = controlCode(0x8001, 2053, readAccess)
	hidHideGetInverse  = controlCode(0x8001, 2054, readAccess)
)

// cloak hides devices from all programs except this one, and remembers what it has changed.
//
// HidHide keeps its settings when the computer restarts. That is what makes the correction
// reliable: the real controller is already hidden while Windows starts, so no other program can
// open it first. But everything has to be undone one day, so all changes are written to a file
// before they are made.
type cloak struct {
	file string
}

// changes is the content of the file.
type changes struct {
	Program    string   `json:"program"`    // our own entry in the list of trusted programs
	Controller string   `json:"controller"` // the one that is hidden
	Hidden     []string `json:"hidden"`     // its parts that were not on the list before
	Inactive   bool     `json:"inactive"`   // HidHide was switched off
}

// settings are all settings of HidHide that matter here.
type settings struct {
	programs []string // they can see hidden devices
	devices  []string
	active   uint8
	inverse  uint8 // devices are only hidden from the programs on the list
}

// visible returns those of the devices that every program can open.
func (s settings) visible(devices []string) []string {
	if s.active == 0 {
		return devices
	}
	return without(devices, s.devices...)
}

// extend adds everything to the settings that hides a controller from all programs but this one.
//
// Windows finds the parts of a controller one after the other. Those that were there before stay
// hidden, so no program can open them first when the controller comes back.
func (c changes) extend(s settings, program, controller string, parts []string) (settings, changes) {
	s = c.undo(s)
	if controller == c.Controller {
		parts = append(slices.Clone(c.Hidden), without(parts, c.Hidden...)...)
	}
	now := changes{
		Program:    program,
		Controller: controller,
		Hidden:     without(parts, s.devices...),
		Inactive:   s.active == 0,
	}
	s.programs = append(s.programs, now.Program)
	s.devices = append(s.devices, now.Hidden...)
	s.active = 1
	return s, now
}

// undo returns the settings as they were without the changes.
func (c changes) undo(s settings) settings {
	s.programs = without(s.programs, c.Program)
	s.devices = without(s.devices, c.Hidden...)
	if c.Inactive {
		s.active = 0
	}
	return s
}

// hide keeps all other programs from opening the parts of a controller. It returns everything that
// is hidden now, and the parts that were visible before. Programs may already have opened those.
func (c cloak) hide(controller string, parts []string) (hidden, exposed []string, err error) {
	self := programName()
	if self == "" || len(parts) == 0 {
		return nil, nil, errors.New("Windows doesn't tell the names of the program and the controller")
	}
	before, err := c.recall()
	if err != nil {
		return nil, nil, err
	}
	driver, err := openHidHide()
	if err != nil {
		return nil, nil, err
	}
	defer driver.close()
	old, err := readSettings(driver)
	if err != nil {
		return nil, nil, err
	}
	if old.inverse != 0 {
		return nil, nil, errors.New("it is set up to hide controllers only from certain programs")
	}
	new, now := before.extend(old, self, controller, parts)
	if err := c.remember(now); err != nil {
		return nil, nil, err
	}
	if err := writeSettings(driver, new); err != nil {
		return nil, nil, err
	}
	return new.devices, old.visible(parts), nil
}

// trust makes sure that this program can still open what it has hidden. HidHide knows it by its
// path and by the number of its disk, and both can change.
func (c cloak) trust() error {
	before, err := c.recall()
	if err == nil && len(before.Hidden) > 0 && before.Program != programName() {
		_, _, err = c.hide(before.Controller, before.Hidden)
	}
	if errors.Is(err, ErrNoHidHide) {
		return nil // so nothing is hidden anymore
	}
	return err
}

// lift undoes everything that hide has done, no matter when that was. It returns the controller
// that is visible again.
func (c cloak) lift() (controller string, err error) {
	done, err := c.recall()
	if err != nil || done.Program == "" {
		return "", err
	}
	driver, err := openHidHide()
	if errors.Is(err, ErrNoHidHide) {
		return "", os.Remove(c.file)
	} else if err != nil {
		return "", err
	}
	defer driver.close()
	s, err := readSettings(driver)
	if err != nil {
		return "", err
	}
	if err := writeSettings(driver, done.undo(s)); err != nil {
		return "", err
	}
	return done.Controller, os.Remove(c.file)
}

// recall returns what this program has changed so far.
func (c cloak) recall() (done changes, err error) {
	data, err := os.ReadFile(c.file)
	if errors.Is(err, fs.ErrNotExist) {
		return changes{}, nil
	} else if err != nil {
		return changes{}, err
	}
	return done, json.Unmarshal(data, &done)
}

// remember writes the changes to the file and waits until they are really on the disk.
func (c cloak) remember(what changes) error {
	data, err := json.Marshal(what)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(c.file), 0o755); err != nil {
		return err
	}
	file, err := os.Create(c.file)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	return errors.Join(err, file.Sync(), file.Close())
}

// openHidHide connects to the driver. It accepts only one connection at a time, so others may have
// to finish first.
func openHidHide() (*device, error) {
	for range 20 {
		driver, err := openDevice(hidHidePath)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, ErrNoHidHide
		} else if !errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
			return driver, err
		}
		time.Sleep(50 * time.Millisecond)
	}
	return nil, ErrHidHideBusy
}

// hidHideReady tells whether HidHide is installed and nobody else uses it.
func hidHideReady() bool {
	driver, err := openDevice(hidHidePath)
	if err != nil {
		return false
	}
	driver.close()
	return true
}

func readSettings(driver *device) (s settings, err error) {
	if s.programs, err = driver.readList(hidHideGetPrograms); err != nil {
		return s, err
	}
	if s.devices, err = driver.readList(hidHideGetDevices); err != nil {
		return s, err
	}
	driver.call(hidHideGetInverse, nil, &s.inverse) // old versions don't have it
	return s, driver.call(hidHideGetActive, nil, &s.active)
}

// writeSettings trusts this program before it hides anything. Otherwise it would lock itself out
// if something goes wrong in between.
func writeSettings(driver *device, s settings) error {
	if err := driver.call(hidHideSetPrograms, joinStrings(s.programs), nil); err != nil {
		return err
	}
	if err := driver.call(hidHideSetDevices, joinStrings(s.devices), nil); err != nil {
		return err
	}
	return driver.call(hidHideSetActive, s.active, nil)
}

// contains and without ignore upper and lower case, like Windows does.
func contains(list []string, entry string) bool {
	return slices.ContainsFunc(list, func(s string) bool { return strings.EqualFold(s, entry) })
}

func without(list []string, entries ...string) []string {
	return slices.DeleteFunc(slices.Clone(list), func(s string) bool { return contains(entries, s) })
}
