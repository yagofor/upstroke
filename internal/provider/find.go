package provider

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/yagofor/upstroke/internal/paths"
	"github.com/yagofor/upstroke/internal/proc"
)

// find returns the absolute path of a tool, or "". dirs are the places that
// the vendor's installer uses; they come before PATH because an app that was
// already running does not see a PATH that an installer has just changed.
func find(name string, dirs ...string) string {
	exts := []string{""}
	if runtime.GOOS == "windows" {
		exts = []string{".exe", ".cmd"}
	}
	if d := envDir("LOCALAPPDATA", "Microsoft", "WinGet"); d != "" {
		dirs = append(dirs, filepath.Join(d, "Links"))
		// Without developer mode winget makes no link and only extends PATH.
		more, _ := filepath.Glob(filepath.Join(d, "Packages", "*", name+".exe"))
		for _, m := range more {
			dirs = append(dirs, filepath.Dir(m))
		}
	}
	for _, d := range append(dirs, filepath.SplitList(searchPath())...) {
		if !filepath.IsAbs(d) {
			continue // never run something from the current folder
		}
		for _, e := range exts {
			p := filepath.Join(d, name+e)
			if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
				if _, err := exec.LookPath(p); err == nil {
					return p
				}
			}
		}
	}
	return ""
}

func home(parts ...string) string {
	h, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(append([]string{h}, parts...)...)
}

func envDir(name string, parts ...string) string {
	d := os.Getenv(name)
	if d == "" {
		return ""
	}
	return filepath.Join(append([]string{d}, parts...)...)
}

var versionRE = regexp.MustCompile(`\d+\.\d+\.\d+`)

func version(ctx context.Context, path string, env []string) string {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := proc.Output(ctx, proc.Spec{Path: path, Args: []string{"--version"}, Env: env, Dir: paths.Empty()})
	if err != nil {
		return ""
	}
	return versionRE.FindString(string(out))
}

// classify maps a CLI's error text to a Problem. The structured codes that a
// tool gives are preferred; this is for the ones that only print a sentence.
func classify(s string) Problem {
	l := strings.ToLower(s)
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(l, w) {
				return true
			}
		}
		return false
	}
	switch {
	case has("unknown option", "unexpected argument", "unknown flag", "flag provided but not defined"):
		return Outdated
	case has("not logged in", "authentication", "unauthorized", "please run /login", "sign in", "log in", "oauth token", "invalid api key"):
		return SignedOut
	case has("usage limit", "rate limit", "quota", "resource_exhausted", "hit your limit", "credit balance"):
		return LimitReached
	case has("overloaded", "capacity", "unavailable due to"):
		return Overloaded
	case has("prompt is too long", "context window", "context length"):
		return ContextFull
	case has("model") && has("not found", "not exist", "not available", "not supported", "no access", "may not have access"):
		return ModelMissing
	case has("enotfound", "econnrefused", "network", "dns", "connection error", "unable to connect", "timed out"):
		return Offline
	}
	return Unknown
}

// Find returns the program that is used for a tool, or "".
func Find(tool string) string {
	switch tool {
	case "agy":
		return (&Antigravity{}).exe()
	case "codex":
		return (&Codex{}).exe()
	case "claude":
		return (&Claude{}).exe()
	}
	return ""
}
