package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yagofor/upstroke/mcp/internal/bridge"
	"github.com/yagofor/upstroke/mcp/internal/setup"
)

// ask calls a tool with fields of _meta, and returns its text and _meta.
func (r *rig) ask(meta mcp.Meta, name string, args obj) (string, mcp.Meta) {
	r.t.Helper()
	res, err := r.session.CallTool(context.Background(), &mcp.CallToolParams{Meta: meta, Name: name, Arguments: args})
	if err != nil {
		r.t.Fatal(err)
	}
	return res.Content[0].(*mcp.TextContent).Text, res.Meta
}

// want checks the code and what is said about the project after an error.
func (r *rig) want(code, applied string, meta mcp.Meta, name string, args obj) {
	r.t.Helper()
	if text, m := r.ask(meta, name, args); !strings.Contains(text, code) || m[appliedMeta] != applied {
		r.t.Errorf("%s %v: %q, applied %v; want %s, %s", name, args, text, m[appliedMeta], code, applied)
	}
}

func project(token any) mcp.Meta { return mcp.Meta{projectMeta: token} }
func by(owner string) mcp.Meta   { return mcp.Meta{ownerMeta: owner} }

// The user approves a change after another project was opened, and after someone
// else has read that one.
func TestLateApproval(t *testing.T) {
	r := start(t)
	_, m := r.ask(nil, "mixer_read", obj{"tracks": []int{1}})
	a := m[projectMeta]
	if text, m := r.ask(project(a), "tempo_set", obj{"bpm": 140}); m[projectMeta] != a || m[appliedMeta] != "some" {
		t.Error(text, m)
	}
	r.do("load")
	_, m = r.ask(nil, "project_overview", nil)
	if b := m[projectMeta]; b == a || b == nil {
		t.Fatal(b)
	}
	r.want("other_project", "none", project(a), "tempo_set", obj{"bpm": 90})
	r.want("other_project", "none", project(a), "steps_write", obj{"channel": 0, "current_name": "Kick", "pattern": 1, "steps": []obj{{"step": 1, "on": true}}})
	if d := r.fl("dump"); !strings.Contains(d, `"undo": []`) {
		t.Error("the other project was changed", d)
	}
}

// Chats share one server but not their changes.
func TestOwners(t *testing.T) {
	r := start(t)
	number := func(meta mcp.Meta, name string, args obj) float64 {
		t.Helper()
		var v obj
		text, _ := r.ask(meta, name, args)
		if err := json.Unmarshal([]byte(text), &v); err != nil {
			t.Fatal(text)
		}
		n, _ := v["change"].(float64)
		if n == 0 {
			n, _ = v["reverted"].(float64)
		}
		return n
	}
	pan := func(track int) obj {
		return obj{"track": track, "current_name": fmt.Sprintf("Insert %d", track), "pan": 0.5}
	}
	one := number(by("one"), "mixer_set", pan(3))
	two := number(by("two"), "mixer_set", pan(4))
	page := number(nil, "mixer_set", pan(5))
	if one < 1e9 || two <= one || page <= two {
		t.Error("numbers", one, two, page)
	}
	r.want("other_chat", "none", by("one"), "change_revert", obj{"change": two})
	r.want("other_chat", "none", by("one"), "change_compare", obj{"change": page, "show": "before"})
	if text, _ := r.ask(by("one"), "changes_list", nil); strings.Count(text, `"change":`) != 1 || !strings.Contains(text, `"project_token":"`) {
		t.Error(text)
	}
	if n := number(by("one"), "change_revert", obj{"change": one}); n != one {
		t.Errorf("reverted %v, not %v", n, one)
	}
	r.want("no_such_change", "none", by("one"), "change_revert", obj{"change": one})
	if n := number(nil, "change_compare", obj{"change": two, "show": "before"}); n != two {
		t.Error("the page cannot compare the change of a chat")
	}
	if text, _ := r.ask(nil, "changes_list", nil); !strings.Contains(text, `"showing":"before"`) || !strings.Contains(text, `"showing":"after"`) {
		t.Error(text)
	}
	// A second start of the program, right after the first.
	s := New(r.options(setup.Places()[0]))
	a, b := mcp.NewInMemoryTransports()
	go s.Run(t.Context(), a)
	c, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "0"}, nil).Connect(t.Context(), b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	r.session = c
	if n := number(nil, "mixer_set", pan(6)); n <= page {
		t.Error("numbers start again", n, page)
	}
}

// The old values are in place already, but in another project.
func TestSameSideOtherProject(t *testing.T) {
	r := start(t)
	r.call("project_overview", nil)
	r.call("tempo_set", obj{"bpm": 140})
	_, m := r.ask(nil, "change_compare", r.last(obj{"show": "before"}))
	a := m[projectMeta]
	r.do("load")
	_, m = r.ask(nil, "project_overview", nil)
	b := m[projectMeta]
	r.want("other_project", "none", nil, "change_compare", r.last(obj{"show": "before"}))
	r.want("other_project", "none", nil, "change_revert", r.last(nil))
	r.want("other_project", "none", project(b), "change_revert", r.last(nil))
	r.want("other_project", "none", project(a), "change_revert", r.last(nil))
	if v := r.call("changes_list", nil); len(at(v, "changes").([]any)) != 1 {
		t.Error("the change was forgotten", v)
	}
}

