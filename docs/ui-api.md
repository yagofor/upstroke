# What the page can call

`ui/client.js` gives the page two functions:

```js
import { call, on } from "./client.js";
const models = await call("provider.models", { id: "codex" });   // rejects with { code, detail }
on("chat", (update) => { … });
```

Codes are words to translate (`busy`, `no_model`, `signed_out`, `offline`, …). `detail` is
technical text for a "show details" line.

| Method | Parameters | Result |
| --- | --- | --- |
| `app.info` | | `name`, `version`, `settings`, `update`, `providers`, `canSendReports` |
| `app.ready` | | call once, after the first view is on the screen. A new version is kept only after this. |
| `app.hide`, `app.quit`, `app.restart` | | |
| `app.drag` | `edge`: `""` moves; `left`, `top-right`, … resize. Call on mouse down. | |
| `app.shape` | `name`: `panel`, `bar` (one line, 388 × 40) or `setup` (640 × 460) | |
| `app.remind` | `at` (Unix seconds), `text` | shows a Windows notification then; a later reminder replaces it |
| `app.uninstall` | | opens the removal, which asks first |
| `app.openLink` | `url` | opens the browser |
| `settings.change` | any fields of the settings | all settings |
| `provider.status` | `id` | `installed`, `version`, `signedIn`, `plan`, `account`, `problem` |
| `provider.models` | `id` | list of `id`, `name`, `description`, `efforts`, `defaultEffort`, `default`, `images` |
| `provider.limits` | `id` | list of `name`, `usedPercent`, `resetsAt` |
| `provider.install`, `provider.signIn` | `id` | the new status. Can take minutes. |
| `provider.cancelSignIn`, `provider.signOut` | `id` | |
| `chat.list` | | list of `id`, `title`, `project`, `changes`, `updated`, `busy` |
| `chat.create` | `project` | a conversation with the current members and mode |
| `chat.get`, `chat.delete`, `chat.stop` | `id` | |
| `chat.save` | `id` | writes the chat again after an `end` with `unsaved` |
| `chat.configure` | `id`, `members`, `mode` | |
| `chat.send` | `id`, `text`, `images` (base64) | returns at once; the answer comes as events |
| `chat.steer` | as `chat.send` | stops the work and sends the message in the same session |
| `chat.answer` | `id`, `step`, `allow`, `remember` | answers a step whose state is `waiting` |
| `chat.image` | `id`, `name` | a data address |
| `update.info`, `update.check`, `update.install`, `update.cancel`, `update.goBack` | | `phase`: `off` (a build without a key), `idle`, `checking`, `available`, `downloading`, `installing`, `restart`, `failed` |
| `studio.status`, `studio.setup`, `studio.selftest` | | JSON of the MCP server's `doctor`, `setup` and `selftest`; the problem codes are in [mcp/README.md](../mcp/README.md). `busy` while a model uses FL Studio. |
| `studio.prepare` | `loopmidi`: use loopMIDI if our port cannot be added | The whole setup: finds FL Studio, adds our MIDI port if it is missing, runs `setup`. Sends `setup` events and returns the report. `folder_not_writable`: the scripts are not in FL Studio's folder. `permission_declined`: the user said no to Windows. `midi_slots_full`, `midi_port_missing`: the port could not be added. |
| `studio.open` | `restart` | starts FL Studio; with `restart` it closes it first, and FL Studio asks about unsaved work |
| `studio.project` | | `name` (empty if FL Studio does not show it), `file` (with our `(AI n)` ending), `studio`, `tempo`, `playing`, `unsaved` |
| `studio.overview` | | channels, patterns and mixer tracks |
| `studio.changes` | | `run`, and the `list` of changes that can be compared |
| `studio.compare` | `run`, `change`, `show`: `before` or `after`, `force` | `changed_since` means that the user changed the value; ask before `force`. `other_project`: another project is open now. |
| `studio.adjust` | `chat` and `step`: where the value was changed; `tool`, `args` and `project` of that step, `name`, `value` | sets one value by hand: level, pan, width or EQ gain. Returns what is added to the step's `later`. `outcome_unknown`: it was cut off, and FL Studio may have taken the value. |
| `report.preview` | | exactly what `report.send` would send |
| `report.send` | | sends it; exists only in a build with an address, see `canSendReports` in `app.info` |
| `report.copy` | | puts the same report on the clipboard |

## Looking at the page

`node tests/ui/shots.js shots` opens every state with a pretend app (`tests/ui/dev.js`), in
both themes and languages, and takes pictures. It needs Playwright.

## Events

- `chat`: `type` is `message` (a new message), `part` (part `index` of `messageId` is new or
  changed), `delta` (more `text` for that part), `usage`, `limits` or `end` (with `unsaved` if the disk refused it). A message with `cut` was still being written when the app ended. `seq` counts the events of a
  chat: those up to the `seq` of a chat from `chat.get` are in it already. `busy` there means that a turn runs.
- `settings`, `update`: the whole new state.
- `setup`: `step` is `find`, `connect` or `introduce`, `state` is `running`, `done` or `failed`, `detail` the FL Studio version that was found, or `ready` when nothing had to be installed.
- `studio`: `open`, when FL Studio opens or closes.
- `shown`: the chat window has opened; put the cursor in the text field.

A part's `kind` is `text`, `thought`, `search` or `step`. A step has `tool`, `title`, `risk`,
`state`, `args`, `millis`, `canRemember`, `canRevert`, `project` (the server's mark for the project that was open), `change` and `run` (for
`studio.compare`; the numbers are valid only while `run` stays the same, else `change_gone`) and sometimes `note` and `later`. The state `unsure` means that a change was cut off and may have been made in part. `later` lists what
the user has set by hand since then: `name`, `value`, `change`, `run`, `canRevert`. `note` is a code such as
`notes_script_needs_user` or `notes_script_press_again`, shown while the user has to do something in FL Studio.
