// devstudio stands in for the FL Studio MCP server while developing and in
// automatic tests. It keeps a pretend project in memory.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] != "serve" {
		fmt.Println(`{"ok":true,"script":{"installed":true,"up_to_date":true},"studio":{"installed":false,"running":false},"problems":["pretend_server"]}`)
		return
	}
	type object = map[string]any
	tempo := 120
	tool := func(name, title string, read, destroys bool, props object) object {
		return object{"name": name, "title": title, "description": title + " (pretend project)",
			"inputSchema": object{"type": "object", "properties": props},
			"annotations": object{"title": title, "readOnlyHint": read, "destructiveHint": destroys, "idempotentHint": true}}
	}
	in := bufio.NewReader(os.Stdin)
	out := json.NewEncoder(os.Stdout)
	for {
		line, err := in.ReadBytes('\n')
		if err != nil {
			return
		}
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Name string `json:"name"`
				Args struct {
					BPM int `json:"bpm"`
				} `json:"arguments"`
			} `json:"params"`
		}
		if json.Unmarshal(line, &m) != nil || m.ID == nil {
			continue
		}
		var result any
		switch m.Method {
		case "initialize":
			result = object{"protocolVersion": "2025-06-18", "capabilities": object{"tools": object{}}, "serverInfo": object{"name": "devstudio", "version": "0"}}
		case "tools/list":
			result = object{"tools": []object{
				tool("get_tempo", "Read the tempo", true, false, object{}),
				tool("set_tempo", "Set the tempo", false, false, object{"bpm": object{"type": "integer"}}),
				tool("clear_pattern", "Delete all notes of the pattern", false, true, object{}),
			}}
		case "tools/call":
			text := fmt.Sprintf("tempo=%d", tempo)
			var data any
			switch m.Params.Name {
			case "status":
				data = object{"fl_studio": "26.2", "project_file": "demo.flp", "tempo": tempo}
			case "project_overview":
				var channels []object
				for i, name := range []string{"Kick", "Clap", "Hat", "Bass", "Keys", "Pad", "Lead", "Vocal"} {
					channels = append(channels, object{"channel": i, "name": name, "mixer_track": i + 1, "volume": 0.4 + float64(i*5%7)/12})
				}
				data = object{"channels": channels}
			}
			if m.Params.Name == "set_tempo" {
				tempo = m.Params.Args.BPM
				text = fmt.Sprintf("tempo is now %d", tempo)
			} else if m.Params.Name == "clear_pattern" {
				text = "cleared"
			}
			result = object{"content": []object{{"type": "text", "text": text}}, "structuredContent": data}
		default:
			result = object{}
		}
		_ = out.Encode(object{"jsonrpc": "2.0", "id": m.ID, "result": result})
	}
}
