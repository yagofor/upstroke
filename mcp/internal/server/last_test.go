package server

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yagofor/upstroke/mcp/internal/bridge"
	"github.com/yagofor/upstroke/mcp/internal/setup"
)

var pan = obj{"track": 1, "current_name": "Insert 1", "pan": 0.5}

func (r *rig) pan() any {
	r.t.Helper()
	return at(r.call("mixer_read", obj{"tracks": []int{1}}), "tracks", 0, "pan")
}

// The piano roll must be that of the channel that was asked for, not of the one
// that the user happens to select at that moment.
func TestNotesWrongChannelFromTheStart(t *testing.T) {
	r := start(t)
	lead := obj{"channel": 1, "current_name": "Lead", "pattern": 2}
	r.do("keep") // opening a piano roll does not select the channel
	if v := r.call("notes_read", lead); at(v, "count") != 0.0 {
		t.Error(v)
	}
	asked := len(r.asked)
	r.do("answer channels.selectedChannel 0")
	r.want("target_unknown", "none", nil, "notes_read", lead)
	if len(r.asked) != asked {
		t.Error("the user was asked to run the script")
	}
}

func TestStepsNeedPattern(t *testing.T) {
	r := start(t)
	who := obj{"channel": 0, "current_name": "Kick", "steps": []obj{{"step": 1, "on": true}}}
	r.want("validating", "none", nil, "steps_write", who)
	r.want("bad_argument", "none", nil, "steps_write", with(who, obj{"pattern": 0}))
	r.want("validating", "none", nil, "change_revert", obj{"force": true})
	r.want("validating", "none", nil, "change_compare", obj{"show": "before"})
	if d := r.fl("dump"); !strings.Contains(d, `"undo": []`) {
		t.Error(d)
	}
}

// Taking back stops halfway. Nothing may claim afterwards that the old values are in place.
func TestMixed(t *testing.T) {
	r := start(t)
	c := r.call("mixer_set", with(pan, obj{"volume": 0.5, "name": "Davul", "armed": true}))
	n := obj{"change": at(c, "change")}
	r.do("stuck")                                            // the pan can be changed once more
	r.call("change_compare", with(n, obj{"show": "before"})) // that was it
	r.want("partly_reverted", "some", nil, "change_compare", with(n, obj{"show": "after"}))
	if v := r.call("changes_list", nil); at(v, "changes", 0, "showing") != "mixed" {
		t.Error(v)
	}
	// Back to the old values, although some are in place already. The switch that only
	// toggles and the name must come out right too.
	text, meta := r.ask(nil, "change_revert", n)
	if meta[appliedMeta] != "some" || !strings.Contains(text, `"change":`) {
		t.Error(text, meta)
	}
	m := at(r.call("mixer_read", obj{"tracks": []int{1}}), "tracks", 0)
	if at(m, "volume") != 0.8 || at(m, "name") != "Insert 1" || at(m, "armed") != false || at(m, "pan") != 0.0 {
		t.Error(m)
	}
}

// A side that is said to be in place is read, not remembered.
func TestSideIsRead(t *testing.T) {
	r := start(t)
	c := r.call("mixer_set", pan)
	n := obj{"change": at(c, "change")}
	r.call("change_compare", with(n, obj{"show": "before"}))
	r.call("api_write", obj{"calls": []obj{{"function": "mixer.setTrackPan", "arguments": []any{1, -0.5}}}})
	r.refused("changed_since", "change_revert", n)
	if r.pan() != -0.5 {
		t.Error("overwritten", r.pan())
	}
	r.call("change_revert", with(n, obj{"force": true}))
	if r.pan() != 0.0 {
		t.Error(r.pan())
	}
	// The user has taken the change back with FL Studio's own undo.
	c = r.call("mixer_set", pan)
	r.call("api_write", obj{"calls": []obj{{"function": "mixer.setTrackPan", "arguments": []any{1, 0.0}}}})
	if _, meta := r.ask(nil, "change_revert", obj{"change": at(c, "change")}); meta[appliedMeta] != "none" {
		t.Error(meta)
	}
}

