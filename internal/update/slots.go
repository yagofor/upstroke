package update

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yagofor/upstroke/internal/fsx"
)

// Slots is the folder of installed versions:
//
//	<program>/upstroke.exe           the launcher, which shortcuts point to
//	<program>/slots.json             which version to start
//	<program>/versions/1.2.3/...     one folder per version, never changed later
//
// A switch is one atomic write of slots.json, so a power cut leaves either the
// old or the new version, never a mix.
type Slots struct {
	Dir string
	// Need lists the files without which a package is not accepted.
	Need []string
}

// State is slots.json.
type State struct {
	Current  string `json:"current"`
	Previous string `json:"previous,omitempty"`
	// Trial counts starts of a new version that has not yet reported that it
	// works. Zero means that Current is known to be good.
	Trial int `json:"trial,omitempty"`
	// Bad is a version that failed to start and was rolled back. It is not
	// offered again.
	Bad string `json:"bad,omitempty"`
}

// MaxTrials is how often a new version may fail to start before the previous
// one comes back.
const MaxTrials = 2

func (s Slots) file() string            { return filepath.Join(s.Dir, "slots.json") }
func (s Slots) Version(v string) string { return filepath.Join(s.Dir, "versions", v) }

// Read returns the state.
func (s Slots) Read() (State, error) {
	var st State
	err := fsx.ReadJSON(s.file(), &st)
	if err == nil && !versionRE.MatchString(st.Current) {
		err = errors.New("slots.json names no version")
	}
	return st, err
}

// Pick is what the launcher does: choose the version to start and count the
// attempt if that version is still on trial.
func (s Slots) Pick() (string, error) {
	st, err := s.Read()
	if err != nil {
		return s.newest() // damaged file: start whatever is there
	}
	missing := !isDir(s.Version(st.Current))
	// A repair was cut off between its two steps, or its copy does not start.
	if (missing || st.Trial > MaxTrials) && isDir(s.aside(st.Current)) {
		if err := os.RemoveAll(s.Version(st.Current)); err != nil {
			return "", err
		}
		if err := fsx.RenameRetry(s.aside(st.Current), s.Version(st.Current)); err != nil {
			return "", err
		}
		missing, st.Trial = false, 0
		if err := fsx.WriteJSON(s.file(), st); err != nil {
			return "", err
		}
	}
	if (st.Trial > MaxTrials || missing) && st.Previous != "" && isDir(s.Version(st.Previous)) {
		st = State{Current: st.Previous, Bad: st.Current}
		if err := fsx.WriteJSON(s.file(), st); err != nil {
			return "", err
		}
		return st.Current, nil
	}
	if missing {
		return s.newest()
	}
	if st.Trial > 0 {
		st.Trial++
		if err := fsx.WriteJSON(s.file(), st); err != nil {
			return "", err
		}
	}
	return st.Current, nil
}