func TestNotesTarget(t *testing.T) {
	r := start(t)
	lead := obj{"channel": 1, "current_name": "Lead", "pattern": 2}
	revision := obj{"revision": at(r.call("notes_read", lead), "revision")}
	add := obj{"add": []obj{{"note": 64, "start": 0, "length": 1}}}
	// The notes of one piano roll say nothing about another one that looks the same.
	r.want("target_changed", "none", nil, "notes_write", with(with(obj{"channel": 0, "current_name": "Kick", "pattern": 2}, revision), add))
	r.want("target_changed", "none", nil, "notes_write", with(with(obj{"channel": 1, "current_name": "Lead", "pattern": 1}, revision), add))

	// FL Studio stops answering right after the script ran.
	r.then = "halt 5\n"
	r.want("outcome_unknown", "unknown", nil, "notes_write", with(with(lead, revision), add))
	r.then = ""
	time.Sleep(3 * time.Second)

	// FL Studio does not say what is selected.
	for _, command := range []string{"answer channels.selectedChannel null", "answer channels.selectedChannel -1", "blind channels.selectedChannel",
		"answer patterns.patternNumber null", "answer patterns.patternNumber 7"} {
		r.do(command)
		asked := len(r.asked)
		r.want("target_unknown", "none", nil, "notes_read", lead)
		if len(r.asked) != asked {
			t.Error("the user was asked to run the script")
		}
	}
}

func TestTooManyNotes(t *testing.T) {
	r := start(t)
	who := obj{"channel": 1, "current_name": "Lead"}
	v := r.call("notes_read", who)
	many := make([]obj, 1000)
	for i := range many {
		many[i] = obj{"note": 60, "start": i, "length": 1}
	}
	for range 4 {
		v = r.call("notes_write", with(who, obj{"revision": at(v, "revision"), "add": many}))
	}
	r.want("too_many_notes", "none", nil, "notes_write", with(who, obj{"revision": at(v, "revision"), "remove": []int{0}, "add": many[:2]}))
	v = r.call("notes_write", with(who, obj{"revision": at(v, "revision"), "remove": []int{0, 1}, "add": many[:2]}))
	if at(v, "count") != 4000.0 {
		t.Error(at(v, "count"))
	}
}

func TestSteps(t *testing.T) {
	r := start(t)
	who := obj{"channel": 0, "current_name": "Kick", "pattern": 2}
	v := r.call("steps_write", with(who, obj{"steps": []obj{{"step": 3, "on": true, "velocity": 90}}}))
	if at(v, "can_revert") != false {
		t.Error("a step cannot be put back with all that it holds", v)
	}
	if v := r.call("steps_read", obj{"channel": 0, "pattern": 2}); at(v, "pattern") != 2.0 || at(v, "steps_on", 0, "values", "velocity") != 90.0 {
		t.Error(v)
	}
	r.want("cannot_revert", "none", nil, "change_revert", r.last(nil))
	r.want("bad_argument", "none", nil, "steps_write", with(who, obj{"steps": []obj{{"step": 3, "on": true, "note": 60.5}}}))
	r.want("bad_argument", "none", nil, "pattern_set", obj{"pattern": 2, "current_name": "Nakarat", "beats": 2.5})
	r.want("validating", "none", nil, "mixer_set", obj{"track": "one"})
	before := r.fl("dump")
	r.do("answer patterns.patternNumber 3") // the user is quicker
	r.want("target_unknown", "none", nil, "steps_write", with(who, obj{"steps": []obj{{"step": 1, "on": true}}}))
	if after := r.fl("dump"); after != before {
		t.Error("written into another pattern", after)
	}
}

// What an error says about the project.
func TestApplied(t *testing.T) {
	r := start(t)
	r.call("mixer_set", obj{"track": 1, "current_name": "Insert 1", "pan": 0.5, "volume": 0.5})
	r.do("blind mixer.setTrackPan")
	r.want("partly_reverted", "some", nil, "change_revert", r.last(nil))
	r.want("not_applied", "none", nil, "mixer_set", obj{"track": 1, "current_name": "Insert 1", "pan": 0.7})
	r.want("target_changed", "none", nil, "mixer_set", obj{"track": 1, "current_name": "x", "pan": 0.7})

	// FL Studio takes the change and then does not come back for a long time.
	r = start(t)
	r.do("slow 6")
	r.client.Timeout = 500 * time.Millisecond
	r.want("outcome_unknown", "unknown", nil, "mixer_set", obj{"track": 1, "current_name": "Insert 1", "pan": 0.5})
	time.Sleep(3 * time.Second)

	// FL Studio does not even look: then it is certain that nothing happened.
	r = start(t)
	r.call("status", nil)
	r.client.Timeout = 500 * time.Millisecond
	io.WriteString(r.in, "halt 1.5\n")
	time.Sleep(100 * time.Millisecond)
	r.want("no_answer", "none", nil, "mixer_set", obj{"track": 1, "current_name": "Insert 1", "pan": 0.5})
	if d := r.fl("dump"); !strings.Contains(d, `"undo": []`) {
		t.Error("changed later", d)
	}

	// Values that FL Studio cannot tell cannot be put back.
	r.client.Timeout = 3 * time.Second
	r.do("answer mixer.getTrackPan null")
	if v := r.call("mixer_set", obj{"track": 1, "current_name": "Insert 1", "pan": 0.5}); at(v, "can_revert") != false {
		t.Error(v)
	}
}

