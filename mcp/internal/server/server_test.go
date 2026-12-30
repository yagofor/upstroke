package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yagofor/upstroke/mcp/internal/bridge"
	"github.com/yagofor/upstroke/mcp/internal/setup"
)

// rig is the whole chain: an MCP client, the server, the installed scripts and
// a stand-in for FL Studio that runs them.
type rig struct {
	t       *testing.T
	root    string
	session *mcp.ClientSession
	in      io.Writer
	out     *bufio.Reader
	client  *bridge.Client
	asked   []string          // how the server asked the user to run the piano roll script
	first   string            // what the user does before running it
	then    string            // what happens right after it
	on      map[string]string // what happens after a tool was used, by its name
}

// Write is the server's log. When it asks for the user, the user runs the script.
func (r *rig) Write(line []byte) (int, error) {
	for tool, command := range r.on {
		if strings.Contains(string(line), `"name":"`+tool+`"`) {
			io.WriteString(r.in, command+"\n")
		}
	}
	for _, code := range []string{"notes_script_needs_user", "notes_script_press_again"} {
		if strings.Contains(string(line), code) {
			r.asked = append(r.asked, code)
			if first := r.first; first != "" {
				go func() {
					io.WriteString(r.in, first+"\n")
					time.Sleep(700 * time.Millisecond)
					io.WriteString(r.in, "notes\n")
				}()
			} else {
				io.WriteString(r.in, "notes\n"+r.then)
			}
		}
	}
	return len(line), nil
}

func (r *rig) options(place setup.Place) Options {
	return Options{Bridge: r.client, NotesDir: place.Notes(), Projects: []string{place.Projects()}, Name: "test", Version: "0",
		Log: slog.New(slog.NewJSONHandler(r, nil)), NotesWait: 4 * time.Second,
		WindowTitle: func() (string, string) { return "Şarkı (AI 2).flp - FL Studio 2026", "Şarkı (AI 2).flp" }}
}

func start(t *testing.T, args ...string) *rig {
	t.Helper()
	python := "python3"
	if _, err := exec.LookPath(python); err != nil {
		python = "python"
	}
	// The name has a quote and letters outside ASCII, as user folders do.
	root := filepath.Join(t.TempDir(), "Çalgıcı'nın Belgeleri", "FL Studio")
	for _, d := range []string{"Settings", "Projects"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("UPSTROKE_FL_USER_DATA", root)
	place := setup.Places()[0]
	if r := setup.Install(false); !r.Script.UpToDate {
		t.Fatalf("install: %+v", r)
	}
	cmd := exec.Command(python, append([]string{filepath.Join("..", "..", "testdata", "fakefl", "fakefl.py"), root}, args...)...)
	cmd.Env = append(os.Environ(), "PYTHONIOENCODING=utf-8")
	cmd.Stderr = os.Stderr
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close(); cmd.Wait() })
	r := &rig{t: t, root: root, in: in, out: bufio.NewReader(out)}
	for {
		line, err := r.out.ReadString('\n')
		if err != nil {
			t.Fatal("fake FL Studio did not start")
		}
		if strings.TrimSpace(line) == "ready" {
			break
		}
	}
	r.client = &bridge.Client{Dir: place.Device(), Timeout: 3 * time.Second}
	s := New(r.options(place))
	a, b := mcp.NewInMemoryTransports()
	go s.Run(context.Background(), a)
	c, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "0"}, nil).Connect(context.Background(), b, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	r.session = c
	return r
}

// fl sends a command to the fake FL Studio and returns its answer.
func (r *rig) fl(command string) string {
	r.t.Helper()
	io.WriteString(r.in, command+"\n")
	for {
		line, err := r.out.ReadString('\n')
		if err != nil {
			r.t.Fatal(err)
		}
		if line = strings.TrimSpace(line); line != "ok" || command != "dump" {
			return line
		}
	}
}

type obj = map[string]any

func (r *rig) try(name string, args obj) (obj, string) {
	r.t.Helper()
	res, err := r.session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return nil, err.Error()
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if res.IsError {
		return nil, text
	}
	var v obj
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		r.t.Fatalf("%s: %v: %s", name, err, text)
	}
	return v, ""
}

func (r *rig) call(name string, args obj) obj {
	r.t.Helper()
	v, e := r.try(name, args)
	if e != "" {
		r.t.Fatalf("%s: %s", name, e)
	}
	return v
}

// last adds the number of the newest change to arguments.
func (r *rig) last(args obj) obj {
	r.t.Helper()
	list := at(r.call("changes_list", nil), "changes").([]any)
	if len(list) == 0 {
		r.t.Fatal("no changes")
	}
	return with(obj{"change": at(list, len(list)-1, "change")}, args)
}

