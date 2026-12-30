# Upstroke MCP

Connects AI models to FL Studio on Windows over the [Model Context Protocol](https://modelcontextprotocol.io). It ships with Upstroke and also works with any other MCP client.

Tested with FL Studio 26.2.1 during development.

## How it works

```
AI model ── MCP (stdio) ── upstroke-mcp.exe ──┬── files + MIDI wake-up ── script in FL Studio ── the open project
                                              └── a changed copy of a saved .flp file
```

- **The open project** is reached through FL Studio's own MIDI scripting. Requests and answers are two small files in the script's folder, because scripts in FL Studio have no network. A MIDI message tells the script to look.
- **Notes** go through a piano roll script.
- **Effect order and playlist clips** cannot be changed in the open project from outside, so they are changed in a copy of the saved project file.

## Commands

| Command | What it does |
|---|---|
| `upstroke-mcp` | Speaks MCP on stdin and stdout. `--projects DIR` allows one more project folder. |
| `upstroke-mcp setup` | Installs the two scripts and the MIDI port. Can be repeated. |
| `upstroke-mcp setup --loopmidi` | Makes the port with loopMIDI, if our own cannot be used. |
| `upstroke-mcp midi-port-install`, `midi-port-remove` | Only the port. Has to run as administrator. With `--no-admin`, `setup` and `remove` leave this step to the caller. |
| `upstroke-mcp remove` | Takes them out. Files of others stay, and so do a loopMIDI port that `setup` did not make and an input `Upstroke` that the user gave to another script. While FL Studio runs, its settings are left alone. |
| `upstroke-mcp doctor` | Checks everything, changes nothing. |
| `upstroke-mcp selftest [--file X.flp]` | Tries the tools on the open project, see below. |

All of them answer in JSON. The exit code is 0 only if `ok` is true, and for `selftest` only if the test ran to its end and every value is back.

### MIDI port

FL Studio runs a script only for a MIDI input, so `setup` adds a small one named `Upstroke`. It is a classic Windows multimedia driver: a DLL of about 8 KB ([source](driver/upstroke_midi.c)), not a kernel driver, so it needs no driver signing. Windows asks once for administrator rights. The DLL works only in FL Studio, and in the test program `upstroke-porttest.exe`, and reports only one fixed message, "look at the request file".

It takes one of the places `midi2` to `midi9` that Windows has for such drivers and leaves all others alone. `remove` takes it out again.

If the port cannot be installed and [loopMIDI](https://www.tobias-erichsen.de/software/loopmidi.html) is there, `setup` makes a port with that instead (with `--no-admin` only if asked with `--loopmidi`).

### Problem codes

| Code | What helps |
|---|---|
| `fl_studio_not_found` | Install FL Studio. |
| `fl_user_data_not_found` | Start FL Studio once, so that it creates its folder. |
| `script_missing`, `script_outdated` | Run `setup`. |
| `midi_port_missing` | Run `setup`. |
| `midi_port_declined` | Run `setup` again and allow the change when Windows asks. |
| `midi_slots_full` | Remove a MIDI driver you no longer use, or install loopMIDI, then run `setup`. |
| `fl_midi_input_off` | Restart FL Studio. If that does not help, see `bridge_not_answering`. |
| `loopmidi_restart_needed` | Exit loopMIDI from the tray, then run `setup` again. It starts loopMIDI with the new port. |
| `fl_studio_not_running` | Start FL Studio. |
| `fl_studio_running_twice` | Close one of them. |
| `fl_studio_restart_needed` | Restart FL Studio, so that it finds the port and loads the current script. |
| `bridge_not_answering` | In FL Studio, Options, MIDI settings: enable the input `Upstroke` and choose the controller type `Upstroke`. |
| `bridge_busy` | Another program that uses the bridge kept it busy. Nothing was sent to FL Studio; try again. |
| `folder_not_writable` | Something, often OneDrive or an antivirus program, blocks FL Studio's folder. |
| `files_left_behind` | `remove` found files that are not ours and left them. |

## Tools

| Area | Tools |
|---|---|
| Overview | `status`, `project_overview` |
| Mixer | `mixer_read`, `mixer_set`, `mixer_route`, `mixer_eq` |
| Plugins | `plugin_read`, `plugin_set`, `effect_set`, `plugin_preset` |
| Channels and patterns | `channel_set`, `steps_read`, `steps_write`, `pattern_set`, `pattern_clone` |
| Notes | `notes_read`, `notes_write` |
| Playlist | `playlist_tracks_read`, `playlist_track_set`, `marker_add` |
| Playback | `transport`, `record_set`, `tempo_set`, `window_show` |
| Undo, before/after | `change_revert`, `change_compare`, `changes_list` |
| Project files | `project_files`, `project_file_read`, `effect_move`, `clips_edit`, `project_save_version`, `project_files_compare` |
| Everything else | `api_read`, `api_write`: 226 functions of FL Studio's scripting interface |

Every tool has a title and the hints `readOnlyHint`, `destructiveHint` and `idempotentHint`, so a client can decide when to ask the user. Tools that write a file have `writesFiles` in `_meta`. An answer has `can_revert: false` if `change_revert` cannot take the change back. FL Studio's own undo can do that for most of them. This is always so for `notes_write`, `steps_write`, `plugin_preset`, `pattern_clone`, `marker_add` and `api_write`. For steps the reason is that FL Studio does not show other programs all that a step holds, nor whether it replaced piano roll notes.

### For clients

These fields of `_meta` are for the client. A model does not see them.

| Field | In | Meaning |
|---|---|---|
| `upstroke/project` | answer | The open project that the answer is about, as a token. It changes when another project is opened, or FL Studio starts again. Tools that only read files or lists have none. |
| `upstroke/project` | call | The call is only for this project. If another one is open, the answer is `other_project` and nothing is changed. |
| `upstroke/owner` | call | Who makes the call, for example one chat of several. `change_revert`, `change_compare` and `changes_list` then only see changes of the same owner; the number of someone else's change gives `other_chat`. Without it they see all. |
| `upstroke/applied` | answer that is an error, or of a tool that changes the project | What happened to the project: `none`, `some`, or `unknown`. |

- A client with several models should read the token from what each model has read and send it with that model's changes, taken at the moment in which it asks the user. Without the token there is only one memory for the whole server: a change is refused with `project_changed` if another project was opened since anyone last read one. `status` does not count as reading.
- Numbers of changes only go up, also after a restart, as long as the clock of the computer is not set back. `changes_list` tells for each one its `project_token` and which values are in place (`showing`): `before`, `after`, or `mixed` if switching stopped halfway.
- `change_revert` and `change_compare` always need the number of the change, so that what the user agrees to is what happens. Both read the values before and after, and only say that a side is in place if it is. `change_revert` answers with the number as `change` and `reverted`.
- `steps_write` always needs the number of the pattern, for the same reason.
- `transport` does not start playing while recording is on (`recording_on`) or if FL Studio does not say whether it is (`recording_unknown`). `record_set` with `play: true` does, and has the `destructiveHint`.
- Tools that change or show something in FL Studio run one after the other, each from its first reading to its last check. This holds within one running `serve`; two of them only take turns for single requests.
- If a client cancels a change (`notifications/cancelled`), the change is taken back, and the script cannot carry it out any more. If the script was quicker and has taken it, the call goes on until the outcome is known, for at most about four seconds, and is answered as usual. Clients that negotiate a protocol version before 2026-07-28 get that answer; from that version on, MCP does not allow one.
- `script_outdated` means that FL Studio still runs a script of an older version. Nothing works then, not even reading, until `setup` has run and FL Studio was restarted.
- `target_unknown` means that FL Studio does not say that the pattern or channel asked for is the selected one. Nothing was changed. For a channel, the user can click it in the channel rack.
- While `notes_read` and `notes_write` wait for the user, they send a progress message: `notes_script_needs_user` (choose the script in the menu) or `notes_script_press_again` (Ctrl+Alt+Y is enough, if ours was the last script).

## What FL Studio does not allow

No program outside FL Studio can do these through a documented interface:

- add, replace or remove a plugin, or open a preset by name
- move an effect to another slot in the **open** project
- list, add, move or delete playlist clips in the **open** project
- draw automation clips
- open a project
- start a piano roll script. The user runs ours for every reading or writing of notes: in the piano roll window click the wrench (Tools), then Scripts, Upstroke, Upstroke. This is not the TOOLS menu at the top of FL Studio, which has no scripts. Ctrl+Alt+Y in FL Studio repeats the last script. We do not press that key for the user, because no program can tell which script was the last one, and another one could change notes.

`effect_move` and `clips_edit` work around two of these with a changed copy of the saved file. The project file format is not documented by Image-Line. The program only accepts files that it can take apart and put together again byte for byte, and refuses layouts it does not know.

## Security

What a model asks for is treated as untrusted.

- **Fixed list of functions.** The script in FL Studio runs only functions named in it, with numbers and short texts. It never evaluates code, and on the disk it only uses the request, the answer, and an empty file that marks a request as taken.
- **No existing project is overwritten.** Changed copies get a new name such as `Beat (AI 1).flp`.
- **Files stay inside.** Only `.flp` files in the project folders are read. Links that lead out are refused. Folders on the network, network drives and links to them are refused before anything there is touched, also as `--projects`.
- **Broken or hostile files.** A project file may have 128 MB, 400,000 records and 50,000 clips. Names are cut after 200 characters, lists come in parts of 500, and only one request at a time works with project files. `project_files_compare` holds two files at once, all others one.
- **The right project.** The script in FL Studio compares the project of a request with the open one in the same moment in which it makes the change. Which project a change is for is up to the client, see "For clients". `change_revert` and `change_compare` only work in the project in which the change was made. For notes this check runs right before and right after the piano roll script, not in the same moment.
- **The right target.** Changes name the track, channel, pattern or plugin they expect to find, and nothing happens if it has another name now. `api_write`, `tempo_set` and `marker_add` have no such name; there only the project is checked. `clips_edit` needs the `revision` of the file that was read.
- **The right notes.** A piano roll script cannot see which channel and pattern it works on. So `notes_write` names the `revision` it is based on, the edit carries all notes of that revision, and the script changes nothing if they differ from those in the open piano roll. The selected channel must be the one that was asked for. It, the pattern and the project are checked before, about three times a second while the edit waits for the user, and after it. This is not a proof: an empty piano roll looks like any other empty one, and so do two with the same notes. If the user switches between two of these in the last moment, notes can land in the wrong one. The answer is then `outcome_unknown`. After writing into an empty piano roll, the answer asks the model to have the user look.
- **Undo.** Changes are marked in FL Studio's undo history. `change_revert` puts back the values that a tool changed and could read before, and nothing else; `can_revert` says if that is all of the change.
- **One version.** The scripts refuse requests of a program of another version. The program accepts no answer of another version, and makes no change before it has had one of its own.
- **Taken once.** Before a script carries out a change it makes a file with the number of the request, which only works if nobody else has. The program takes a request back by making the same file. So a request that was taken back never runs.
- **No network, no commands.** The program opens no connection. During `setup` it starts itself once with administrator rights for the MIDI port, and loopMIDI if that is used instead. It keeps its own file locked meanwhile, so that no other program can exchange it.
- **The MIDI port can be checked.** `driver/build.sh` makes the same DLL byte for byte with MinGW-w64 GCC 13 of Ubuntu 24.04, and CI compares it with the one in this repository.
- **Quiet log.** The log on stderr has tool names, times and codes. It never has names, notes, values or paths.

Names inside a project are written by people and plugins. A model that reads them can be misled by them, so clients should ask the user before tools with `destructiveHint`.

## Test report

`selftest` shows how the program gets along with a real FL Studio. The user has to start it, and it refuses to run unless FL Studio says that the project is saved. It changes about twenty values, checks them, and puts each back. It does not touch a value that it could not put back, and it stops, with `restored: false`, as soon as it is not certain that everything is as before. `complete` says that it ran to its end. The exit code is 0 only if it did and everything is back; single checks can still have failed. All of it is tied to the project that was open at the start; if the user opens another one, the test ends. The report contains:

- the versions of FL Studio and of its scripting interface, and which functions exist
- for each check: name, passed or not, error code, time
- with `--file`: the structure of that project file as numbers, such as record types and sizes

It contains no project, track, plugin or file names, no notes, no audio, and no account data. It is printed on the screen and sent nowhere; the app shows it to the user and sends it only if they agree.

## Development

```
go test ./...
go build ./cmd/upstroke-mcp
sh driver/build.sh      # only after changing the MIDI port, on Ubuntu 24.04 with gcc-mingw-w64-x86-64-win32
```

Tests need Go and Python 3. They work in temporary folders and leave the registry and the MIDI settings alone. Two tests, `TestOwnPort` and `TestSandboxLeavesRegistry`, install the real MIDI port and write to the registry. They only run on a computer that GitHub hosts for one run, with `UPSTROKE_PORTTEST` set, and `TestOwnPort` refuses if the port is already installed. `testdata/fakefl` imitates the part of FL Studio that the scripts use. `testdata/synthetic.flp` is made by the tests and comes from no real project.

## License

MIT, like the rest of Upstroke. Programs that contain this code also contain the libraries listed in [THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt) (MIT, BSD and Apache 2.0), so that file has to be shipped with them. `ci/notices.sh` writes it again after a dependency changes.

FL Studio is a trademark of Image-Line. This project is not made or endorsed by Image-Line.
