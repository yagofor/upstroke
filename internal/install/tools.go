// Package install sets up the app itself and, when the user asks, the
// vendors' command line tools.
package install

import (
	"context"
	"errors"
	"runtime"
	"time"

	"github.com/yagofor/upstroke/internal/paths"
	"github.com/yagofor/upstroke/internal/proc"
)

// Tool says how a vendor distributes its command line tool for Windows.
type Tool struct {
	Winget string
	// Script is the vendor's own documented installer address, used only when
	// winget is missing or fails.
	Script string
	Page   string // for people who want to do it themselves
}

// Tools by provider id.
var Tools = map[string]Tool{
	"antigravity": {Winget: "Google.AntigravityCLI", Script: "https://antigravity.google/cli/install.ps1", Page: "https://antigravity.google/docs/cli/"},
	// winget's Codex lags behind and "codex update" does not know it.
	"codex":  {Script: "https://chatgpt.com/codex/install.ps1", Page: "https://github.com/openai/codex"},
	"claude": {Winget: "Anthropic.ClaudeCode", Script: "https://claude.ai/install.ps1", Page: "https://code.claude.com/docs"},
}

// ErrUnsupported is returned where tools cannot be installed automatically.
var ErrUnsupported = errors.New("unsupported_system")

// Add installs a vendor's tool for this user, without a window. installed
// reports whether the tool can be found now.
func Add(ctx context.Context, id string, installed func() bool) error {
	t, ok := Tools[id]
	if !ok || runtime.GOOS != "windows" {
		return ErrUnsupported
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	if exe := winget(); exe != "" && t.Winget != "" {
		_, _ = proc.Output(ctx, proc.Spec{Path: exe, Dir: paths.Empty(), Args: []string{"install", "--id", t.Winget, "--exact",
			"--source", "winget", "--silent", "--disable-interactivity", "--accept-package-agreements", "--accept-source-agreements"}})
		if installed() {
			return nil
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// The scripts use tools such as tar and expect Windows' own ones, not those
	// of another program in the user's PATH.
	// The address is a constant above; nothing from outside enters this line.
	_, err := proc.Output(ctx, proc.Spec{Path: powershell(), Dir: paths.Empty(), Env: []string{"CODEX_NON_INTERACTIVE=1", "PATH=" + systemPath()},
		Args: []string{"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command",
			"$ErrorActionPreference='Stop'; [Net.ServicePointManager]::SecurityProtocol='Tls12'; Invoke-RestMethod -UseBasicParsing '" + t.Script + "' | Invoke-Expression"}})
	if installed() {
		return nil
	}
	if err == nil {
		err = errors.New("the installer ended, but the tool was not found")
	}
	return err
}
