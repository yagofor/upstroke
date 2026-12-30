package chat

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/yagofor/upstroke/internal/fsx"
	"github.com/yagofor/upstroke/internal/gate"
	"github.com/yagofor/upstroke/internal/provider"
	"github.com/yagofor/upstroke/internal/settings"
)

// Conversation is one saved chat.
type Conversation struct {
	ID       string            `json:"id"`
	Title    string            `json:"title"`
	Project  string            `json:"project,omitempty"` // the FL Studio project it began in
	Changes  int               `json:"changes,omitempty"` // finished steps that changed something
	Created  time.Time         `json:"created"`
	Updated  time.Time         `json:"updated"`
	Mode     gate.Mode         `json:"mode"`
	Members  []settings.Member `json:"members"`
	Messages []Message         `json:"messages"`
	// Links are the tools' own session ids, by member and provider.
	Links map[string]Link `json:"links,omitempty"`
	// Set only for the interface: a turn is running, and the number of the last
	// event that this copy already contains.
	Busy    bool  `json:"busy,omitempty"`
	Seq     int64 `json:"seq,omitempty"`
	Unsaved bool  `json:"unsaved,omitempty"` // the last try to write it to the disk failed
}

// Link continues a member's session in its tool.
type Link struct {
	Resume string `json:"resume"`
	Seen   int    `json:"seen"` // messages that this session has been part of
	Rules  string `json:"rules"`
	// Project is the mark of the project that the session has read last.
	Project string `json:"project,omitempty"`
}

// Message is one message of the user or one answer.
type Message struct {
	ID      string            `json:"id"`
	Role    string            `json:"role"` // "user" or "assistant"
	At      time.Time         `json:"at"`
	Text    string            `json:"text,omitempty"`   // the user's text
	Images  []string          `json:"images,omitempty"` // file names in the app's folder
	Parts   []Part            `json:"parts,omitempty"`  // the answer, in order
	Stopped bool              `json:"stopped,omitempty"`
	Failure *provider.Failure `json:"failure,omitempty"`
	// Open is true on the disk while an answer is being made. If it is still
	// there when the file is read, the app ended in the middle of the answer.
	Open bool `json:"open,omitempty"`
	Cut  bool `json:"cut,omitempty"` // the app ended in the middle of it
}

// recover closes an answer that the app never finished. A change that had begun
// may have been made: nobody can tell from here.
func (c *Conversation) recover() {
	for i := range c.Messages {
		if m := &c.Messages[i]; m.Open {
			m.Open, m.Cut = false, true
			c.Changes += m.settle()
		}
	}
}

// settle gives every step an end state, and returns how many changes there are.
func (m *Message) settle() (changes int) {
	for i := range m.Parts {
		s := m.Parts[i].Step
		if s == nil {
			continue
		}
		switch {
		case s.State == gate.Waiting:
			s.State = gate.Refused
		case s.State == gate.Running && s.Risk == gate.Reads:
			s.State = gate.Failed
		case s.State == gate.Running:
			s.State = gate.Unsure
		}
		if s.Risk != gate.Reads && (s.State == gate.Done || s.State == gate.Unsure) {
			changes++
		}
	}
	return changes
}

// Part is a piece of an answer.
type Part struct {
	Kind   string     `json:"kind"`             // "text", "thought", "search", "step"
	Member string     `json:"member,omitempty"` // set for teammates
	Text   string     `json:"text,omitempty"`
	Step   *gate.Step `json:"step,omitempty"`
}

// answer is what a model that joins later has to know about this answer.
func (m *Message) answer() string {
	var b, said strings.Builder
	var did []string
	for _, p := range m.Parts {
		if p.Kind == "text" && p.Member == "" {
			said.WriteString(p.Text)
			said.WriteString("\n")
		}
		if s := p.Step; s != nil && s.Risk != gate.Reads && s.State != gate.Refused {
			state := string(s.State)
			if s.State == gate.Unsure || s.State == gate.Running {
				state = "may have been done"
			}
			did = append(did, s.Tool+" ("+state+")")
		}
	}
	// These come first, because a long answer is shortened at its end.
	if len(did) > 0 {
		b.WriteString("[Changing tools used: " + strings.Join(did, ", ") + "]\n")
	}
	if m.Stopped || m.Cut || m.Failure != nil {
		b.WriteString("[This answer was cut off. Read the state of the project before you repeat a change.]\n")
	}
	return b.String() + said.String()
}

// Summary is a line in the list of conversations.
type Summary struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	Project string    `json:"project,omitempty"`
	Changes int       `json:"changes,omitempty"`
	Updated time.Time `json:"updated"`
	Busy    bool      `json:"busy,omitempty"`
}

var idRE = regexp.MustCompile(`^[0-9a-f]{16}$`)

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ErrNotFound is returned for an unknown conversation.
var ErrNotFound = errors.New("conversation not found")

type store struct{ dir string }

func (s store) file(id string) (string, error) {
	if !idRE.MatchString(id) {
		return "", ErrNotFound // also keeps paths out of the id
	}
	return filepath.Join(s.dir, id+".json"), nil
}

func (s store) load(id string) (*Conversation, error) {
	p, err := s.file(id)
	if err != nil {
		return nil, err
	}
	c := &Conversation{}
	if err := fsx.ReadJSON(p, c); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	c.recover()
	return c, nil
}

func (s store) save(c *Conversation) error {
	p, err := s.file(c.ID)
	if err != nil {
		return err
	}
	return fsx.WriteJSON(p, c)
}

func (s store) remove(id string) error {
	p, err := s.file(id)
	if err != nil {
		return err
	}
	return os.Remove(p)
}

func (s store) list() []Summary {
	out := []Summary{}
	files, _ := filepath.Glob(filepath.Join(s.dir, "*.json"))
	for _, f := range files {
		var c Summary
		if fsx.ReadJSON(f, &c) == nil && idRE.MatchString(c.ID) {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Updated.After(out[j].Updated) })
	return out
}
