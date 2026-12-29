package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Highfly-Kelevra/hall-monitor/internal/calib"
)

// Store keeps everything in a folder: what the user wants, and one profile for each model of
// controller.
type Store struct {
	Folder string
}

// Wish is what the user wants, apart from the calibration.
type Wish struct {
	Correct bool `json:"correct"` // games should see the corrected sticks
}

const wishFile = "wish"

// LoadWish returns the last wish. In the beginning, the sticks should be corrected, because that is
// what the program is for. It starts right after the first calibration.
func (s Store) LoadWish() Wish {
	w := Wish{Correct: true}
	if data, err := os.ReadFile(s.path(wishFile)); err == nil {
		json.Unmarshal(data, &w)
	}
	return w
}

// SaveWish keeps a wish for the next start.
func (s Store) SaveWish(w Wish) error { return s.write(wishFile, w) }

// Load returns the profile of a controller, or nil if it was never calibrated.
func (s Store) Load(controller string) (*calib.Profile, error) {
	data, err := os.ReadFile(s.path(controller))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	var p calib.Profile
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("the saved calibration can't be read: %w", err)
	}
	if !p.Valid() {
		return nil, errors.New("the saved calibration is damaged")
	}
	return &p, nil
}

// Save writes a profile.
func (s Store) Save(p *calib.Profile) error { return s.write(p.Controller, p) }

// write creates a file. If there is an old one, it is only replaced when the new one is complete.
func (s Store) write(name string, content any) error {
	data, err := json.MarshalIndent(content, "", "\t")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.Folder, 0o755); err != nil {
		return err
	}
	path := s.path(name)
	if err := os.WriteFile(path+".new", data, 0o644); err != nil {
		return err
	}
	return os.Rename(path+".new", path)
}

func (s Store) path(name string) string { return filepath.Join(s.Folder, name+".json") }