func (r *rig) refused(code, name string, args obj) {
	r.t.Helper()
	if _, e := r.try(name, args); !strings.Contains(e, code) {
		r.t.Errorf("%s %v: got %q, want %s", name, args, e, code)
	}
}

func at(v any, path ...any) any {
	for _, p := range path {
		switch k := p.(type) {
		case string:
			v = v.(obj)[k]
		case int:
			v = v.([]any)[k]
		}
	}
	return v
}

func TestReadAndChange(t *testing.T) {
	r := start(t)
	o := r.call("project_overview", nil)
	if at(o, "status", "project_file") != "Şarkı (AI 2).flp" || at(o, "status", "tempo") != 130.0 || at(o, "channels", 1, "plugin") != "Sytrus" || at(o, "patterns", 1, "name") != "Nakarat" {
		t.Errorf("%v", o)
	}
	if m := at(o, "mixer").([]any); len(m) != 3 || at(m, 1, "effects", 1, "plugin") != "Fruity Limiter" || at(m, 2, "name") != "Vokal ğüş" {
		t.Errorf("%v", m)
	}

	c := r.call("mixer_set", obj{"track": 1, "current_name": "Insert 1", "volume_db": -6.0, "muted": true, "name": "Davul", "armed": true, "color": "#3FA9F5"})
	m := at(r.call("mixer_read", obj{"tracks": []int{1}}), "tracks", 0)
	if math.Abs(at(m, "volume_db").(float64)+6) > 0.01 || at(m, "muted") != true || at(m, "name") != "Davul" || at(m, "armed") != true || at(m, "color") != "#3FA9F5" {
		t.Errorf("%v", m)
	}
	if at(m, "effects", 1, "enabled") != true || at(m, "sends", 0, "to") != 0.0 {
		t.Errorf("%v", m)
	}
	r.call("change_revert", obj{"change": at(c, "change")})
	m = at(r.call("mixer_read", obj{"tracks": []int{1}}), "tracks", 0)
	if at(m, "volume") != 0.8 || at(m, "muted") != false || at(m, "name") != "Insert 1" || at(m, "armed") != false || at(m, "color") != "#636C71" {
		t.Errorf("not put back: %v", m)
	}

	p := r.call("plugin_read", obj{"track": 1, "slot": 1, "search": "low"})
	if at(p, "matches") != 2.0 || at(p, "parameters", 1, "shown") != "0.0 dB" {
		t.Errorf("%v", p)
	}
	set := obj{"track": 1, "slot": 1, "plugin": "Fruity Parametric EQ 2", "parameters": []obj{{"param": 0, "name": "Low gain", "value": 0.25}}}
	if v := r.call("plugin_set", set); at(v, "shown", "Low gain") != "-9.0 dB" {
		t.Errorf("%v", v)
	}
	r.call("change_revert", r.last(nil))
	r.call("effect_set", obj{"track": 1, "slot": 2, "plugin": "Fruity Limiter", "enabled": false, "mix": 0.4})
	r.call("mixer_route", obj{"track": 1, "current_name": "Insert 1", "to": 5, "on": true, "level": 0.5})
	r.call("mixer_eq", obj{"track": 1, "current_name": "Insert 1", "band": 2, "gain": 0.6})
	r.call("tempo_set", obj{"bpm": 140})
	r.call("channel_set", obj{"channel": 0, "current_name": "Kick", "mixer_track": 3, "volume": 0.5, "muted": true})
	r.call("change_revert", r.last(nil))
	r.call("steps_write", obj{"channel": 0, "current_name": "Kick", "pattern": 1, "steps": []obj{{"step": 1, "on": true}, {"step": 5, "on": true, "note": 62, "velocity": 90}}})
	if v := r.call("steps_read", obj{"channel": 0}); at(v, "steps_on", 1, "values", "note") != 62.0 {
		t.Errorf("%v", v)
	}
	r.call("pattern_set", obj{"pattern": 2, "current_name": "Nakarat", "name": "Chorus", "beats": 16})
	r.call("pattern_clone", obj{"pattern": 2, "current_name": "Chorus"})
	r.call("playlist_track_set", obj{"track": 3, "current_name": "Track 3", "name": "Bas"})
	if v := r.call("playlist_tracks_read", nil); at(v, "tracks", 0, "name") != "Bas" {
		t.Errorf("%v", v)
	}
	r.call("marker_add", obj{"beat": 16, "name": "Drop"})
	r.call("transport", obj{"action": "song_mode"})
	r.call("window_show", obj{"window": "mixer"})
	r.call("api_read", obj{"calls": []obj{{"function": "mixer.getTrackPeaks", "arguments": []any{1, 0}}}})
	r.call("api_write", obj{"calls": []obj{{"function": "mixer.setTrackName", "arguments": []any{9, "x"}}}})
	if d := r.fl("dump"); !strings.Contains(d, `"mute": 1, "color": 0`) || !strings.Contains(d, `[1536, "Drop"]`) || !strings.Contains(d, `"tempo": 140.0`) {
		t.Error(d)
	}
}

