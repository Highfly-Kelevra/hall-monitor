// Package web serves the page on which the user sees and controls everything.
package web

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"runtime"
	"runtime/debug"
	"time"

	"github.com/Highfly-Kelevra/hall-monitor/internal/app"
	"github.com/Highfly-Kelevra/hall-monitor/internal/calib"
)

//go:embed static
var static embed.FS

// frame is the time between two updates of the page.
const frame = time.Second / 60

// Handler returns the page and everything that it needs. The address is the host and port of
// the server, for example 127.0.0.1:4255.
func Handler(a *app.App, address string) http.Handler {
	files, err := fs.Sub(static, "static")
	if err != nil {
		panic(err) // the folder is part of the program, so this can't happen
	}

	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(files))
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) { stream(a, w, r) })
	mux.HandleFunc("GET /diagnosis", func(w http.ResponseWriter, _ *http.Request) {
		// The correction pauses during the diagnosis, so it must not wait for the network.
		var report bytes.Buffer
		a.Diagnose(&report)
		fmt.Fprintf(w, "Hall Monitor %s on %s/%s\n\n", Version(), runtime.GOOS, runtime.GOARCH)
		report.WriteTo(w)
	})

	command := func(run func()) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			run()
			w.WriteHeader(http.StatusNoContent)
		}
	}
	mux.HandleFunc("POST /calibrate", command(a.Calibrate))
	mux.HandleFunc("POST /skip", command(a.Skip))
	mux.HandleFunc("POST /cancel", command(a.Cancel))
	mux.HandleFunc("POST /correct/on", command(func() { a.Correct(true) }))
	mux.HandleFunc("POST /correct/off", command(func() { a.Correct(false) }))
	mux.HandleFunc("POST /settings", func(w http.ResponseWriter, r *http.Request) {
		var settings calib.Settings
		err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&settings)
		if err == nil {
			err = a.Adjust(settings)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	// Other websites in the same browser must not be able to control the program.
	return onlyFrom(address, http.NewCrossOriginProtection().Handler(mux))
}

// onlyFrom refuses requests that were made for another host. A website could otherwise point
// its own name to this computer and pass for a part of the page.
func onlyFrom(address string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != address {
			http.Error(w, "wrong host", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// stream sends the status again and again until the page is closed.
func stream(a *app.App, w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	ticker := time.NewTicker(frame)
	defer ticker.Stop()
	for {
		data, err := json.Marshal(a.Status())
		if err != nil {
			return
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
			return
		}
		if err := http.NewResponseController(w).Flush(); err != nil {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		}
	}
}

// Version returns the version from which the program was built.
func Version() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}
	return "(devel)"
}
