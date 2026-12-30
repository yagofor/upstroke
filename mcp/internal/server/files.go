package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yagofor/upstroke/mcp/internal/bridge"
	"github.com/yagofor/upstroke/mcp/internal/flp"
)

var errOutside = &bridge.Error{Code: "file_not_allowed", Detail: "only .flp files in the user's project folders"}

// openProject reads a project file inside the allowed folders. The path is
// checked as text before the disk is touched, because on Windows only looking at
// \\host\share sends the user's sign-in to that host. Links are then followed one by
// one and the result is checked again, so a link cannot lead out either. The caller holds
// s.files, so that many calls at once cannot fill the memory. The revision stands
// for the exact content.
func (s *Server) openProject(name string) (path, revision string, f *flp.File, err error) {
	roots := slices.Clone(s.Projects)
	for _, root := range s.Projects { // our own answers name files by their real path
		if real, err := realPath(root); err == nil && real != root {
			roots = append(roots, real)
		}
	}
	var tries []string
	for _, root := range roots {
		rel := filepath.FromSlash(name)
		if filepath.IsAbs(rel) {
			var err error
			if rel, err = filepath.Rel(root, rel); err != nil {
				continue
			}
		}
		// A colon would name a hidden stream of another file on Windows.
		if filepath.IsLocal(rel) && !strings.ContainsAny(rel, ":\x00") {
			tries = append(tries, filepath.Join(root, rel))
		}
	}
	if len(tries) == 0 || !strings.EqualFold(filepath.Ext(name), ".flp") {
		return "", "", nil, errOutside
	}
	for _, try := range tries {
		path, err := realPath(try)
		if errors.Is(err, errNetwork) {
			return "", "", nil, errOutside
		}
		if err != nil {
			continue
		}
		if !s.allowed(path) || !strings.EqualFold(filepath.Ext(path), ".flp") {
			return "", "", nil, errOutside
		}
		st, err := os.Stat(path)
		if err != nil || !st.Mode().IsRegular() {
			return "", "", nil, errOutside
		}
		if st.Size() > flp.MaxSize {
			return "", "", nil, &bridge.Error{Code: "too_large"}
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return "", "", nil, &bridge.Error{Code: "file_not_readable"}
		}
		f, err := flp.Parse(b)
		sum := sha256.Sum256(b)
		return path, hex.EncodeToString(sum[:8]), f, err
	}
	return "", "", nil, &bridge.Error{Code: "file_not_found"}
}

func (s *Server) allowed(path string) bool {
	for _, root := range s.Projects {
		real, err := realPath(root)
		if err != nil {
			continue
		}
		if rel, err := filepath.Rel(real, path); err == nil && filepath.IsLocal(rel) {
			return true
		}
	}
	return false
}

// partSize is how many entries of a list one answer holds, whatever the file says.
const partSize = 500

// part returns the entries of a list from a place on, and notes in out where the
// next part starts.
func part[T any](list []T, from int, out map[string]any) []T {
	from = min(from, len(list))
	end := min(from+partSize, len(list))
	if end < len(list) {
		out["next_from"] = end
	}
	return append([]T{}, list[from:end]...)
}

// clipsPart lists the arrangements, or only one, and up to partSize clips in all.
func clipsPart(f *flp.File, revision string, only *int, from int) (any, error) {
	all, err := f.Arrangements()
	if err != nil {
		return nil, err
	}
	type row struct {
		flp.Arrangement
		Count int  `json:"clip_count"`
		Next  *int `json:"next_from,omitempty"`
	}
	rows, room := []row{}, partSize
	for _, a := range all {
		if only != nil && a.Index != *only || len(rows) == 100 {
			continue
		}
		r := row{Arrangement: a, Count: len(a.Clips)}
		start := min(from, len(a.Clips))
		end := min(start+room, len(a.Clips))
		if end < len(a.Clips) {
			r.Next = &end
		}
		r.Clips = append([]flp.Clip{}, a.Clips[start:end]...)
		room -= end - start
		rows = append(rows, r)
	}
	if only != nil && len(rows) == 0 {
		return nil, &bridge.Error{Code: "no_such_arrangement", Detail: itoa(*only)}
	}
	return map[string]any{"revision": revision, "arrangements": rows, "arrangement_count": len(all)}, nil
}

var copyNumber = regexp.MustCompile(` \(AI [0-9]+\)$`)