// The script has read a change and then hesitates. Meanwhile the program gives up and
// says that nothing was changed, so nothing may be changed afterwards.
func TestTakenBackWhileTheScriptHesitates(t *testing.T) {
	r := start(t)
	r.call("status", nil)
	r.do("hesitate 1.5")
	r.client.Timeout = 500 * time.Millisecond
	r.want("no_answer", "none", nil, "mixer_set", pan)
	if d := r.fl("dump"); !strings.Contains(d, `"undo": []`) || !strings.Contains(d, `"pan": 0.0`) {
		t.Error("changed after all", d)
	}

	// The same for the notes.
	r = start(t)
	who := obj{"channel": 1, "current_name": "Lead"}
	revision := at(r.call("notes_read", who), "revision")
	files, _ := filepath.Glob(filepath.Join(r.root, "Settings", "Piano roll scripts", "*", "*.pyscript"))
	b, _ := os.ReadFile(files[0])
	slow := strings.Replace(string(b), `        with open(TAKEN + rid, "x"):`, `        time.sleep(1.5)
        with open(TAKEN + rid, "x"):`, 1)
	if slow == string(b) {
		t.Fatal("the script is not as this test expects it")
	}
	os.WriteFile(files[0], []byte(slow), 0o644)
	ctx, cancel := context.WithCancel(t.Context())
	s := New(r.options(setup.Places()[0]))
	time.AfterFunc(500*time.Millisecond, cancel)
	trace := &bridge.Trace{}
	_, err := s.Bridge.Notes(bridge.WithTrace(ctx, trace), s.NotesDir, bridge.NotesRequest{Op: "change", Add: []bridge.Note{{Number: 64, Length: 96}}}, nil, 4*time.Second,
		func(bool) { io.WriteString(r.in, "notes\n") })
	if bridge.Code(err) != "cancelled" || trace.State() != bridge.None {
		t.Error(err, trace.State())
	}
	r.fl("dump")
	os.WriteFile(files[0], b, 0o644)
	if v := r.call("notes_read", who); at(v, "count") != 0.0 {
		t.Error("changed after all", v, revision)
	}
}

// Many changes of one value at once: each one starts from what the one before left,
// and taking all back in order ends where it began.
func TestOneAfterTheOther(t *testing.T) {
	r := start(t)
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Go(func() {
			res, err := r.session.CallTool(context.Background(), &mcp.CallToolParams{Name: "mixer_set", Arguments: with(pan, obj{"pan": 0.1 * float64(i+1)})})
			if err != nil || res.IsError {
				t.Error(err, res)
			}
		})
	}
	wg.Wait()
	for range 6 {
		r.call("change_revert", r.last(nil)) // changed_since if two were mixed up
	}
	if r.pan() != 0.0 {
		t.Error(r.pan())
	}
}

func TestPlayWhileRecording(t *testing.T) {
	r := start(t)
	play := obj{"action": "play"}
	r.call("transport", play)
	r.call("transport", obj{"action": "stop"})
	r.do("answer transport.isRecording null")
	r.want("recording_unknown", "none", nil, "transport", play)

	r = start(t)
	r.want("bad_argument", "none", nil, "record_set", obj{"on": false, "play": true})
	r.call("record_set", obj{"on": true})
	r.want("recording_on", "none", nil, "transport", play)
	if v := r.call("status", nil); at(v, "playing") != false {
		t.Error("playing")
	}
	if v := r.call("record_set", obj{"on": true, "play": true}); at(v, "playing") != true || at(v, "recording") != true {
		t.Error(v)
	}
	r.call("transport", obj{"action": "stop"})
	r.call("record_set", obj{"on": false})
	r.call("transport", play)
}

func TestSelfTestIncomplete(t *testing.T) {
	r := start(t)
	r.on = map[string]string{"mixer_read": "halt 4"}
	r.client.Timeout = 500 * time.Millisecond
	s := New(r.options(setup.Places()[0]))
	out, err := s.RunSelfTest(t.Context(), "", false)
	if err != nil || out.Complete || len(out.Checks) > 5 {
		t.Errorf("%+v %v", out, err)
	}
}

func TestNoNetwork(t *testing.T) {
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "real"), 0o755)
	for link, to := range map[string]string{"away": "//host/share", "near": filepath.Join(dir, "real"), "short": "real", "second": filepath.Join(dir, "away"), "circle": filepath.Join(dir, "circle")} {
		if err := os.Symlink(filepath.FromSlash(to), filepath.Join(dir, link)); err != nil {
			t.Skip(err)
		}
	}
	for path, network := range map[string]bool{`\\host\share`: true, "//host/share": true, `\\?\UNC\host\share`: true, `\/host/share`: true,
		filepath.Join(dir, "away"): true, filepath.Join(dir, "away", "a.flp"): true, filepath.Join(dir, "second", "a.flp"): true, filepath.Join(dir, "circle"): true,
		filepath.Join(dir, "near"): false, filepath.Join(dir, "short"): false, dir: false, filepath.Join(dir, "missing", "a.flp"): false} {
		if err := onNetwork(path); (err != nil) != network {
			t.Errorf("%s: %v", path, err)
		}
	}
	s := New(Options{Projects: []string{`\\host\share`, filepath.Join(dir, "away"), filepath.Join(dir, "near")}})
	if len(s.Projects) != 1 {
		t.Error(s.Projects)
	}
	if _, _, _, err := (&Server{Options: Options{Projects: []string{dir}}}).openProject("away/a.flp"); bridge.Code(err) != "file_not_allowed" {
		t.Error(err)
	}
}
