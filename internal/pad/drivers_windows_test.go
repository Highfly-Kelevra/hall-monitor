package pad

import (
	"bytes"
	"encoding/binary"
	"reflect"
	"strings"
	"testing"
)

// The drivers check the length of every message, so it has to be exactly right.
func TestMessageSizes(t *testing.T) {
	for _, test := range []struct {
		message any
		want    int
	}{
		{xusbRequest{}, 3},
		{xusbInfo{}, 12},
		{xusbState{}, 29},
		{xusbLight{}, 3},
		{xusbCommand{}, 5},
		{vigemTarget{}, 8},
		{vigemPlugInMessage{}, 16},
		{vigemReport{}, 20},
		{vigemRumble{}, 12},
	} {
		if got := binary.Size(test.message); got != test.want {
			t.Errorf("%T has %d bytes instead of %d", test.message, got, test.want)
		}
	}
}

func TestControlCodes(t *testing.T) {
	for _, test := range []struct{ got, want uint32 }{
		{xusbGetInfo, 0x80006000},
		{xusbGetLight, 0x8000e008},
		{xusbGetState, 0x8000e00c},
		{xusbSetState, 0x8000a010},
		{vigemPlugIn, 0x2aa004},
		{vigemAwaitRumble, 0x2ae804},
		{vigemSubmit, 0x2aa808},
		{hidHideGetPrograms, 0x80016000},
		{hidHideGetActive, 0x80016010},
	} {
		if test.got != test.want {
			t.Errorf("got %#x, want %#x", test.got, test.want)
		}
	}
}

func TestStateLayout(t *testing.T) {
	answer := make([]byte, 29)
	copy(answer[11:], []byte{0x01, 0x10, 0x40, 0xff, 0xff, 0x7f, 0x00, 0x80, 0x01, 0x00, 0xfe, 0xff})
	var got xusbState
	if _, err := binary.Decode(answer, binary.LittleEndian, &got); err != nil {
		t.Fatal(err)
	}
	want := xusbState{
		Buttons: A | DpadUp, LeftTrigger: 0x40, RightTrigger: 0xff,
		LeftX: 32767, LeftY: -32768, RightX: 1, RightY: -2,
	}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestStringLists(t *testing.T) {
	want := []string{`USB\VID_045E&PID_028E\1`, "café"}
	list := joinStrings(want)
	if n := len(list); list[n-1] != 0 || list[n-2] != 0 {
		t.Error("the list doesn't end with two zeros")
	}
	if got := splitStrings(list); !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := splitStrings(joinStrings(nil)); got != nil {
		t.Errorf("got %q from an empty list", got)
	}
}

// Without a controller and without the drivers, everything has to end in a proper error. It also
// shows that Windows accepts the calls.
func TestWithoutHardware(t *testing.T) {
	if len(interfaces(xusbInterface)) > 0 {
		t.Skip("there is a controller")
	}
	driver := System(t.TempDir())
	if sources, err := driver.Find(); len(sources) != 0 || err != nil {
		t.Errorf("found %v without a controller: %v", sources, err)
	}
	if err := driver.Reveal(); err != nil {
		t.Errorf("there is nothing to reveal, but got %v", err)
	}
	if len(interfaces(vigemInterface)) == 0 {
		if _, err := openViGEm(); err != ErrNoViGEm {
			t.Errorf("got %v without the driver", err)
		}
	}
	keepResponsive()

	var report bytes.Buffer
	driver.Diagnose(&report)
	for _, part := range []string{"Xbox controllers: 0", "ViGEmBus:", "HidHide:", "pad.test.exe"} {
		if !strings.Contains(report.String(), part) {
			t.Errorf("the diagnosis doesn't contain %q:\n%s", part, &report)
		}
	}
}

// The device tree has at least a root, no matter which hardware there is.
func TestDeviceTree(t *testing.T) {
	root := nodeOf(`HTREE\ROOT\0`)
	if root == 0 {
		t.Skip("this system has no device tree")
	}
	if got := root.instance(); got != `HTREE\ROOT\0` {
		t.Errorf("the root is called %q", got)
	}
	family := root.family()
	if len(family) < 2 {
		t.Errorf("the root has no children: %q", family)
	}
	for _, instance := range family {
		for _, driver := range nodeOf(instance).drivers() {
			if strings.HasPrefix(driver, `\Driver\`) {
				return
			}
		}
	}
	t.Error("no device has a driver")
}
