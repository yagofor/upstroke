package update

import (
	"context"
	"errors"
	"math/rand/v2"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/yagofor/upstroke/internal/brand"
	"github.com/yagofor/upstroke/internal/fsx"
	"github.com/yagofor/upstroke/internal/settings"
)

// Phase is where an update stands.
type Phase string

const (
	Off         Phase = "off"  // this build has no key, so it cannot trust any update
	Idle        Phase = "idle" // never looked, or nothing new
	Checking    Phase = "checking"
	Available   Phase = "available"
	Downloading Phase = "downloading"
	Installing  Phase = "installing"
	Restart     Phase = "restart" // installed; starts with the next launch
	Failed      Phase = "failed"
)

// Info is what the interface shows.
type Info struct {
	Phase     Phase               `json:"phase"`
	Running   string              `json:"running"`
	Version   string              `json:"version,omitempty"`
	Published time.Time           `json:"published,omitzero"`
	Notes     map[string][]string `json:"notes,omitempty"`
	Size      int64               `json:"size,omitempty"`
	Done      int64               `json:"done,omitempty"`
	Error     string              `json:"error,omitempty"` // one of this package's codes
	Checked   time.Time           `json:"checked,omitzero"`
	// RolledBack is a version that did not start and was taken back.
	RolledBack string `json:"rolledBack,omitempty"`
	// CanGoBack: the previous version is still installed.
	CanGoBack bool   `json:"canGoBack"`
	Skipped   bool   `json:"skipped,omitempty"`
	URL       string `json:"url,omitempty"` // the release page
}

// Service looks for updates and installs them when the user says so.
type Service struct {
	Source   *Source
	Slots    Slots
	Keys     []string
	Settings *settings.Store
	Data     string
	OnChange func(Info)
	Now      func() time.Time

	mu     sync.Mutex
	info   Info
	m      *Manifest
	cancel context.CancelFunc
	busy   bool
	forget bool // drop the offer when the running step has ended
}

// Start looks once a day, if the user wants that, until ctx ends. Without a key
// it only says which version runs.
func (s *Service) Start(ctx context.Context) {
	s.mu.Lock()
	if len(s.Keys) == 0 {
		s.info = Info{Phase: Off, Running: brand.Version}
		s.mu.Unlock()
		return
	}
	s.info = Info{Phase: Idle, Running: brand.Version}
	var saved struct {
		Checked time.Time `json:"checked"`
	}
	_ = fsx.ReadJSON(s.checkedFile(), &saved)
	s.info.Checked = saved.Checked
	if st, err := s.Slots.Read(); err == nil {
		s.info.RolledBack = st.Bad
		s.info.CanGoBack = st.Previous != "" && st.Current == brand.Version
		if st.Current != brand.Version && Newer(st.Current, brand.Version) {
			s.info.Phase, s.info.Version = Restart, st.Current
		}
	}
	s.mu.Unlock()
	go func() {
		wait := 20 * time.Second // let the app start in peace
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			wait = time.Hour + time.Duration(rand.IntN(600))*time.Second
			i := s.Info()
			if s.Settings.Get().Updates.Auto && s.now().Sub(i.Checked).Abs() > 24*time.Hour && (i.Phase == Idle || i.Phase == Failed) {
				_ = s.Check(ctx, false)
			}
		}
	}()
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) checkedFile() string { return filepath.Join(s.Data, "update.json") }

// Info returns the current state.
func (s *Service) Info() Info {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.info
}

func (s *Service) change(f func(*Info)) {
	s.mu.Lock()
	f(&s.info)
	i := s.info
	s.mu.Unlock()
	if s.OnChange != nil {
		s.OnChange(i)
	}
}

// begin makes sure that only one thing happens at a time.
func (s *Service) begin(ctx context.Context) (context.Context, func(), bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy {
		return nil, nil, false
	}
	ctx, cancel := context.WithCancel(ctx)
	s.busy, s.cancel = true, cancel
	return ctx, func() {
		cancel()
		s.mu.Lock()
		s.busy, s.cancel = false, nil
		forget := s.forget && s.info.Phase != Restart
		s.forget = false
		s.mu.Unlock()
		if forget {
			s.Forget()
		}
	}, true
}

// Cancel stops a check or a download. What was downloaded is kept.
func (s *Service) Cancel() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		s.cancel()
	}
}

// Code turns an error into the word that the interface translates.
func Code(err error) string {
	for _, e := range []error{ErrSignature, ErrManifest, ErrOffline, ErrNone, ErrServer, ErrHost, ErrDamaged, ErrDiskFull, ErrBusy} {
		if errors.Is(err, e) {
			return e.Error()
		}
	}
	return "unknown"
}