func TestRefusals(t *testing.T) {
	r := start(t)
	r.refused("target_changed", "mixer_set", obj{"track": 1, "current_name": "Insert 2", "volume": 0.1})
	r.refused("target_changed", "plugin_set", obj{"track": 1, "slot": 1, "plugin": "Serum", "parameters": []obj{{"param": 0, "name": "Low gain", "value": 1}}})
	r.refused("target_changed", "plugin_set", obj{"track": 1, "slot": 1, "plugin": "Fruity Parametric EQ 2", "parameters": []obj{{"param": 1, "name": "Low gain", "value": 1}}})
	r.refused("bad_argument", "mixer_set", obj{"track": 1, "current_name": "Insert 1", "volume": 1.5})
	r.refused("bad_argument", "mixer_set", obj{"track": 1, "current_name": "Insert 1", "name": "a\nb"})
	r.refused("not_allowed", "api_write", obj{"calls": []obj{{"function": "os.system", "arguments": []any{"x"}}}})
	r.refused("not_allowed", "api_write", obj{"calls": []obj{{"function": "transport.globalTransport", "arguments": []any{92, 1}}}})
	r.refused("write_not_declared", "api_read", obj{"calls": []obj{{"function": "mixer.setTrackName", "arguments": []any{1, "x"}}}})
	r.refused("control_not_declared", "api_read", obj{"calls": []obj{{"function": "transport.record"}}})
	r.refused("no_such_change", "change_revert", obj{"change": 1})
	r.refused("validating", "change_revert", nil)
	if d := r.fl("dump"); !strings.Contains(d, `"undo": []`) {
		t.Error("something was changed:", d)
	}

	// FL Studio is busy for a moment: the edit waits and then goes through once.
	r.fl("unsafe 3")
	r.call("mixer_set", obj{"track": 1, "current_name": "Insert 1", "pan": 0.5})

	// Another project was opened: nothing meant for the old one may land in it.
	r.fl("load")
	time.Sleep(20 * time.Millisecond)
	r.client.Do(context.Background(), "", 0, nil, nil)
	if _, err := r.client.Do(context.Background(), "x", 0, nil, []bridge.Call{bridge.C("mixer.setTrackPan", 1, 0.9)}); bridge.Code(err) != "project_changed" {
		t.Error(err)
	}
}

func TestOldFLStudio(t *testing.T) {
	r := start(t, "--api", "40")
	r.call("project_overview", nil)
	r.refused("this FL Studio version lacks it", "effect_set", obj{"track": 1, "slot": 2, "plugin": "Fruity Limiter", "enabled": false})
	m := r.call("mixer_read", obj{"tracks": []int{1}})
	if len(at(m, "tracks", 0, "effects").([]any)) != 2 {
		t.Error(m)
	}
}

func with(who, extra obj) obj {
	out := maps.Clone(who)
	maps.Copy(out, extra)
	return out
}

// do lets the stand-in carry out a command and waits until it has.
func (r *rig) do(command string) {
	r.fl(command)
	r.fl("dump")
}

