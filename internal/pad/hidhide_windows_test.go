package pad

import (
	"encoding/binary"
	"reflect"
	"slices"
	"syscall"
	"testing"
)

// HidHide turns down requests that offer more room than it can handle. It has to be asked for the
// length first.
func TestReadList(t *testing.T) {
	for _, want := range [][]string{nil, {`\Device\HarddiskVolume3\Games\game.exe`, "café"}} {
		content, err := binary.Append(nil, binary.LittleEndian, joinStrings(want))
		if err != nil {
			t.Fatal(err)
		}
		got, err := readList(func(out []byte) (int, error) {
			if len(out) != 0 && len(out) != len(content) {
				return 0, syscall.EINVAL
			}
			copy(out, content)
			return len(content), nil
		})
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("got %q, %v, want %q", got, err, want)
		}
	}
}

func TestVisibleParts(t *testing.T) {
	parts := []string{"pad", "sticks"}
	s := settings{devices: []string{"PAD"}}
	if got := s.visible(parts); !slices.Equal(got, parts) {
		t.Errorf("HidHide is switched off, but only %q are visible", got)
	}
	s.active = 1
	if got := s.visible(parts); !slices.Equal(got, []string{"sticks"}) {
		t.Errorf("only the sticks are not on the list, but %q are visible", got)
	}
}

func TestHiding(t *testing.T) {
	testHiding(t, settings{programs: []string{"game.exe"}, devices: []string{"wheel"}, active: 0})
	testHiding(t, settings{programs: []string{"game.exe"}, devices: []string{"wheel"}, active: 1})
}

// testHiding hides several controllers one after the other, and undoes it each time.
func testHiding(t *testing.T, theirs settings) {
	hiding := func(devices ...string) settings {
		return settings{
			programs: []string{"game.exe", "hall-monitor.exe"},
			devices:  append([]string{"wheel"}, devices...),
			active:   1,
		}
	}
	now, done := theirs, changes{}
	for _, step := range []struct {
		name       string
		controller string
		parts      []string // that Windows has found so far
		want       settings
	}{
		{"a controller", "pad", []string{"pad", "sticks"}, hiding("pad", "sticks")},
		{"again", "pad", []string{"pad", "sticks"}, hiding("pad", "sticks")},
		{"some parts come later", "pad", []string{"PAD"}, hiding("pad", "sticks")},
		{"one more part", "pad", []string{"pad", "sticks", "buttons"}, hiding("pad", "sticks", "buttons")},
		{"another controller", "wheel", []string{"wheel", "pedals"}, hiding("pedals")},
	} {
		now, done = done.extend(now, "hall-monitor.exe", step.controller, step.parts)
		if !reflect.DeepEqual(now, step.want) {
			t.Errorf("%s: got %+v, want %+v", step.name, now, step.want)
		}
		if got := done.undo(now); !reflect.DeepEqual(got, theirs) {
			t.Errorf("%s: undone, it is %+v instead of %+v", step.name, got, theirs)
		}
	}
}