// saveCopy writes data next to path under a new name and never over a file.
func saveCopy(ctx context.Context, path string, data []byte) (string, error) {
	if ctx.Err() != nil {
		return "", &bridge.Error{Code: bridge.ErrCodeCancelled, Detail: "no file was written"}
	}
	// Only the name of the file: a folder can be called like this too.
	name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if short := copyNumber.ReplaceAllString(name, ""); short != "" {
		name = short
	}
	base := filepath.Join(filepath.Dir(path), name)
	for n := 1; n < 1000; n++ {
		name := base + " (AI " + itoa(n) + ").flp"
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", &bridge.Error{Code: "folder_not_writable"}
		}
		_, err = f.Write(data)
		err = errors.Join(err, f.Sync(), f.Close())
		if err != nil {
			os.Remove(name) // our own unfinished file
			return "", &bridge.Error{Code: "folder_not_writable"}
		}
		return name, nil
	}
	return "", &bridge.Error{Code: "too_many_copies"}
}

// unsaved warns if the open project has changes that no file holds yet.
func (s *Server) unsaved(ctx context.Context) string {
	short, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	short = bridge.WithPin(short, &bridge.Pin{}) // whatever is open now
	if r, err := s.Bridge.Read(short, []bridge.Call{bridge.C("general.getChangedFlag")}); err == nil && r[0].Bool() {
		return "The project open in FL Studio has unsaved changes. If this is its file, the copy does not contain them."
	}
	return ""
}