func TestNotes(t *testing.T) {
	r := start(t)
	who := obj{"channel": 1, "current_name": "Lead", "pattern": 2}
	r.refused("target_changed", "notes_write", with(who, obj{"clear": true, "revision": "made up"}))
	v := r.call("notes_read", who)
	if at(v, "count") != 0.0 {
		t.Error(v)
	}
	who["revision"] = at(v, "revision")
	v = r.call("notes_write", with(who, obj{"add": []obj{{"note": 64, "start": 1, "length": 0.5, "velocity": 0.9, "group": 3, "repeats": 2}, {"note": 60, "start": 0, "length": 1}}}))
	if at(v, "notes", 1, "note") != 64.0 || at(v, "notes", 1, "length") != 0.5 || at(v, "added") != 2.0 || at(v, "can_revert") != false || at(v, "check") == nil {
		t.Error(v)
	}
	who["revision"] = at(v, "revision")
	if at(v, "notes", 1, "group") != 3.0 || at(v, "notes", 1, "repeats") != 2.0 {
		t.Error("group and repeats are lost", v)
	}
	v = r.call("notes_write", with(who, obj{"remove": []int{0}}))
	if at(v, "count") != 1.0 || at(v, "notes", 0, "note") != 64.0 || at(v, "check") != nil {
		t.Error(v)
	}
	who["revision"] = at(v, "revision")
	r.refused("bad velocity", "notes_write", with(who, obj{"clear": true, "add": []obj{{"note": 64, "start": 1, "length": 1, "velocity": 9}}}))
	read := maps.Clone(who)
	delete(read, "revision")
	if v = r.call("notes_read", read); at(v, "count") != 1.0 {
		t.Error("a refused edit changed the notes", v)
	}
	who["revision"] = at(v, "revision")
	// The user is asked every time. Only the first time ours cannot be the last script.
	if r.asked[0] != "notes_script_needs_user" || r.asked[1] != "notes_script_press_again" || len(r.asked) != 5 {
		t.Error(r.asked)
	}

	// The user moves a note: as many notes as before, but not the same ones.
	r.do("nudge")
	r.refused("target_changed", "notes_write", with(who, obj{"clear": true}))
	if v := r.call("notes_read", read); at(v, "count") != 1.0 || at(v, "notes", 0, "start") != 1.25 {
		t.Error("the user's change is lost", v)
	}
	// Someone read the roll again meanwhile. The numbers of the first reading still
	// mean the notes of the first reading, and those are no longer there.
	r.refused("target_changed", "notes_write", with(who, obj{"remove": []int{0}}))

	// Recording is a tool of its own, because it can replace things.
	r.refused("unknown action", "transport", obj{"action": "record"})
	if v := r.call("record_set", obj{"on": true}); at(v, "recording") != true {
		t.Error(v)
	}
	if v := r.call("record_set", obj{"on": true}); at(v, "recording") != true {
		t.Error("switched off", v)
	}
}

// The user goes to another piano roll, or opens another project, before running the
// script. All of these are empty, so the notes themselves cannot tell them apart.
func TestNotesWrongRoll(t *testing.T) {
	for first, want := range map[string]string{"select 0": "target_changed", "pattern 1": "target_changed", "load": "project_changed"} {
		r := start(t)
		who := obj{"channel": 1, "current_name": "Lead", "pattern": 2}
		who["revision"] = at(r.call("notes_read", who), "revision")
		r.first = first
		r.refused(want, "notes_write", with(who, obj{"add": []obj{{"note": 64, "start": 0, "length": 1}}}))
		time.Sleep(700 * time.Millisecond) // the user runs the script all the same
		r.first = ""
		r.call("project_overview", nil)
		for channel, name := range []string{"Kick", "Lead"} {
			for pattern := 1; pattern <= 2; pattern++ {
				if v := r.call("notes_read", obj{"channel": channel, "current_name": name, "pattern": pattern}); at(v, "count") != 0.0 {
					t.Errorf("%s: notes landed in channel %d, pattern %d", first, channel, pattern)
				}
			}
		}
	}
}

func TestNotesNeedUser(t *testing.T) {
	r := start(t)
	s := New(Options{Bridge: r.client, NotesDir: filepath.Join(r.root, "Settings", "Piano roll scripts", setup.Folder), NotesWait: 300 * time.Millisecond})
	told := false
	_, err := s.Bridge.Notes(context.Background(), s.NotesDir, bridge.NotesRequest{Op: "read"}, nil, s.NotesWait, func(bool) { told = true })
	if bridge.Code(err) != "notes_script_not_run" || !told {
		t.Error(err, told)
	}
	// A request nobody waits for must not run later.
	if b, _ := os.ReadFile(filepath.Join(s.NotesDir, "notes_request.json")); string(b) != "{}" {
		t.Errorf("left behind: %s", b)
	}
}

// The script leaves word when it runs without being able to take the request.
func TestNotesTrace(t *testing.T) {
	r := start(t)
	s := New(r.options(setup.Places()[0]))
	_, err := s.Bridge.Notes(context.Background(), s.NotesDir, bridge.NotesRequest{Op: "read"}, nil, time.Second, func(bool) {
		os.WriteFile(filepath.Join(s.NotesDir, "notes_request.json"), []byte("half"), 0o644)
		io.WriteString(r.in, "notes\n")
	})
	if bridge.Code(err) != "notes_request_unreadable" {
		t.Error(err)
	}
}

func TestSilence(t *testing.T) {
	c := &bridge.Client{Dir: t.TempDir(), Timeout: 400 * time.Millisecond}
	if _, err := c.Read(context.Background(), []bridge.Call{bridge.C("ui.getVersion")}); bridge.Code(err) != "no_answer" {
		t.Error(err)
	}
	if _, err := c.Do(context.Background(), "", 0, nil, []bridge.Call{bridge.C("mixer.setTrackPan", 1, 0)}); bridge.Code(err) != "no_answer" {
		t.Error("a change that was never sent must not count as unknown:", err)
	}
}

