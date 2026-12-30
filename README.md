<h1 align="center">Upstroke</h1>

<p align="center">An AI assistant that helps you with the project you are working on in FL Studio.<br>
<a href="https://github.com/yagofor/upstroke/releases/latest"><b>Download for Windows</b></a> · <a href="README.tr.md">Türkçe</a></p>

![The chat, a finished change with before and after, a step that asks first, and a team at work](docs/images/panel.png)

Tell it what you want to hear. Upstroke looks at the project you are working on in FL Studio, makes
the change, and shows what it changed. It runs on the account you already have with Claude Code,
Codex or Antigravity.

- **Works in your project.** Mixer, EQ, routing, plugin parameters, channels, steps, notes, markers, tempo and more.
- **Before and after.** Compare a change by ear, adjust it, or take it back.
- **Asks first.** You choose: only look, ask before each change (you can allow one kind for the rest of a chat), or work freely and ask only before risky steps.
- **One model or a team.** A planner, a maker and a listener, each with the model you pick.
- **Your rules.** For every project, or only for projects with this file name.
- **English and Turkish.** Pick the language during setup or in Settings; you can write to it in any language.
- **Stays out of the way.** A small button on FL Studio's window and a one-line bar.

![The one-line bar: idle, asking, working](docs/images/bar.png)

## Install

![Setup: one button, pick an account, ready](docs/images/setup.png)

You need Windows, [FL Studio](https://www.image-line.com/fl-studio/) and an account with Claude Code, Codex or Antigravity.

1. Download `upstroke-setup-….exe` from the [latest release](https://github.com/yagofor/upstroke/releases/latest) and open it.
2. Press **Install**. It finds FL Studio and adds what it needs. Windows asks for permission once, for the small MIDI input that lets Upstroke talk to FL Studio.
3. Pick your service. Upstroke installs its program and opens its sign-in page in your browser.

The button appears at the top right of FL Studio.

> [!NOTE]
> The setup file is not code-signed yet, so Windows may say that it protected your PC. If you
> downloaded the file from this page, choose **More info**, then **Run anyway**. You can compare the
> file with `SHA256SUMS` of the release.

New versions are offered inside the app. An update is installed only if its signature is valid.
To remove Upstroke, use Windows Settings, Apps.

## Settings

Connect accounts, write rules, build a team, choose the model and how long it thinks. The model
list comes from your account, so new models show up on their own.

![Connecting accounts, rules, building a team and choosing a model](docs/images/settings.png)

## Good to know

- Tested with FL Studio 26.2.1 during development.
- FL Studio lets nobody add plugins, draw automation or open projects from outside. Moving an effect or a playlist clip is written to a **copy** of your project, which you then open.
- To read or write notes, you start our script in the piano roll yourself. The app shows where. Beats, mixing and effects don't need that.
- Save before larger changes, as you would with any tool.

## Your data

What you write, your rules and the parts of the project that the model reads go to the service you
picked, under its terms. You sign in on the service's own page; Upstroke never sees your password or
keys. Upstroke has no server and collects nothing. It contacts GitHub to look for updates. When you add a
service, it downloads that service's program from its maker, and during setup Microsoft's WebView2 if
Windows lacks it. How it is built to be safe: [docs/security.md](docs/security.md).

## Build it yourself

With [Go](https://go.dev/dl/), on any system:

```
go test ./... && (cd mcp && go test ./...)
./build.sh 1.2.3 dist      # the package and the setup file
```

[docs/architecture.md](docs/architecture.md) explains the parts, [CONTRIBUTING.md](CONTRIBUTING.md) how to help.
The FL Studio server in [mcp/](mcp/README.md) also works with other MCP clients.

## License

[MIT](LICENSE). Libraries of others: [THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt).

Upstroke is an independent project. It is not made, approved or supported by Image-Line, Anthropic,
OpenAI or Google. FL Studio is a trademark of Image-Line. Claude, Codex, Antigravity and other names
belong to their owners.