func (s *Server) addFiles() {
	type listed struct {
		File     string `json:"file"`
		Modified string `json:"modified"`
		SizeKB   int64  `json:"size_kb"`
	}
	type search struct {
		Search string `json:"search,omitempty" jsonschema:"only files whose name contains this"`
	}
	tool(s, readOnly, true, "project_files", "List project files",
		"The user's most recently saved FL Studio project files, newest first.",
		func(ctx context.Context, _ *mcp.CallToolRequest, in search) (any, error) {
			type found struct {
				listed
				at time.Time
			}
			var all []found
			seen := 0
			for _, root := range s.Projects {
				filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
					if seen++; seen > 50000 || ctx.Err() != nil {
						return filepath.SkipAll
					}
					if err != nil {
						return nil
					}
					if d.IsDir() && strings.EqualFold(d.Name(), "Backup") {
						return filepath.SkipDir
					}
					if d.Type().IsRegular() && strings.EqualFold(filepath.Ext(p), ".flp") &&
						strings.Contains(strings.ToLower(d.Name()), strings.ToLower(in.Search)) {
						if i, err := d.Info(); err == nil {
							all = append(all, found{listed{p, i.ModTime().Format("2006-01-02 15:04"), i.Size() / 1024}, i.ModTime()})
						}
					}
					return nil
				})
			}
			slices.SortFunc(all, func(a, b found) int { return b.at.Compare(a.at) })
			out := []listed{}
			for _, f := range all[:min(len(all), 30)] {
				out = append(out, f.listed)
			}
			return map[string]any{"files": out, "found": len(all)}, nil
		})

	type file struct {
		File string `json:"file" jsonschema:"path from project_files"`
		Part string `json:"part,omitempty" jsonschema:"mixer, clips or summary; normally summary"`

		Arrangement *int `json:"arrangement,omitempty" jsonschema:"part clips: only this arrangement; normally all"`
		From        int  `json:"from,omitempty" jsonschema:"where to go on in a long list: next_from of the answer before"`
	}
	tool(s, readOnly, true, "project_file_read", "Read a project file",
		"What a saved project file contains: effects in slot order (part mixer), playlist clips (part clips), or a summary. It shows the state when the file was saved. Long lists come in parts of 500: where the answer has next_from, call again with that number as from.",
		func(ctx context.Context, _ *mcp.CallToolRequest, in file) (any, error) {
			if in.From < 0 {
				return nil, bad("from counts from 0")
			}
			s.files.Lock()
			defer s.files.Unlock()
			_, revision, f, err := s.openProject(in.File)
			if err != nil {
				return nil, err
			}
			switch in.Part {
			case "mixer":
				m, err := f.Mixer()
				if err != nil {
					return nil, err
				}
				type eff struct {
					Slot   int    `json:"slot"`
					Effect string `json:"effect"`
					Plugin string `json:"plugin,omitempty"`
				}
				type row struct {
					Track   int    `json:"track"`
					Name    string `json:"name,omitempty"`
					Effects []eff  `json:"effects"`
				}
				out := map[string]any{"track_count": len(m)}
				rows, room := []row{}, partSize
				for _, i := range m[min(in.From, len(m)):] {
					r := row{Track: i.Track, Name: i.Name}
					for _, sl := range i.Slots {
						if !sl.Empty {
							r.Effects = append(r.Effects, eff{sl.Index, sl.Label(), sl.Plugin})
						}
					}
					if room -= len(r.Effects); room < 0 {
						out["next_from"] = i.Track
						break
					}
					if len(r.Effects) > 0 {
						rows = append(rows, r)
					}
				}
				out["tracks_with_effects"] = rows
				return out, nil
			case "clips":
				return clipsPart(f, revision, in.Arrangement, in.From)
			case "", "summary":
				channels, patterns := f.ChannelRack(), f.Patterns()
				out := map[string]any{"saved_by": f.Version(), "tempo": f.Tempo(), "ticks_per_beat": f.PPQ,
					"channel_count": len(channels), "pattern_count": len(patterns)}
				out["channels"] = part(channels, in.From, out)
				out["patterns"] = part(patterns, in.From, out)
				return out, nil
			}
			return nil, bad("unknown part %q", in.Part)
		})

	type written struct {
		File    string `json:"new_file"`
		Next    string `json:"next"`
		Warning string `json:"warning,omitempty"`
		Result  any    `json:"result"`
	}
	const next = "The original file is unchanged. Ask the user to open the new file in FL Studio and to check it before going on."

	type move struct {
		File   string `json:"file" jsonschema:"path from project_files; ask the user to save the project first"`
		Track  int    `json:"track" jsonschema:"mixer track, 0 is the master"`
		Effect string `json:"effect" jsonschema:"the effect's name as project_file_read shows it"`
		From   int    `json:"from_slot"`
		To     int    `json:"to_slot"`
	}
	tool(s, writesFile, false, "effect_move", "Change the order of effects",
		"Move an effect to another slot of its mixer track; the effects between close up. FL Studio does not allow this in the open project, so it writes a changed copy of the saved file, with the effects' settings, mix levels and automation links.",
		func(ctx context.Context, _ *mcp.CallToolRequest, in move) (any, error) {
			s.files.Lock()
			defer s.files.Unlock()
			path, _, f, err := s.openProject(in.File)
			if err != nil {
				return nil, err
			}
			g, res, err := f.MoveEffect(in.Track, in.From, in.To, in.Effect)
			if err != nil {
				return nil, err
			}
			name, err := saveCopy(ctx, path, g.Bytes())
			if err != nil {
				return nil, err
			}
			return written{name, next, s.unsaved(ctx), res}, nil
		})

	type clips struct {
		File        string         `json:"file" jsonschema:"path from project_files; ask the user to save the project first"`
		Arrangement int            `json:"arrangement"`
		Revision    string         `json:"revision" jsonschema:"from project_file_read, part clips; the edit is refused if the file has changed since"`
		Edits       []flp.ClipEdit `json:"edits" jsonschema:"op is delete, move or duplicate; clip is the clip's number; track counts from 1; beat is the new start"`
	}
	tool(s, writesFile, false, "clips_edit", "Edit playlist clips",
		"Delete, move or duplicate playlist clips. FL Studio does not allow this in the open project, so it writes a changed copy of the saved file.",
		func(ctx context.Context, _ *mcp.CallToolRequest, in clips) (any, error) {
			if len(in.Edits) == 0 || len(in.Edits) > 500 {
				return nil, bad("1 to 500 edits")
			}
			s.files.Lock()
			defer s.files.Unlock()
			path, revision, f, err := s.openProject(in.File)
			if err != nil {
				return nil, err
			}
			if in.Revision != revision { // clip numbers mean nothing in another version of the file
				return nil, &bridge.Error{Code: "target_changed", Detail: "the file was saved again; read its clips again with project_file_read"}
			}
			g, err := f.EditClips(in.Arrangement, in.Edits)
			if err != nil {
				return nil, err
			}
			name, err := saveCopy(ctx, path, g.Bytes())
			if err != nil {
				return nil, err
			}
			return written{name, next, s.unsaved(ctx), map[string]any{"edits": len(in.Edits)}}, nil
		})

	tool(s, writesFile, false, "project_save_version", "Save as a new version",
		"FL Studio's own \"Save new version\": saves the open project under the next number and leaves the current file as it is. A project that was never saved makes FL Studio ask the user for a name.",
		func(ctx context.Context, _ *mcp.CallToolRequest, _ none) (any, error) {
			if err := s.Bridge.SaveNewVersion(ctx); err != nil {
				return nil, err
			}
			return map[string]any{"asked": true, "next": "project_files shows the new file once FL Studio has written it."}, nil
		})

	type compare struct {
		Before string `json:"before"`
		After  string `json:"after"`
	}
	tool(s, readOnly, true, "project_files_compare", "Compare two project files",
		"Which records differ between two saved project files, as numbers without any content. Used to learn how FL Studio stores a change.",
		func(ctx context.Context, _ *mcp.CallToolRequest, in compare) (any, error) {
			s.files.Lock()
			defer s.files.Unlock()
			_, _, a, err := s.openProject(in.Before)
			if err != nil {
				return nil, err
			}
			_, _, b, err := s.openProject(in.After)
			if err != nil {
				return nil, err
			}
			const most = 200
			c := flp.Compare(a, b, most)
			return map[string]any{"before_version": a.Version(), "after_version": b.Version(), "differences": len(c), "more": len(c) == most, "records": c}, nil
		})
}