// Two programs share one FL Studio: each gets its own answers.
func TestTwoClients(t *testing.T) {
	r := start(t)
	var wg sync.WaitGroup
	for n := range 3 {
		c := &bridge.Client{Dir: r.client.Dir, Timeout: 5 * time.Second}
		track := n + 1
		wg.Go(func() {
			for i := range 25 {
				want := float64(i) / 100
				_, err := c.Do(context.Background(), "", 0, nil, []bridge.Call{bridge.C("mixer.setTrackPan", track, want)})
				if err != nil {
					t.Error("write", track, i, err)
					return
				}
				got, err := c.Read(context.Background(), []bridge.Call{bridge.C("mixer.getTrackPan", track)})
				if err != nil || math.Abs(got[0].Float()-want) > 0.001 {
					t.Error("read", track, i, got, err)
					return
				}
			}
		})
	}
	wg.Wait()
}

func TestFilesStayInside(t *testing.T) {
	r := start(t)
	projects := filepath.Join(r.root, "Projects")
	outside := filepath.Join(r.root, "secret.flp")
	os.WriteFile(outside, []byte("FLhd"), 0o600)
	os.WriteFile(filepath.Join(projects, "a.txt"), []byte("x"), 0o600)
	os.WriteFile(filepath.Join(projects, "broken.flp"), []byte("FLhd\x06\x00\x00\x00"), 0o600)
	os.Symlink(outside, filepath.Join(projects, "link.flp"))
	for _, f := range []string{outside, "../secret.flp", filepath.Join(projects, "..", "secret.flp"), "a.txt", "link.flp", `\\host\share\a.flp`, `/\host\share\a.flp`, `\/host/share/a.flp`, "//host/share/a.flp", "broken.flp:x.flp", "/etc/passwd", ""} {
		if _, e := r.try("project_file_read", obj{"file": f}); !strings.Contains(e, "file_not_allowed") && !strings.Contains(e, "file_not_found") {
			t.Errorf("%q: %s", f, e)
		}
	}
	r.refused("not_a_project", "project_file_read", obj{"file": "broken.flp"})
	if v := r.call("project_files", nil); at(v, "found") != 1.0 {
		t.Error(v)
	}
}

func TestLinkedProjectFolder(t *testing.T) {
	real, link := t.TempDir(), filepath.Join(t.TempDir(), "Projects")
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	real, _ = filepath.EvalSymlinks(real)
	raw, _ := os.ReadFile(filepath.Join("..", "..", "testdata", "synthetic.flp"))
	os.WriteFile(filepath.Join(real, "a.flp"), raw, 0o600)
	s := &Server{Options: Options{Projects: []string{link}}}
	for _, name := range []string{"a.flp", filepath.Join(link, "a.flp"), filepath.Join(real, "a.flp")} {
		if _, _, _, err := s.openProject(name); err != nil {
			t.Error(name, err)
		}
	}
}

func TestSaveCopy(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "Beat.flp")
	os.WriteFile(p, []byte("original"), 0o644)
	a, err := saveCopy(t.Context(), p, []byte("1"))
	if err != nil || filepath.Base(a) != "Beat (AI 1).flp" {
		t.Fatal(a, err)
	}
	b, _ := saveCopy(t.Context(), a, []byte("2"))
	if filepath.Base(b) != "Beat (AI 2).flp" {
		t.Error(b)
	}
	// Only the name of the file counts, not that of its folder.
	album := filepath.Join(dir, "Album (AI 1)")
	os.Mkdir(album, 0o755)
	if c, err := saveCopy(t.Context(), filepath.Join(album, "Song (final).flp"), nil); err != nil || c != filepath.Join(album, "Song (final) (AI 1).flp") {
		t.Error(c, err)
	}
	stopped, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := saveCopy(stopped, p, nil); bridge.Code(err) != "cancelled" {
		t.Error("wrote after it was cancelled", err)
	}
	if x, _ := os.ReadFile(p); string(x) != "original" {
		t.Error("original touched")
	}
}

