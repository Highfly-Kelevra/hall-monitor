// Hall Monitor measures the sticks of a controller and gives games a corrected version.
//
// It runs a small web server that only this computer can reach. The page in the browser shows
// the sticks, leads through the calibration and switches the correction on and off.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/Highfly-Kelevra/hall-monitor/internal/app"
	"github.com/Highfly-Kelevra/hall-monitor/internal/calib"
	"github.com/Highfly-Kelevra/hall-monitor/internal/demo"
	"github.com/Highfly-Kelevra/hall-monitor/internal/pad"
	"github.com/Highfly-Kelevra/hall-monitor/internal/service"
	"github.com/Highfly-Kelevra/hall-monitor/internal/web"
)

// options are the wishes from the command line.
type options struct {
	background bool
	demo       bool
	data       string
	port       int
}

func main() {
	log.SetFlags(0)
	var o options
	flag.BoolVar(&o.background, "background", false, "don't open the page, for example when the computer starts")
	flag.BoolVar(&o.demo, "demo", false, "use a simulated controller with typical faults")
	flag.StringVar(&o.data, "data", "", "folder for the calibration (default: the usual one for settings)")
	flag.IntVar(&o.port, "port", 4255, "port of the page (4255 spells HALL on a phone)")
	version := flag.Bool("version", false, "print the version")
	flag.Parse()

	if *version {
		fmt.Println(web.Version())
		return
	}
	if o.background && service.Run(o.run) {
		return
	}
	// Closing the window counts as SIGTERM on Windows.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := o.run(ctx); err != nil {
		log.Fatal(err)
	}
}

// run works until the context ends.
func (o options) run(ctx context.Context) error {
	a, cleanUp, err := o.newApp()
	if err != nil {
		return err
	}
	defer cleanUp()

	address := fmt.Sprintf("127.0.0.1:%d", o.port)
	page := "http://" + address
	listener, err := net.Listen("tcp", address)
	if err != nil {
		// Most likely, the program is already running. Then its page is all that is needed.
		if !o.background {
			open(page)
		}
		return fmt.Errorf("can't start a second time: %w", err)
	}
	server := &http.Server{Handler: web.Handler(a, address)}
	go server.Serve(listener)

	fmt.Printf("Hall Monitor %s\n\nThe page is at %s\n", web.Version(), page)
	if !o.background {
		fmt.Println("Keep this window open while you play. Close it to get the original controller back.")
		open(page)
	}
	a.Run(ctx)
	return nil
}

// newApp connects everything. The returned function has to be called at the end.
func (o options) newApp() (a *app.App, cleanUp func(), err error) {
	if o.demo {
		// The demo must not leave anything behind.
		temporary, err := os.MkdirTemp("", "hall-monitor")
		if err != nil {
			return nil, nil, err
		}
		controller := demo.New()
		a = app.New(controller, app.Store{Folder: temporary})
		go guide(controller, a)
		return a, func() { os.RemoveAll(temporary) }, nil
	}
	if o.data == "" {
		folder, err := os.UserConfigDir()
		if err != nil {
			return nil, nil, err
		}
		o.data = filepath.Join(folder, "hall-monitor")
	}
	return app.New(pad.System(o.data), app.Store{Folder: o.data}), func() {}, nil
}

// guide tells the simulated thumbs what the calibration is waiting for.
func guide(controller *demo.Controller, a *app.App) {
	for range time.Tick(50 * time.Millisecond) {
		var task calib.Task
		if progress := a.Status().Calibration; progress != nil {
			task = progress.Task
		}
		controller.Do(task)
	}
}

// open shows a page in the browser.
func open(page string) {
	command := exec.Command("xdg-open", page)
	if runtime.GOOS == "windows" {
		command = exec.Command("rundll32", "url.dll,FileProtocolHandler", page)
	}
	if err := command.Start(); err != nil && !errors.Is(err, exec.ErrNotFound) {
		log.Print(err)
	}
}
