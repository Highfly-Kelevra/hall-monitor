package pad

import (
	"fmt"
	"io"
)

// Diagnose implements Driver.
func (s *system) Diagnose(w io.Writer) {
	paths := interfaces(xusbInterface)
	fmt.Fprintf(w, "Xbox controllers: %d\n", len(paths))
	for _, path := range paths {
		c := &xboxController{instance: instanceOf(path)}
		fmt.Fprintf(w, "\n  path:    %s\n", path)
		fmt.Fprintf(w, "  real:    %v\n", c.real())
		for i, instance := range nodeOf(c.instance).family() {
			fmt.Fprintf(w, "  part %d:  %s %s\n", i+1, instance, nodeOf(instance).drivers())
		}
		var err error
		if c.device, err = openDevice(path); err != nil {
			fmt.Fprintf(w, "  open:    %v\n", err)
			continue
		}
		if err := c.device.call(xusbGetInfo, nil, &c.info); err != nil {
			fmt.Fprintf(w, "  info:    %v\n", err)
		}
		fmt.Fprintf(w, "  model:   %s, version %04x\n", c.ID(), c.info.Version)
		fmt.Fprintf(w, "  player:  %d\n", player(c.device)+1)
		state, err := c.Read()
		fmt.Fprintf(w, "  state:   %+v %v\n", state, err)
		c.Close()
	}

	bus, err := openViGEm()
	fmt.Fprintf(w, "\nViGEmBus: %s\n", status(err))
	if err == nil {
		bus.close()
	}

	driver, err := openHidHide()
	fmt.Fprintf(w, "HidHide:  %s\n", status(err))
	if err == nil {
		settings, err := readSettings(driver)
		driver.close()
		fmt.Fprintf(w, "  settings: %s\n", status(err))
		fmt.Fprintf(w, "  active:   %d, inverse: %d\n", settings.active, settings.inverse)
		fmt.Fprintf(w, "  hidden:   %q\n", settings.devices)
		fmt.Fprintf(w, "  trusted:  %q\n", settings.programs)
	}
	fmt.Fprintf(w, "  this is:  %q\n", programName())
	fmt.Fprintf(w, "  hiding:   %s\n", status(s.hideError))
	fmt.Fprintf(w, "  restart:  %s\n", status(s.restartError))
}

// status describes an error, or the lack of one.
func status(err error) string {
	if err != nil {
		return err.Error()
	}
	return "ok"
}
