// Command upstroke-mcp connects AI models to FL Studio.
//
//	upstroke-mcp [serve]        speak MCP on stdin and stdout
//	upstroke-mcp setup --json   install the scripts in FL Studio's folder
//	upstroke-mcp remove --json  take them out again
//	upstroke-mcp doctor --json  check everything, change nothing
//	upstroke-mcp midi-port-install, midi-port-remove  the two steps that need administrator rights
//	upstroke-mcp selftest       try the tools on the open project; needs the user's consent
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yagofor/upstroke/mcp/internal/bridge"
	"github.com/yagofor/upstroke/mcp/internal/midi"
	"github.com/yagofor/upstroke/mcp/internal/server"
	"github.com/yagofor/upstroke/mcp/internal/setup"
)

type folders []string

func (f *folders) String() string     { return "" }
func (f *folders) Set(v string) error { *f = append(*f, v); return nil }

func main() { os.Exit(run(os.Args[1:])) }

func run(args []string) int {
	if exit, ok := setup.Helper(args); ok {
		return exit
	}
	command := "serve"
	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		command, args = args[0], args[1:]
	}
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.Bool("json", true, "answer in JSON (the only format)")
	noAdmin := flags.Bool("no-admin", false, "setup, remove: never ask for administrator rights")
	loop := flags.Bool("loopmidi", false, "setup: make the port with loopMIDI, if our own cannot be used")
	var projects folders
	flags.Var(&projects, "projects", "folder with project files; can be given more than once")
	file := flags.String("file", "", "selftest: a project file the user picked, to describe its structure")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	switch command {
	case "serve":
		return serve(ctx, log, projects)
	case "setup":
		if *loop {
			return answer(setup.InstallLoopPort())
		}
		return answer(setup.Install(!*noAdmin))
	case "remove":
		return answer(setup.Remove(!*noAdmin))
	case "doctor":
		c, wake := client(setup.Places(), log)
		defer wake.Close()
		return answer(setup.Doctor(ctx, c))
	case "selftest":
		return selftest(ctx, log, *file)
	case "version":
		fmt.Println(setup.Version)
		return 0
	}
	fmt.Fprintln(os.Stderr, "commands: serve, setup, remove, doctor, selftest, version")
	return 2
}

func answer(r setup.Report) int {
	if !print(r) || !r.OK {
		return 1
	}
	return 0
}

func print(v any) bool {
	e := json.NewEncoder(os.Stdout)
	e.SetIndent("", "  ")
	return e.Encode(v) == nil
}

// selftest prints a report that the app shows to the user before sending it anywhere.
func selftest(ctx context.Context, log *slog.Logger, file string) int {
	places := setup.Places()
	c, wake := client(places, log)
	defer wake.Close()
	r := struct {
		setup.Report
		Test  *server.SelfTest `json:"selftest,omitempty"`
		Error string           `json:"error,omitempty"`
	}{Report: setup.Doctor(ctx, c)}
	if r.Connected {
		var err error
		if r.Test, err = server.New(options(c, places, log, nil)).RunSelfTest(ctx, file, true); err != nil {
			r.Error = bridge.Code(err)
		}
	}
	if !print(r) || r.Test == nil || !r.Test.Complete || !r.Test.Restored {
		return 1
	}
	return 0
}

func client(places []setup.Place, log *slog.Logger) (*bridge.Client, *midi.WakePort) {
	wake := midi.Waker(setup.PortName)
	c := &bridge.Client{Wake: wake.Wake, Observe: func(op string, calls int, took time.Duration, code string) {
		log.Info("bridge", "op", op, "calls", calls, "ms", took.Milliseconds(), "code", code)
	}}
	if len(places) > 0 {
		c.Dir = places[0].Device()
	}
	return c, wake
}

func options(c *bridge.Client, places []setup.Place, log *slog.Logger, projects []string) server.Options {
	o := server.Options{Bridge: c, WindowTitle: setup.WindowTitle, Log: log, Name: "upstroke", Version: setup.Version, Projects: projects}
	if len(places) > 0 {
		o.NotesDir = places[0].Notes()
		o.Projects = append(o.Projects, places[0].Projects())
	}
	return o
}

func serve(ctx context.Context, log *slog.Logger, projects []string) int {
	places := setup.Places()
	c, wake := client(places, log)
	defer wake.Close()
	o := options(c, places, log, projects)
	log.Info("start", "version", setup.Version, "user_data", len(places) > 0)
	if err := server.New(o).Run(ctx, &mcp.StdioTransport{}); err != nil && ctx.Err() == nil {
		log.Error("stop", "code", "transport")
		return 1
	}
	return 0
}