// The app decides from these annotations what needs the user's consent.
func TestAnnotations(t *testing.T) {
	r := start(t)
	list, err := r.session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]bool{"effect_move": true, "clips_edit": true}
	for _, x := range list.Tools {
		a := x.Annotations
		if a == nil || a.Title == "" || a.DestructiveHint == nil || a.OpenWorldHint == nil || *a.OpenWorldHint {
			t.Errorf("%s: incomplete annotations", x.Name)
			continue
		}
		if (x.Meta["writesFiles"] == true) != files[x.Name] {
			t.Errorf("%s: writesFiles", x.Name)
		}
		reads := strings.HasSuffix(x.Name, "_read") || x.Name == "status" || x.Name == "changes_list" || x.Name == "project_overview" || strings.HasPrefix(x.Name, "project_files")
		if a.ReadOnlyHint != reads {
			t.Errorf("%s: readOnlyHint is %v", x.Name, a.ReadOnlyHint)
		}
	}
	t.Logf("%d tools", len(list.Tools))
}

func TestSelfTest(t *testing.T) {
	r := start(t)
	before := r.fl("dump")
	place := setup.Places()[0]
	s := New(r.options(place))
	out, err := s.RunSelfTest(context.Background(), filepath.Join("..", "..", "testdata", "synthetic.flp"), true)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range out.Checks {
		if !c.OK {
			t.Errorf("%+v", c)
		}
	}
	if !out.Complete || !out.Restored || len(out.Checks) < 24 || out.File == nil {
		t.Errorf("%+v", out)
	}
	// Nothing but the undo history may differ, and the report has no names in it.
	cut := func(s string) string { a, _, _ := strings.Cut(s, `"undo"`); return a }
	if after := r.fl("dump"); cut(after) != cut(before) {
		t.Errorf("the project changed:\n%s\n%s", before, after)
	}
	text, _ := json.Marshal(out)
	for _, name := range []string{"Vokal", "Kick", "Fruity", "Nakarat", "Low gain", r.root} {
		if strings.Contains(string(text), name) {
			t.Errorf("%q in the report", name)
		}
	}
	// By now the project has unsaved changes, so a second run is refused.
	if _, err := s.RunSelfTest(context.Background(), "", true); bridge.Code(err) != "save_first" {
		t.Error(err)
	}
}

func TestEffectMove(t *testing.T) {
	r := start(t)
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "synthetic.flp"))
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(r.root, "Projects", "Beat.flp")
	os.WriteFile(file, raw, 0o644)
	m := r.call("project_file_read", obj{"file": "Beat.flp", "part": "mixer"})
	if at(m, "tracks_with_effects", 0, "effects", 2, "effect") != "Reverb" {
		t.Fatal(m)
	}
	r.refused("target_changed", "effect_move", obj{"file": file, "track": 1, "effect": "Comp", "from_slot": 1, "to_slot": 2})
	v := r.call("effect_move", obj{"file": file, "track": 1, "effect": "Reverb", "from_slot": 4, "to_slot": 1})
	m = r.call("project_file_read", obj{"file": at(v, "new_file"), "part": "mixer"})
	if at(m, "tracks_with_effects", 0, "effects", 0, "effect") != "Reverb" || at(m, "tracks_with_effects", 0, "effects", 1, "effect") != "EQ" {
		t.Error(m)
	}
	revision := at(r.call("project_file_read", obj{"file": file, "part": "clips"}), "revision")
	edit := obj{"file": file, "revision": revision, "arrangement": 0, "edits": []obj{{"op": "delete", "clip": 1}}}
	v = r.call("clips_edit", edit)
	m = r.call("project_file_read", obj{"file": at(v, "new_file"), "part": "clips"})
	if len(at(m, "arrangements", 0, "clips").([]any)) != 1 {
		t.Error(m)
	}
	if now, _ := os.ReadFile(file); string(now) != string(raw) {
		t.Error("the original file was changed")
	}
	// The user saved the project again: a clip's number may mean another clip now.
	moved, _ := os.ReadFile(at(v, "new_file").(string))
	os.WriteFile(file, moved, 0o644)
	r.refused("target_changed", "clips_edit", edit)
}

func TestCompareChange(t *testing.T) {
	r := start(t)
	read := func() obj { return at(r.call("mixer_read", obj{"tracks": []int{1}}), "tracks", 0).(obj) }
	was := read()
	c := r.call("mixer_set", obj{"track": 1, "current_name": "Insert 1", "volume": 0.3, "name": "Davul", "muted": true})
	is := read()
	same := func(a, b obj) bool {
		return at(a, "volume") == at(b, "volume") && at(a, "name") == at(b, "name") && at(a, "muted") == at(b, "muted")
	}
	if same(was, is) {
		t.Fatal(is)
	}
	for range 2 {
		for _, show := range []string{"before", "before", "after"} {
			r.call("change_compare", obj{"change": at(c, "change"), "show": show})
			if want := map[string]obj{"before": was, "after": is}[show]; !same(read(), want) {
				t.Errorf("%s: %v", show, read())
			}
		}
	}
	// What the user did by hand since then stays, unless they say otherwise.
	r.call("api_write", obj{"calls": []obj{{"function": "mixer.setTrackVolume", "arguments": []any{1, 0.55}}}})
	r.refused("changed_since", "change_compare", r.last(obj{"show": "before"}))
	r.refused("changed_since", "change_revert", r.last(nil))
	r.call("change_revert", r.last(obj{"force": true}))
	if !same(read(), was) {
		t.Error(read())
	}
	if v := r.call("changes_list", nil); len(at(v, "changes").([]any)) != 0 {
		t.Error(v)
	}
}