// Check looks for a newer version. A background check stays silent when it
// fails for an ordinary reason, such as no internet.
func (s *Service) Check(ctx context.Context, byUser bool) error {
	ctx, end, ok := s.begin(ctx)
	if !ok {
		return nil
	}
	defer end()
	before := s.Info()
	if before.Phase == Restart || before.Phase == Off {
		return nil
	}
	s.change(func(i *Info) { i.Phase, i.Error = Checking, "" })
	pref := s.Settings.Get().Updates
	m, err := s.Source.Latest(ctx, "stable", s.Keys)
	if pref.Channel == "test" {
		// Someone on the test channel gets whichever is newer.
		t, terr := s.Source.Latest(ctx, "test", s.Keys)
		if terr == nil && (err != nil || Newer(t.Version, m.Version)) {
			m, err = t, nil
		} else if errors.Is(err, ErrNone) {
			err = terr
		}
	}
	if err != nil {
		quiet := !byUser && !errors.Is(err, ErrSignature)
		s.change(func(i *Info) {
			switch {
			case ctx.Err() != nil || quiet:
				i.Phase = before.Phase
			case errors.Is(err, ErrNone): // nothing published yet
				i.Phase = Idle
			default:
				i.Phase, i.Error = Failed, Code(err)
			}
		})
		return err
	}
	now := s.now()
	_ = fsx.WriteJSON(s.checkedFile(), map[string]any{"checked": now})
	pkg, has := m.Packages[platform()]
	bad := ""
	if st, err := s.Slots.Read(); err == nil {
		bad = st.Bad
	}
	if !has || !Newer(m.Version, brand.Version) || (m.Version == bad && !byUser) {
		s.change(func(i *Info) {
			*i = Info{Phase: Idle, Running: i.Running, Checked: now, RolledBack: i.RolledBack, CanGoBack: i.CanGoBack}
		})
		return nil
	}
	s.mu.Lock()
	s.m = m
	s.mu.Unlock()
	s.change(func(i *Info) {
		i.Phase, i.Version, i.Published, i.Notes = Available, m.Version, m.Published, m.Notes
		i.Size, i.Done, i.Checked, i.Skipped = pkg.Size, 0, now, pref.Skip == m.Version && !byUser
		i.URL = s.Source.Base + "/releases"
	})
	return nil
}

// Forget drops an offer, for example because the user has left the channel that
// it came from. A download of it ends.
func (s *Service) Forget() {
	s.mu.Lock()
	if s.busy {
		s.forget = true
		s.cancel()
		s.mu.Unlock()
		return
	}
	s.m = nil
	offered := s.info.Phase == Available || s.info.Phase == Failed
	s.mu.Unlock()
	if offered {
		s.change(func(i *Info) {
			*i = Info{Phase: Idle, Running: i.Running, Checked: i.Checked, RolledBack: i.RolledBack, CanGoBack: i.CanGoBack}
		})
	}
}

func platform() string { return runtime.GOOS + "-" + runtime.GOARCH }

// Install downloads and installs the version that Check found. The running
// version keeps working; the new one starts after a restart.
func (s *Service) Install(ctx context.Context) error {
	ctx, end, ok := s.begin(ctx)
	if !ok {
		return nil
	}
	defer end()
	s.mu.Lock()
	m := s.m
	s.mu.Unlock()
	if m == nil || (m.Channel == "test" && s.Settings.Get().Updates.Channel != "test") {
		s.Forget()
		return ErrNone
	}
	pkg := m.Packages[platform()]
	s.change(func(i *Info) { i.Phase, i.Done, i.Error = Downloading, 0, "" })
	last := time.Time{}
	path, err := s.Source.Download(ctx, m, pkg, filepath.Join(s.Data, "downloads"), func(done, _ int64) {
		if now := time.Now(); now.Sub(last) > 100*time.Millisecond || done == pkg.Size {
			last = now
			s.change(func(i *Info) { i.Done = done })
		}
	})
	if err == nil {
		s.change(func(i *Info) { i.Phase = Installing })
		// Check the file again right before it is unpacked.
		if sum(path) != pkg.SHA256 {
			err = ErrDamaged
		} else {
			before, berr := s.Slots.Read()
			if err = s.Slots.Install(ctx, m.Version, path, false); err == nil {
				// From here on it is installed, unless the user has changed their mind in the meantime.
				s.mu.Lock()
				if err = ctx.Err(); err == nil {
					s.info.Phase, s.info.CanGoBack = Restart, false // there is nothing to go back from before it has started
				}
				s.mu.Unlock()
				if err != nil && berr == nil {
					err = errors.Join(err, s.Slots.Restore(before))
				}
			}
		}
	}
	if errors.Is(err, ErrNone) { // this version was withdrawn: the next try looks again
		s.mu.Lock()
		s.m = nil
		s.mu.Unlock()
		s.change(func(i *Info) { i.Version = "" })
	}
	if err != nil {
		s.change(func(i *Info) {
			i.Phase = Available
			if ctx.Err() == nil {
				i.Phase, i.Error = Failed, Code(err)
			}
		})
		return err
	}
	removeAll(filepath.Join(s.Data, "downloads"))
	s.change(func(*Info) {})
	return nil
}

// GoBack makes the previous version the one that starts next.
func (s *Service) GoBack() error {
	_, end, ok := s.begin(context.Background())
	if !ok {
		return ErrBusy
	}
	defer end()
	if s.Info().Phase == Restart { // another version waits already
		return ErrNone
	}
	v, err := s.Slots.Back()
	if err != nil {
		return err
	}
	s.change(func(i *Info) { i.Phase, i.Version, i.CanGoBack = Restart, v, false })
	return nil
}
