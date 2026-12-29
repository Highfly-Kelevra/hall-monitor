package pad

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Diagnose implements Driver.
func (system) Diagnose(w io.Writer) {
	paths, _ := filepath.Glob("/dev/input/event*")
	fmt.Fprintf(w, "Input devices: %d\n", len(paths))
	for _, path := range paths {
		file, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			fmt.Fprintf(w, "\n  %v\n", err)
			continue
		}
		g := &gamepad{file: file, axes: map[uint16]axisInfo{}}
		if g.identify() {
			g.refresh()
			fmt.Fprintf(w, "\n  %s: %s (%s)\n", path, g.name, g.ID())
			fmt.Fprintf(w, "  axes:  %+v\n", g.axes)
			fmt.Fprintf(w, "  state: %+v\n", g.state)
		}
		file.Close()
	}

	file, err := os.OpenFile("/dev/uinput", os.O_RDWR, 0)
	if err != nil {
		fmt.Fprintf(w, "\nuinput: %v\n", err)
		return
	}
	file.Close()
	fmt.Fprintln(w, "\nuinput: ok")
}