// The script that FL Studio has loaded is older than this program.
func TestOldScript(t *testing.T) {
	r := start(t)
	r.do("old")
	r.want("script_outdated", "none", nil, "project_overview", nil)
	r.want("script_outdated", "none", nil, "mixer_set", obj{"track": 1, "current_name": "Insert 1", "pan": 0.5})
	r.want("script_outdated", "none", nil, "project_save_version", nil)
	if d := r.fl("dump"); !strings.Contains(d, `"undo": []`) {
		t.Error(d)
	}
	d := setup.Doctor(context.Background(), r.client)
	if d.Connected || !strings.Contains(fmt.Sprint(d.Problems), setup.RestartFL) {
		t.Errorf("%+v", d)
	}

	// The same for the piano roll script, which FL Studio reads from the disk.
	r = start(t)
	who := obj{"channel": 1, "current_name": "Lead"}
	revision := at(r.call("notes_read", who), "revision")
	files, _ := filepath.Glob(filepath.Join(r.root, "Settings", "Piano roll scripts", "*", "*.pyscript"))
	b, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	old := strings.NewReplacer(`    body["protocol"] = PROTOCOL`, `    pass`, `if request.get("protocol") != PROTOCOL:`, `if False:`, `!= "change"`, `!= "edit"`).Replace(string(b))
	os.WriteFile(files[0], []byte(old), 0o644)
	r.want("script_outdated", "none", nil, "notes_write", with(who, obj{"revision": revision, "add": []obj{{"note": 64, "start": 0, "length": 1}}}))
	r.want("script_outdated", "none", nil, "notes_read", who)
}

// A client cancels a call. If FL Studio has begun with the change, the client still
// gets the answer; if not, nothing happens any more.
func TestCancel(t *testing.T) {
	r := start(t)
	s := New(r.options(setup.Places()[0]))
	in, write := io.Pipe()
	read, out := io.Pipe()
	go s.Run(t.Context(), &mcp.IOTransport{Reader: in, Writer: out})
	lines := bufio.NewScanner(read)
	send := func(line string) { io.WriteString(write, line+"\n") }
	answer := func(id int) string {
		for lines.Scan() {
			if strings.Contains(lines.Text(), fmt.Sprintf(`"id":%d`, id)) {
				return lines.Text()
			}
		}
		t.Fatal("no answer")
		return ""
	}
	cancelled := func(id int) string {
		t.Helper()
		send(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"mixer_set","arguments":{"track":1,"current_name":"Insert 1","pan":0.5}}}`, id))
		time.Sleep(400 * time.Millisecond)
		send(fmt.Sprintf(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":%d}}`, id))
		begin := time.Now()
		text := answer(id)
		if took := time.Since(begin); took > 4500*time.Millisecond {
			t.Error("the client no longer waits for this answer", took)
		}
		return text
	}
	send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`)
	answer(1)
	send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)

	r.do("slow 2")
	if a := cancelled(2); strings.Contains(a, `"isError":true`) || !strings.Contains(a, `"after":0.5`) {
		t.Error("the change was made", a)
	}
	undo := r.fl("dump")
	io.WriteString(r.in, "halt 1.5\n")
	time.Sleep(100 * time.Millisecond)
	if a := cancelled(3); !strings.Contains(a, "cancelled") || !strings.Contains(a, `"upstroke/applied":"none"`) {
		t.Error("the change was not made", a)
	}
	if now := r.fl("dump"); now != undo {
		t.Error("changed after it was cancelled", now)
	}
}

// The user opens another project while the self test runs. That one may have work
// in it that is not saved, so nothing may be changed there.
func TestSelfTestOtherProject(t *testing.T) {
	for _, tool := range []string{"project_overview", "mixer_read", "mixer_set"} {
		r := start(t)
		r.on = map[string]string{tool: "load"}
		s := New(r.options(setup.Places()[0]))
		out, err := s.RunSelfTest(context.Background(), "", false)
		if err != nil {
			t.Fatal(err)
		}
		last := out.Checks[len(out.Checks)-1]
		if last.Code != bridge.ErrCodeOther || len(out.Checks) > 12 {
			t.Errorf("%s: %+v", tool, out)
		}
		if d := r.fl("dump"); !strings.Contains(d, `"undo": []`) {
			t.Error(tool, "the other project was changed", d)
		}
	}
	r := start(t)
	r.do("answer general.getChangedFlag null")
	s := New(r.options(setup.Places()[0]))
	if _, err := s.RunSelfTest(context.Background(), "", false); bridge.Code(err) != "bad_answer" {
		t.Error("started without knowing whether the project is saved", err)
	}
}
