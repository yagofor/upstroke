// Package settings keeps the user's choices in one JSON file.
package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/yagofor/upstroke/internal/fsx"
	"github.com/yagofor/upstroke/internal/gate"
)

// Limits on what a user can store.
const (
	MaxInstructions = 8000
	MaxMembers      = 6
	MaxTeams        = 20
	MaxProjects     = 200
)

// Member is one model in a conversation. A single model is a team of one.
type Member struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Provider     string `json:"provider"`
	Model        string `json:"model"`
	Effort       string `json:"effort,omitempty"`
	Instructions string `json:"instructions,omitempty"`
	// LookOnly members can read the project but never change it.
	LookOnly bool `json:"lookOnly,omitempty"`
}

// Team is a saved group. The first member leads: it talks to the user and
// hands out work to the others.
type Team struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Members []Member `json:"members"`
}

// Updates holds the update preferences.
type Updates struct {
	Auto    bool   `json:"auto"`    // look for updates in the background
	Channel string `json:"channel"` // "stable" or "test"
	Skip    string `json:"skip,omitempty"`
}

// Settings is everything the user can choose.
type Settings struct {
	Instructions string `json:"instructions"`
	// Projects holds instructions for single projects, by the project's name.
	// An empty text removes one.
	Projects    map[string]string `json:"projects,omitempty"`
	Theme       string            `json:"theme"`  // "dark", "light" or "", which follows Windows
	Notify      bool              `json:"notify"` // tell when work ends while the window is closed
	Mode        gate.Mode         `json:"mode"`
	Web         bool              `json:"web"`
	Language    string            `json:"language"` // "" follows Windows
	Current     []Member          `json:"current"`  // used for new conversations
	Teams       []Team            `json:"teams"`
	Updates     Updates           `json:"updates"`
	Diagnostics bool              `json:"diagnostics"` // the user agreed to send test reports
	Autostart   bool              `json:"autostart"`
	Ready       bool              `json:"ready"` // the first-run steps are finished
	Button      Button            `json:"button"`
}

// Button is where the small button sits on the FL Studio window: a corner and
// a distance from it, so that it stays put when the window is resized.
type Button struct {
	Corner string `json:"corner"` // "tl", "tr", "bl" or "br"
	X      int    `json:"x"`
	Y      int    `json:"y"`
}

// Default is a new user's settings. Asking before changes is the safe start.
func Default() Settings {
	return Settings{Mode: gate.Ask, Updates: Updates{Auto: true, Channel: "stable"}, Autostart: true, Notify: true, Theme: "dark",
		// The free spot in FL Studio's title bar, left of the minimize button.
		Button: Button{Corner: "tr", X: 76, Y: 10}, Current: []Member{}, Teams: []Team{}}
}

// Providers lists the ids that a member may use.
var Providers = map[string]bool{"antigravity": true, "codex": true, "claude": true}

// CheckMembers validates a team's members.
func CheckMembers(ms []Member) error {
	if len(ms) > MaxMembers {
		return fmt.Errorf("at most %d members", MaxMembers)
	}
	seen := map[string]bool{}
	for _, m := range ms {
		if m.ID == "" || len(m.ID) > 64 || seen[m.ID] {
			return errors.New("each member needs its own id")
		}
		seen[m.ID] = true
		if !Providers[m.Provider] {
			return fmt.Errorf("unknown provider %q", m.Provider)
		}
		if utf8.RuneCountInString(m.Name) > 60 || utf8.RuneCountInString(m.Instructions) > MaxInstructions {
			return errors.New("text too long")
		}
		// These become command line arguments.
		if !plain(m.Model) || !plain(m.Effort) {
			return errors.New("invalid model name")
		}
	}
	return nil
}

func plain(s string) bool {
	if len(s) > 100 || strings.HasPrefix(s, "-") {
		return false
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && !strings.ContainsRune("-._:/[]@", r) {
			return false
		}
	}
	return true
}

// Check validates all settings.
func (s *Settings) Check() error {
	if utf8.RuneCountInString(s.Instructions) > MaxInstructions {
		return fmt.Errorf("instructions can be at most %d characters", MaxInstructions)
	}
	for name, text := range s.Projects {
		if name == "" || utf8.RuneCountInString(name) > 200 || utf8.RuneCountInString(text) > MaxInstructions {
			return errors.New("project instructions are too long")
		}
	}
	if len(s.Projects) > MaxProjects {
		return fmt.Errorf("at most %d projects can have instructions", MaxProjects)
	}
	if s.Theme != "" && s.Theme != "dark" && s.Theme != "light" {
		return errors.New("unknown theme")
	}
	if !s.Mode.Valid() {
		return errors.New("unknown mode")
	}
	if s.Updates.Channel != "stable" && s.Updates.Channel != "test" {
		return errors.New("unknown update channel")
	}
	switch s.Button.Corner {
	case "tl", "tr", "bl", "br":
	default:
		return errors.New("unknown corner")
	}
	if len(s.Teams) > MaxTeams {
		return fmt.Errorf("at most %d teams", MaxTeams)
	}
	for _, t := range s.Teams {
		if t.ID == "" || strings.TrimSpace(t.Name) == "" || utf8.RuneCountInString(t.Name) > 60 || len(t.Members) == 0 {
			return errors.New("a team needs a name and a member")
		}
		if err := CheckMembers(t.Members); err != nil {
			return err
		}
	}
	return CheckMembers(s.Current)
}

// Store reads and writes the file.
type Store struct {
	path string
	one  sync.Mutex // held for a whole change, so that two at once do not lose one
	mu   sync.Mutex
	s    Settings
}

// ErrDamaged means that the file could not be understood.
var ErrDamaged = errors.New("damaged settings")

// Open loads the settings. A damaged file is set aside, not deleted. The store
// can be used in any case: after an error it holds the safe defaults.
func Open(dir string) (*Store, error) {
	st := &Store{path: filepath.Join(dir, "settings.json"), s: Default()}
	b, err := os.ReadFile(st.path)
	switch s := Default(); {
	case errors.Is(err, os.ErrNotExist):
		return st, nil
	case err != nil: // it may be fine and only out of reach
		return st, err
	case json.Unmarshal(b, &s) == nil && s.Check() == nil:
		st.s = s
		return st, nil
	}
	return st, errors.Join(ErrDamaged, os.Rename(st.path, st.path+".damaged"))
}

// Get returns a copy.
func (st *Store) Get() Settings {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.s.clone()
}

func (s Settings) clone() Settings {
	s.Current = append([]Member{}, s.Current...)
	s.Teams = append([]Team{}, s.Teams...)
	for i := range s.Teams {
		s.Teams[i].Members = append([]Member{}, s.Teams[i].Members...)
	}
	s.Projects = maps.Clone(s.Projects)
	return s
}

// Change applies f and saves the result, or keeps everything as it was.
func (st *Store) Change(f func(*Settings) error) (Settings, error) {
	st.one.Lock()
	defer st.one.Unlock()
	s := st.Get()
	if err := f(&s); err != nil {
		return st.Get(), err
	}
	maps.DeleteFunc(s.Projects, func(_, text string) bool { return strings.TrimSpace(text) == "" })
	if err := s.Check(); err != nil {
		return st.Get(), err
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if err := fsx.WriteJSON(st.path, s); err != nil {
		return st.s, err
	}
	st.s = s
	return s.clone(), nil
}
