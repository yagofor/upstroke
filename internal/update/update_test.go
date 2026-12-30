package update

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yagofor/upstroke/internal/brand"
	"github.com/yagofor/upstroke/internal/settings"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"1.0.1", "1.0.0", true}, {"1.0.0", "1.0.0", false}, {"1.0.0", "1.0.1", false}, {"1.10.0", "1.9.9", true},
		{"1.1.0-test.1", "1.0.0", true}, {"1.1.0", "1.1.0-test.9", true}, {"1.1.0-test.2", "1.1.0", false},
		{"1.1.0-test.10", "1.1.0-test.9", true}, {"garbage", "1.0.0", false}, {"1.0.0/../..", "0.0.1", false},
	} {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%s, %s) = %v", c.a, c.b, got)
		}
	}
}

type site struct {
	*httptest.Server
	files map[string][]byte
	cut   int // stop the first package download after so many bytes
	key   ed25519.PrivateKey
}

func newSite(t *testing.T) (*site, *Service) {
	pub, key, _ := ed25519.GenerateKey(nil)
	s := &site{files: map[string][]byte{}, key: key}
	s.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := s.files[r.URL.Path]
		if !ok {
			w.WriteHeader(404)
			return
		}
		if s.cut > 0 && strings.HasSuffix(r.URL.Path, ".zip") {
			w.Header().Set("Content-Length", "999999")
			_, _ = w.Write(b[:s.cut])
			s.cut = 0
			return
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b))
	}))
	t.Cleanup(s.Close)
	u, _ := url.Parse(s.URL)
	src := GitHub("o", "r")
	src.Base = s.URL + "/o/r"
	src.Hosts = map[string]bool{u.Host: true}
	src.Client.Transport = s.Client().Transport
	dir := t.TempDir()
	st, _ := settings.Open(dir)
	return s, &Service{Source: src, Slots: Slots{Dir: filepath.Join(dir, "program")}, Keys: []string{base64.StdEncoding.EncodeToString(pub)}, Settings: st, Data: dir}
}

func zipOf(files map[string]string) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for n, c := range files {
		w, _ := z.Create(n)
		_, _ = w.Write([]byte(c))
	}
	z.Close()
	return b.Bytes()
}

func (s *site) publish(channel, version string, pkg []byte, edit func(*Manifest)) {
	h := sha256.Sum256(pkg)
	m := Manifest{Format: 1, App: brand.ID, Version: version, Channel: channel, Notes: map[string][]string{"tr": {"Yeni"}},
		Packages: map[string]Package{platform(): {File: "app.zip", Size: int64(len(pkg)), SHA256: hex.EncodeToString(h[:])}}}
	if edit != nil {
		edit(&m)
	}
	b, _ := json.Marshal(m)
	dir := "/o/r/releases/latest/download/"
	if channel == "test" {
		dir = "/o/r/releases/download/test/"
	}
	s.files[dir+"release.json"], s.files[dir+"release.json.sig"] = b, Sign(s.key, brand.ID, b)
	s.files["/o/r/releases/download/v"+version+"/app.zip"] = pkg
}

func TestWholeUpdate(t *testing.T) {
	s, u := newSite(t)
	ctx := context.Background()
	if err := u.Slots.Install(t.Context(), "0.0.1", write(t, zipOf(map[string]string{"app.exe": "old"})), false); err != nil {
		t.Fatal(err)
	}
	pkg := zipOf(map[string]string{"app.exe": strings.Repeat("new", 5000), "fl/script.py": "x"})
	s.publish("stable", "1.2.0", pkg, nil)
	s.cut = 40 // the connection drops once; the download must continue
	if err := u.Check(ctx, true); err != nil {
		t.Fatal(err)
	}
	if i := u.Info(); i.Phase != Available || i.Version != "1.2.0" || i.Notes["tr"][0] != "Yeni" {
		t.Fatalf("%+v", i)
	}
	if err := u.Install(ctx); err != nil {
		t.Fatal(err)
	}
	if i := u.Info(); i.Phase != Restart || i.Done != i.Size {
		t.Errorf("%+v", i)
	}
	if b, _ := os.ReadFile(filepath.Join(u.Slots.Version("1.2.0"), "fl", "script.py")); string(b) != "x" {
		t.Error("not unpacked")
	}
	if v, _ := u.Slots.Pick(); v != "1.2.0" {
		t.Error("starts", v)
	}
	if err := u.Slots.Confirm("1.2.0"); err != nil {
		t.Error(err)
	}
	for range 5 {
		if v, _ := u.Slots.Pick(); v != "1.2.0" {
			t.Error("a good version was rolled back")
		}
	}
	if err := u.GoBack(); !errors.Is(err, ErrNone) {
		t.Error("went back before the new version has started:", err)
	}
	u.info.Phase = Idle // it has started
	if err := u.GoBack(); err != nil {
		t.Error(err)
	}
	if v, _ := u.Slots.Pick(); v != "0.0.1" {
		t.Error("did not go back:", v)
	}
}

