# Security model

## What is protected

The user's computer, their accounts with the model providers, and their FL Studio projects. The text
that a model reads (project names, plugin names, web pages) may be hostile, so a model is treated as
something that can be talked into anything.

## Rules

1. **Models get FL Studio's tools and nothing else.** The tools' own file and command features are
   switched off or blocked. They run in an empty folder. Claude Code gets no built-in tools except
   web search when the user allows it. Codex keeps an editing tool that cannot be removed: it runs
   in its read-only sandbox and has to ask before it acts, and the app always says no. Antigravity
   runs as an agent of ours that has no other tools, with rules that forbid the rest; if it still
   searches the web while that is off, the answer is stopped. No model may open a web address of its
   own choice, because an address can carry away what the model has read.
2. **Every FL Studio call of a model passes the gate.** What the user presses in the app, such as
   Before and After or a value set by hand, goes to FL Studio directly. "Look only" refuses changes.
   "Ask me" asks before each change, unless the user has pressed "Always in this chat" for that kind
   of ordinary change. "Free" asks only before calls that can destroy work. A tool that does not say
   that it is harmless counts as risky. Risky calls are never remembered. The question shows every
   argument in full; the short form is used only when one line says it all. Names from the project
   are quoted.
3. **No call outside a turn.** A tool process that lives on after an answer finds the gate closed.
4. **No open port.** The page talks to the app through WebView2 messages. Model tools reach the app
   through a pipe that only this Windows user can open, with a random name and a random token.
5. **Sign-ins stay with the vendors.** The app starts the vendor's own sign-in and never sees or
   stores a password, a key or a token. Child processes get a short list of environment variables,
   so keys in the user's environment do not leak into them.
6. **The page is part of the program.** It may load its own files only (content security policy),
   has no network access, cannot leave its address or open a window, shows model output as text, and
   can call only the methods in `internal/api`. Links open in the browser and must be ordinary web
   addresses.
7. **Updates are signed.** `release.json` carries the size and SHA-256 of each package, and
   `release.json.sig` an ed25519 signature over it. The app accepts only keys that are built into
   it, only newer versions, and only GitHub's own download hosts. A build without a key never
   updates.
8. **No administrator rights.** The app is installed for one user and refuses "Run as
   administrator". (Where Windows' permission questions are turned off, everything runs like that.) Only the MIDI port below needs those rights, once at setup and once at removal.
   The program that gets them is held open and compared with a checksum in the app first.
   A removal deletes only what the app has put there.
9. **The log stays here.** It holds tool names, results and times, never messages, project content,
   file names or accounts. A report is sent only after the user has agreed in Settings, has seen the
   exact text and has pressed the button. No address is built in yet, so nothing can be sent.

## Known limits

- FL Studio does not say which file is open, only its name. Instructions for one project also apply
  to another project with the same file name. The settings say so.
- What a change can put back is what the MCP server could read before it. The page names what stays
  changed after an undo; FL Studio's own undo history covers most of that.
- Another program that runs as the same Windows user can read the app's files and imitate the user.
  No desktop app can prevent that.
- The app's folder belongs to the user, as with every app that is installed for one user. A program
  that already runs as this user could replace both the app and its helper before the app asks for
  administrator rights, and Windows names an unknown publisher either way. Only code signing solves
  that. Refuse the question if you did not just press Install, Fix or Remove yourself.
- Deleting a chat removes our copy. Claude Code, Codex and Antigravity keep their own history of the
  sessions in their folders, and the services keep what their terms say.
- The setup file is not code-signed yet, so Windows SmartScreen warns about it. Whoever downloads
  the first setup file has to trust the GitHub page.
- FL Studio is woken through a MIDI port of our own, `mcp/driver/upstroke_midi.c`. It is an ordinary
  library in `System32`, not a kernel driver. Windows asks for administrator permission to add it.
  It does nothing in programs other than FL Studio and our own test program, opens no file or
  connection, and can only pass on one fixed message. It is not code-signed yet, so the question
  names an unknown publisher, and an antivirus or Smart App Control may refuse it.
- Whoever has installed loopMIDI can use that instead. The app only names it and never downloads it.
- The vendors' installers are run as the vendors publish them.
- Whoever holds the release key can ship code to every user. Keep it off GitHub and offline.

Releases and the signing key: [release.md](release.md). Reporting a problem:
[SECURITY.md](../SECURITY.md).