// Closing a send and taking changes back leave the routing as it was.
func TestRoute(t *testing.T) {
	r := start(t)
	sends := func() string {
		_, a, _ := strings.Cut(r.fl("dump"), `"sends": `)
		_, a, _ = strings.Cut(a, `"sends": `) // of track 1
		a, _, _ = strings.Cut(a, "}")
		return a + "}"
	}
	who := func(extra obj) obj {
		extra["track"], extra["current_name"] = 1, "Insert 1"
		return extra
	}
	before := sends()
	r.refused("bad_argument", "mixer_route", who(obj{"to": 0, "on": false, "level": 0.5}))
	if now := sends(); now != before {
		t.Error("a refused call changed the routing", now)
	}
	r.call("mixer_route", who(obj{"to": 5, "on": true, "level": 0.5}))
	open := sends()
	r.call("mixer_route", who(obj{"to": 5, "on": false}))
	if now := sends(); now != before {
		t.Error("not closed", now)
	}
	r.call("change_revert", r.last(nil))
	if now := sends(); now != open {
		t.Errorf("not opened with its level: %s, not %s", now, open)
	}
	r.call("change_revert", r.last(nil))
	if now := sends(); now != before {
		t.Errorf("not closed again: %s, not %s", now, before)
	}
}

// A small file with one very long name and many clips must give small answers.
func TestLongLists(t *testing.T) {
	r := start(t)
	le := binary.LittleEndian
	var ev []byte
	given := func(id byte, d []byte) {
		ev = append(binary.AppendUvarint(append(ev, id), uint64(len(d))), d...)
	}
	for i := range 1200 {
		ev = append(ev, 65, byte(i+1), byte((i+1)>>8)) // a pattern
	}
	ev = append(ev, 65, 1, 0)
	given(193, append(bytes.Repeat([]byte{'x', 0}, 100_000), 0, 0)) // its name
	for a := range 2 {
		ev = append(ev, 99, byte(a), 0) // an arrangement
		var clips []byte
		for i := range 700 {
			c := make([]byte, 32)
			le.PutUint32(c, uint32(i))
			le.PutUint16(c[4:], 0x5000)
			le.PutUint16(c[6:], 0x5001)
			clips = append(clips, c...)
		}
		given(233, clips)
	}
	file := append([]byte("FLhd\x06\x00\x00\x00\x00\x00\x01\x00\x60\x00FLdt"), le.AppendUint32(nil, uint32(len(ev)))...)
	os.WriteFile(filepath.Join(r.root, "Projects", "long.flp"), append(file, ev...), 0o600)

	read := func(args obj) obj {
		args["file"] = "long.flp"
		v := r.call("project_file_read", args)
		if b, _ := json.Marshal(v); len(b) > 300_000 {
			t.Errorf("%v: %d bytes", args, len(b))
		}
		return v
	}
	v := read(obj{})
	if len(at(v, "patterns").([]any)) != 500 || at(v, "pattern_count") != 1200.0 || at(v, "next_from") != 500.0 || len(at(v, "patterns", 0, "name").(string)) > 210 {
		t.Error("summary")
	}
	if v = read(obj{"from": 1000}); len(at(v, "patterns").([]any)) != 200 || at(v, "next_from") != nil {
		t.Error("the summary's last part")
	}
	v = read(obj{"part": "clips"})
	if len(at(v, "arrangements", 0, "clips").([]any)) != 500 || at(v, "arrangements", 0, "next_from") != 500.0 ||
		at(v, "arrangements", 1, "clip_count") != 700.0 || len(at(v, "arrangements", 1, "clips").([]any)) != 0 || at(v, "arrangements", 1, "next_from") != 0.0 {
		t.Error("clips")
	}
	v = read(obj{"part": "clips", "arrangement": 1, "from": 500})
	if len(at(v, "arrangements").([]any)) != 1 || at(v, "arrangements", 0, "clips", 199, "clip") != 699.0 || at(v, "arrangements", 0, "next_from") != nil {
		t.Error("the last clips")
	}
	r.refused("no_such_arrangement", "project_file_read", obj{"file": "long.flp", "part": "clips", "arrangement": 9})
	r.refused("bad_argument", "project_file_read", obj{"file": "long.flp", "from": -1})
}

