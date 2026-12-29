package web

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Highfly-Kelevra/hall-monitor/internal/app"
	"github.com/Highfly-Kelevra/hall-monitor/internal/demo"
)

// start runs the whole program with the simulated controller.
func start(t *testing.T) (*app.App, *httptest.Server) {
	a := app.New(demo.New(), app.Store{Folder: t.TempDir()})
	ctx, stop := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		a.Run(ctx)
		close(stopped)
	}()

	server := httptest.NewUnstartedServer(nil)
	server.Config.Handler = Handler(a, server.Listener.Addr().String())
	server.Start()
	t.Cleanup(func() {
		server.CloseClientConnections()
		server.Close()
		stop()
		<-stopped
	})
	for a.Status().Controller == "" {
		time.Sleep(time.Millisecond)
	}
	return a, server
}

func post(t *testing.T, url, body string, change func(*http.Request)) int {
	t.Helper()
	request, err := http.NewRequest("POST", url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if change != nil {
		change(request)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	return response.StatusCode
}

func TestPageAndStatus(t *testing.T) {
	_, server := start(t)
	for path, want := range map[string]string{
		"/": "Hall Monitor", "/style.css": "--paper", "/app.js": "EventSource", "/icon.svg": "<svg",
		"/diagnosis": "is simulated",
	} {
		response, err := http.Get(server.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		content, _ := io.ReadAll(response.Body)
		response.Body.Close()
		if response.StatusCode != http.StatusOK || !strings.Contains(string(content), want) {
			t.Errorf("%s: %s, %q", path, response.Status, content)
		}
	}

	response, err := http.Get(server.URL + "/status")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	lines := bufio.NewScanner(response.Body)
	for range 3 {
		lines.Scan()
		data, found := strings.CutPrefix(lines.Text(), "data: ")
		var status app.Status
		if err := json.Unmarshal([]byte(data), &status); !found || err != nil || status.Controller == "" {
			t.Fatalf("got %q: %v", lines.Text(), err)
		}
		lines.Scan() // an empty line ends each message
	}
}

func TestCommands(t *testing.T) {
	a, server := start(t)
	command := func(path, body string, want int) {
		t.Helper()
		if got := post(t, server.URL+path, body, nil); got != want {
			t.Errorf("%s: got %d, want %d", path, got, want)
		}
	}

	command("/settings", `{"edge": 1}`, http.StatusBadRequest) // there is no profile yet
	command("/calibrate", "", http.StatusNoContent)
	if a.Status().Calibration == nil {
		t.Fatal("the calibration doesn't start")
	}
	for a.Status().Calibration != nil {
		command("/skip", "", http.StatusNoContent)
	}
	command("/calibrate", "", http.StatusNoContent)
	command("/cancel", "", http.StatusNoContent)
	if a.Status().Calibration != nil {
		t.Error("the calibration doesn't stop")
	}

	command("/settings", `{"edge": 0.9, "deadzone": 0.1}`, http.StatusNoContent)
	if s := a.Status().Settings; s.Edge != 0.9 || s.Deadzone != 0.1 {
		t.Errorf("the settings are %+v", s)
	}
	command("/settings", `{"edge": 5}`, http.StatusBadRequest)
	command("/settings", "nonsense", http.StatusBadRequest)

	command("/correct/off", "", http.StatusNoContent)
	if a.Status().Wanted {
		t.Error("the correction doesn't stop")
	}
	command("/correct/on", "", http.StatusNoContent)
	if !a.Status().Wanted {
		t.Error("the correction doesn't start again")
	}
}

func TestOtherWebsitesHaveNoAccess(t *testing.T) {
	a, server := start(t)
	for name, change := range map[string]func(*http.Request){
		"another website": func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") },
		"an old browser":  func(r *http.Request) { r.Header.Set("Origin", "https://example.com") },
		"another name":    func(r *http.Request) { r.Host = "example.com" },
	} {
		if got := post(t, server.URL+"/calibrate", "", change); got != http.StatusForbidden {
			t.Errorf("%s: got %d", name, got)
		}
	}
	if a.Status().Calibration != nil {
		t.Error("a foreign website started a calibration")
	}
}