func (s Slots) newest() (string, error) {
	entries, _ := os.ReadDir(filepath.Join(s.Dir, "versions"))
	best := ""
	for _, e := range entries {
		if e.IsDir() && versionRE.MatchString(e.Name()) && (best == "" || Newer(e.Name(), best)) {
			best = e.Name()
		}
	}
	if best == "" {
		return "", errors.New("no installed version")
	}
	return best, nil
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// Confirm is called by a version once its window works. It also removes
// versions that are no longer needed.
func (s Slots) Confirm(version string) error {
	st, err := s.Read()
	if err != nil || st.Current != version {
		return err
	}
	if st.Trial != 0 {
		st.Trial = 0
		if err := fsx.WriteJSON(s.file(), st); err != nil {
			return err
		}
	}
	entries, _ := os.ReadDir(filepath.Join(s.Dir, "versions"))
	for _, e := range entries {
		if e.Name() != st.Current && e.Name() != st.Previous {
			_ = os.RemoveAll(s.Version(e.Name()))
		}
	}
	return nil
}

// aside is where a version waits while its repaired copy takes its place.
func (s Slots) aside(v string) string { return s.Version(".old-" + v) }

// Install unpacks a verified package and makes it the next version to start.
// With repair, an installed copy of the same version is replaced, but only once
// the new copy is complete. The old copy waits until the new one has worked.
// Nothing changes if ctx ends before the package is unpacked.
func (s Slots) Install(ctx context.Context, version, archive string, repair bool) error {
	if !versionRE.MatchString(version) {
		return ErrManifest
	}
	tmp := s.Version(".new-" + version)
	if err := os.RemoveAll(tmp); err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := unpack(archive, tmp); err != nil {
		if noSpace(err) {
			return ErrDiskFull
		}
		return err
	}
	for _, name := range s.Need {
		if fi, err := os.Stat(filepath.Join(tmp, name)); err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 {
			return ErrDamaged
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	st, err := s.Read()
	if err != nil {
		st = State{}
	}
	target, old := s.Version(version), s.aside(version)
	if st.Current == version && !isDir(target) && isDir(old) { // an earlier repair was cut off: its old copy is the one that worked
		if err := fsx.RenameRetry(old, target); err != nil {
			return err
		}
		st.Trial = 0
	}
	if st.Current == version && isDir(target) && !repair {
		return nil // already there
	}
	if st.Current == version && isDir(target) { // a repair: the new copy has to prove itself
		before := st
		st.Trial = 1
		if err := fsx.WriteJSON(s.file(), st); err != nil {
			return err
		}
		if before.Trial > 0 { // so has the copy that is there now: it is not worth keeping
			if err := os.RemoveAll(target); err != nil {
				return err
			}
			return fsx.RenameRetry(tmp, target)
		}
		if err = os.RemoveAll(old); err == nil {
			if err = fsx.RenameRetry(target, old); err == nil {
				if err = fsx.RenameRetry(tmp, target); err == nil {
					return nil
				}
				if back := fsx.RenameRetry(old, target); back != nil {
					return errors.Join(err, back) // the launcher does it
				}
			}
		}
		return errors.Join(err, s.Restore(before))
	}
	if err := errors.Join(os.RemoveAll(old), os.RemoveAll(target)); err != nil {
		return err
	}
	if err := fsx.RenameRetry(tmp, target); err != nil {
		return err
	}
	next := State{Current: version, Previous: st.Current}
	if st.Current != "" {
		next.Trial = 1
		if st.Trial > 0 || st.Current == version { // the running version never proved itself
			next.Previous = st.Previous
		}
	}
	return fsx.WriteJSON(s.file(), next)
}

// Restore writes a state that Read has returned before. The versions that it
// names must still be there.
func (s Slots) Restore(st State) error { return fsx.WriteJSON(s.file(), st) }

// Back returns to the previous version by the user's choice, and names it.
func (s Slots) Back() (string, error) {
	st, err := s.Read()
	if err != nil {
		return "", err
	}
	if st.Previous == "" || !isDir(s.Version(st.Previous)) {
		return "", ErrNone
	}
	return st.Previous, fsx.WriteJSON(s.file(), State{Current: st.Previous, Bad: st.Current})
}

func unpack(archive, dir string) error {
	z, err := zip.OpenReader(archive)
	if err != nil {
		return ErrDamaged
	}
	defer z.Close()
	var total uint64
	if len(z.File) > 2000 {
		return ErrDamaged
	}
	for _, f := range z.File {
		name := f.Name
		// Our packages hold plain files only: no links, no way out of dir.
		if !filepath.IsLocal(name) || strings.ContainsAny(name, `\:`) || (!f.Mode().IsRegular() && !f.Mode().IsDir()) {
			return ErrDamaged
		}
		if total += f.UncompressedSize64; total > 4*maxPackage {
			return ErrDamaged
		}
		p := filepath.Join(dir, filepath.FromSlash(name))
		if f.Mode().IsDir() {
			if err := os.MkdirAll(p, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := extract(f, p); err != nil {
			return err
		}
	}
	return nil
}

func extract(f *zip.File, p string) error {
	r, err := f.Open()
	if err != nil {
		return ErrDamaged
	}
	defer r.Close()
	w, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	n, err := io.Copy(w, io.LimitReader(r, int64(f.UncompressedSize64)+1))
	if err == nil && uint64(n) != f.UncompressedSize64 {
		err = ErrDamaged
	}
	if err == nil {
		err = w.Sync()
	}
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		_ = os.Chtimes(p, time.Now(), f.Modified)
	}
	return err
}