// A change belongs to the project in which it was made, whatever was read since.
func TestOtherProject(t *testing.T) {
	r := start(t)
	r.call("project_overview", nil)
	token := at(r.call("status", nil), "project_token").(string)
	c := r.call("tempo_set", obj{"bpm": 140})
	if at(c, "project_token") != token || at(c, "can_revert") != true {
		t.Error(c, token)
	}
	r.do("load")
	r.do("tempo 140") // so that the new project looks like the old one after the change
	named := func(token any, name string, args obj) string {
		res, err := r.session.CallTool(context.Background(), &mcp.CallToolParams{Meta: mcp.Meta{projectMeta: token}, Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		if !res.IsError {
			return ""
		}
		return res.Content[0].(*mcp.TextContent).Text
	}

	r.call("status", nil) // the app does this all the time; it does not make the project known
	r.refused("project_changed", "tempo_set", obj{"bpm": 90})
	r.refused("project_changed", "api_write", obj{"calls": []obj{{"function": "mixer.setTrackPan", "arguments": []any{1, 0.5}}}})
	r.call("project_overview", nil)
	for _, args := range []obj{{"show": "before"}, {"show": "before", "force": true}} {
		r.refused("other_project", "change_compare", r.last(args))
	}
	r.refused("other_project", "change_revert", obj{"change": at(c, "change")})
	for _, bad := range []any{token, "nonsense", 5, nil} {
		if e := named(bad, "tempo_set", obj{"bpm": 90}); !strings.HasPrefix(e, "other_project") {
			t.Errorf("%v: %q", bad, e)
		}
	}
	os.WriteFile(filepath.Join(r.root, "Projects", "a.flp"), nil, 0o600)
	if e := named(token, "project_save_version", nil); !strings.HasPrefix(e, "other_project") {
		t.Error(e)
	}
	if d := r.fl("dump"); !strings.Contains(d, `"tempo": 140.0`) || !strings.Contains(d, `"undo": []`) {
		t.Error("the other project was changed", d)
	}

	// In the new project everything works, and the token of the new one is accepted.
	now := at(r.call("status", nil), "project_token")
	if now == token {
		t.Error("the token is the same")
	}
	if e := named(now, "tempo_set", obj{"bpm": 90}); e != "" {
		t.Error(e)
	}
	r.call("change_revert", r.last(nil))
	if d := r.fl("dump"); !strings.Contains(d, `"tempo": 140.0`) {
		t.Error(d)
	}
	for name, args := range map[string]obj{"pattern_clone": {"pattern": 2, "current_name": "Nakarat"},
		"plugin_preset": {"track": 1, "slot": 1, "plugin": "Fruity Parametric EQ 2", "go": "next"},
		"api_write":     {"calls": []obj{{"function": "mixer.setTrackPan", "arguments": []any{1, 0.5}}}}} {
		if v := r.call(name, args); at(v, "can_revert") != false || at(v, "project_token") != now {
			t.Errorf("%s: %v", name, v)
		}
	}
}

// The self test changes nothing that it could not put back, and never claims to
// have restored what it has not checked.
func TestSelfTestStops(t *testing.T) {
	r := start(t)
	s := New(r.options(setup.Places()[0]))
	before := r.fl("dump")
	r.do("blind mixer.getTrackVolume")
	out, err := s.RunSelfTest(context.Background(), "", false)
	if err != nil || !out.Restored {
		t.Errorf("%+v %v", out, err)
	}
	code := map[string]string{}
	for _, c := range out.Checks {
		code[c.Name] = c.Code
	}
	if code["mixer_volume"] != "cannot_revert" || code["mixer_pan"] != "" {
		t.Error(code)
	}
	cut := func(s string) string { a, _, _ := strings.Cut(s, `"undo"`); return a }
	if after := r.fl("dump"); cut(after) != cut(before) {
		t.Errorf("the project changed:\n%s\n%s", before, after)
	}

	r = start(t)
	s = New(r.options(setup.Places()[0]))
	r.do("blind general.getChangedFlag")
	if _, err := s.RunSelfTest(context.Background(), "", false); bridge.Code(err) != "bad_answer" {
		t.Error("started without knowing whether the project is saved", err)
	}

	// A value that does not come back ends the test.
	r = start(t)
	s = New(r.options(setup.Places()[0]))
	r.do("stuck")
	out, err = s.RunSelfTest(context.Background(), "", false)
	if err != nil || out.Restored || out.Checks[len(out.Checks)-1].Code != "partly_reverted" {
		t.Errorf("%+v %v", out, err)
	}
}