func write(t *testing.T, b []byte) string {
	p := filepath.Join(t.TempDir(), "a.zip")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRollBack(t *testing.T) {
	s := Slots{Dir: t.TempDir()}
	a := write(t, zipOf(map[string]string{"x": "1"}))
	_ = s.Install(t.Context(), "1.0.0", a, false)
	_ = s.Confirm("1.0.0")
	_ = s.Install(t.Context(), "1.1.0", a, false)
	got := ""
	for range MaxTrials + 1 {
		v, _ := s.Pick() // starts, crashes, never confirms
		got += v + " "
	}
	if got != "1.1.0 1.1.0 1.0.0 " {
		t.Error(got)
	}
	if st, _ := s.Read(); st.Bad != "1.1.0" || st.Trial != 0 {
		t.Errorf("%+v", st)
	}
	_ = os.WriteFile(filepath.Join(s.Dir, "slots.json"), []byte("{"), 0o600)
	if v, err := s.Pick(); err != nil || v == "" {
		t.Error("a damaged slots.json stopped the app")
	}
}

func TestRefusals(t *testing.T) {
	pkg := zipOf(map[string]string{"app.exe": "new"})
	for name, c := range map[string]struct {
		do   func(*site)
		want error
	}{
		"other key": {func(s *site) {
			_, k, _ := ed25519.GenerateKey(nil)
			s.key = k
			s.publish("stable", "2.0.0", pkg, nil)
		}, ErrSignature},
		"changed after signing": {func(s *site) {
			s.publish("stable", "2.0.0", pkg, nil)
			p := "/o/r/releases/latest/download/release.json"
			s.files[p] = bytes.Replace(s.files[p], []byte("2.0.0"), []byte("3.0.0"), 1)
		}, ErrSignature},
		"no signature": {func(s *site) {
			s.publish("stable", "2.0.0", pkg, nil)
			s.files["/o/r/releases/latest/download/release.json.sig"] = nil
		}, ErrSignature},
		"another app": {func(s *site) { s.publish("stable", "2.0.0", pkg, func(m *Manifest) { m.App = "x" }) }, ErrManifest},
		"path in file name": {func(s *site) {
			s.publish("stable", "2.0.0", pkg, func(m *Manifest) {
				p := m.Packages[platform()]
				p.File = "../../../../x/evil.zip"
				m.Packages[platform()] = p
			})
		}, ErrManifest},
		"test version as stable": {func(s *site) { s.publish("stable", "2.0.0-test.1", pkg, nil) }, ErrManifest},
		"test manifest replayed as stable": {func(s *site) {
			s.publish("test", "2.0.0-test.1", pkg, nil)
			for _, f := range []string{"release.json", "release.json.sig"} {
				s.files["/o/r/releases/latest/download/"+f] = s.files["/o/r/releases/download/test/"+f]
			}
		}, ErrManifest},
	} {
		s, u := newSite(t)
		c.do(s)
		if err := u.Check(context.Background(), true); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
		if i := u.Info(); i.Phase != Failed || i.Version != "" {
			t.Errorf("%s: %+v", name, i)
		}
	}

	s, u := newSite(t)
	s.publish("stable", "2.0.0", pkg, nil)
	s.files["/o/r/releases/download/v2.0.0/app.zip"] = zipOf(map[string]string{"app.exe": "bad"})
	_ = u.Check(context.Background(), true)
	if err := u.Install(context.Background()); err == nil {
		t.Error("installed a swapped package")
	}
	if _, err := u.Slots.Read(); err == nil {
		t.Error("slots changed")
	}

	s, u = newSite(t)
	s.publish("stable", "0.0.0", pkg, nil) // not newer than this build
	if _ = u.Check(context.Background(), true); u.Info().Phase != Idle {
		t.Error("offered an old version")
	}
}

func TestRedirectHosts(t *testing.T) {
	s, u := newSite(t)
	s.Config.Handler = http.RedirectHandler("https://example.com/release.json", http.StatusFound)
	if err := u.Check(context.Background(), true); !errors.Is(err, ErrHost) {
		t.Error(err)
	}
	u.Source.Base = "http://github.com/o/r"
	if err := u.Check(context.Background(), true); !errors.Is(err, ErrHost) {
		t.Error("plain http:", err)
	}
}

func TestUnpackStaysInside(t *testing.T) {
	for _, n := range []string{"../evil", "a/../../evil", "/abs", `..\evil`, "C:evil"} {
		s := Slots{Dir: t.TempDir()}
		if err := s.Install(t.Context(), "1.0.0", write(t, zipOf(map[string]string{n: "x"})), false); err == nil {
			t.Error("accepted", n)
		}
	}
}

// What was offered can change before the user presses the button.
func TestOfferChanges(t *testing.T) {
	ctx := context.Background()
	pkg := zipOf(map[string]string{"app.exe": "new"})
	s, u := newSite(t)
	s.publish("stable", "2.0.0", pkg, nil)
	_ = u.Check(ctx, true)
	s.publish("stable", "2.1.0", pkg, nil) // now the latest one
	if err := u.Install(ctx); err != nil || u.Info().Version != "2.0.0" {
		t.Error("the offered version could not be installed any more:", err, u.Info())
	}

	s, u = newSite(t)
	s.publish("stable", "2.0.0", pkg, nil)
	_ = u.Check(ctx, true)
	delete(s.files, "/o/r/releases/download/v2.0.0/app.zip")
	if err := u.Install(ctx); !errors.Is(err, ErrNone) || u.Info().Phase != Failed || u.Info().Version != "" {
		t.Error("a withdrawn version is still offered:", err, u.Info())
	}

	s, u = newSite(t)
	channel := func(c string) {
		if _, err := u.Settings.Change(func(s *settings.Settings) error { s.Updates.Channel = c; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	channel("test")
	s.publish("test", "2.0.0-test.1", pkg, nil)
	if _ = u.Check(ctx, true); u.Info().Version != "2.0.0-test.1" {
		t.Fatal(u.Info())
	}
	channel("stable")
	if err := u.Install(ctx); !errors.Is(err, ErrNone) || u.Info().Phase != Idle || u.Info().Version != "" {
		t.Error("a test version was installed on the stable channel:", err, u.Info())
	}
}

func TestWithoutKey(t *testing.T) {
	s, u := newSite(t)
	s.publish("stable", "2.0.0", zipOf(map[string]string{"app.exe": "new"}), nil)
	u.Keys = nil
	u.Start(context.Background())
	if err := u.Check(context.Background(), true); err != nil || u.Info().Phase != Off || u.Info().Running != brand.Version {
		t.Error(err, u.Info())
	}
}

// A repair that fails, or stops half way, leaves the version that was there.
func TestRepair(t *testing.T) {
	s := Slots{Dir: t.TempDir()}
	exe := filepath.Join(s.Version("1.0.0"), "x")
	is := func(want string) {
		t.Helper()
		if b, _ := os.ReadFile(exe); string(b) != want {
			t.Errorf("%q, want %q", b, want)
		}
	}
	_ = s.Install(t.Context(), "1.0.0", write(t, zipOf(map[string]string{"x": "1"})), false)
	if err := s.Install(t.Context(), "1.0.0", write(t, []byte("cut off")), true); err == nil {
		t.Error("a damaged package was accepted")
	}
	is("1")
	if err := s.Install(t.Context(), "1.0.0", write(t, zipOf(map[string]string{"x": "2"})), true); err != nil {
		t.Error(err)
	}
	is("2")
	for range MaxTrials + 1 { // the new copy never works
		if v, err := s.Pick(); err != nil || v != "1.0.0" {
			t.Error(v, err)
		}
	}
	is("1")
	if st, _ := s.Read(); st.Trial != 0 || st.Bad != "" {
		t.Errorf("%+v", st)
	}
	for _, x := range []string{"2", "3"} { // a second repair must not lose the copy that worked
		_ = s.Install(t.Context(), "1.0.0", write(t, zipOf(map[string]string{"x": x})), true)
	}
	is("3")
	_ = os.RemoveAll(s.Version("1.0.0")) // cut off between the two steps
	if v, err := s.Pick(); err != nil || v != "1.0.0" {
		t.Error(v, err)
	}
	is("1")
	_ = s.Install(t.Context(), "1.0.0", write(t, zipOf(map[string]string{"x": "bad"})), true)
	_ = os.RemoveAll(s.Version("1.0.0")) // cut off, and setup runs again before the launcher
	_ = s.Install(t.Context(), "1.0.0", write(t, zipOf(map[string]string{"x": "bad"})), true)
	for range MaxTrials + 1 {
		_, _ = s.Pick()
	}
	is("1")
	_ = s.Install(t.Context(), "1.0.0", write(t, zipOf(map[string]string{"x": "4"})), true)
	_ = s.Confirm("1.0.0")
	is("4")
	if isDir(s.aside("1.0.0")) {
		t.Error("the old copy is still there")
	}
}

// A repaired copy of a version that never worked must not hide the version before it.
func TestRepairOfABrokenUpdate(t *testing.T) {
	s := Slots{Dir: t.TempDir()}
	for _, x := range []struct {
		version string
		repair  bool
	}{{"1.0.0", false}, {"2.0.0", false}, {"2.0.0", true}} {
		if err := s.Install(t.Context(), x.version, write(t, zipOf(map[string]string{"x": "1"})), x.repair); err != nil {
			t.Fatal(err)
		}
		_, _ = s.Pick()
	}
	v := ""
	for range MaxTrials + 1 {
		v, _ = s.Pick()
	}
	if v != "1.0.0" {
		t.Error("starts", v)
	}
}

// Leaving the test channel ends the download of a test version, and going back
// waits for its turn.
func TestLeaveWhileDownloading(t *testing.T) {
	s, u := newSite(t)
	set := func(c string) {
		_, _ = u.Settings.Change(func(s *settings.Settings) error { s.Updates.Channel = c; return nil })
	}
	set("test")
	s.publish("test", "2.0.0-test.1", zipOf(map[string]string{"app.exe": "new"}), nil)
	_ = u.Check(t.Context(), true)
	once := sync.Once{}
	u.OnChange = func(i Info) {
		if i.Phase == Downloading {
			once.Do(func() {
				if err := u.GoBack(); !errors.Is(err, ErrBusy) {
					t.Error("went back in the middle of an installation:", err)
				}
				set("stable")
				u.Forget()
			})
		}
	}
	if err := u.Install(t.Context()); err == nil {
		t.Error("installed")
	}
	if i := u.Info(); i.Phase != Idle || i.Version != "" {
		t.Errorf("%+v", i)
	}
	if _, err := u.Slots.Read(); err == nil {
		t.Error("slots changed")
	}
}

// Whoever leaves the channel at the last moment stays on the running version.
func TestLeaveWhileInstalling(t *testing.T) {
	s, u := newSite(t)
	if err := u.Slots.Install(t.Context(), "1.0.0", write(t, zipOf(map[string]string{"app.exe": "old"})), false); err != nil {
		t.Fatal(err)
	}
	s.publish("stable", "2.0.0", zipOf(map[string]string{"app.exe": "new"}), nil)
	_ = u.Check(t.Context(), true)
	stop := make(chan struct{})
	go func() { // as soon as the new version has its place
		defer close(stop)
		for {
			if st, err := u.Slots.Read(); err == nil && st.Current == "2.0.0" {
				return
			}
			if u.Info().Phase == Installing {
				u.Forget()
			}
		}
	}()
	err := u.Install(t.Context())
	st, _ := u.Slots.Read()
	if (err == nil) != (st.Current == "2.0.0") || (err == nil) != (u.Info().Phase == Restart) {
		t.Errorf("%v, %+v, %+v", err, st, u.Info())
	}
	if err != nil {
		_ = u.Slots.Restore(State{Current: "2.0.0"})
	}
	<-stop
}

func TestIncompletePackage(t *testing.T) {
	s := Slots{Dir: t.TempDir(), Need: []string{"a", "b"}}
	for _, files := range []map[string]string{{"a": "1"}, {"a": "1", "b": ""}, {"a": "1", "b/c": "1"}} {
		if err := s.Install(t.Context(), "1.0.0", write(t, zipOf(files)), false); !errors.Is(err, ErrDamaged) {
			t.Error("accepted", files, err)
		}
	}
	if err := s.Install(t.Context(), "1.0.0", write(t, zipOf(map[string]string{"a": "1", "b": "1"})), false); err != nil {
		t.Error(err)
	}
}
