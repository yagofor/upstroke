// Package gate stands between the models and FL Studio. Every tool call of
// every model passes through it, so there is one place that decides what is
// allowed, asks the user, and records what happened.
package gate

import "encoding/json"

// Mode is how much the user lets the models do on their own.
type Mode string

const (
	View Mode = "view" // look only
	Ask  Mode = "ask"  // every change needs a yes
	Auto Mode = "auto" // only changes that are hard to undo need a yes
)

// Valid reports whether m is a known mode.
func (m Mode) Valid() bool { return m == View || m == Ask || m == Auto }

// Tool is an MCP tool definition.
type Tool struct {
	Name         string          `json:"name"`
	Title        string          `json:"title,omitempty"`
	Description  string          `json:"description,omitempty"`
	InputSchema  json.RawMessage `json:"inputSchema"`
	OutputSchema json.RawMessage `json:"outputSchema,omitempty"`
	Annotations  *Annotations    `json:"annotations,omitempty"`
	Meta         map[string]any  `json:"_meta,omitempty"`
}

// Annotations are the standard MCP hints.
type Annotations struct {
	Title       string `json:"title,omitempty"`
	ReadOnly    *bool  `json:"readOnlyHint,omitempty"`
	Destructive *bool  `json:"destructiveHint,omitempty"`
	Idempotent  *bool  `json:"idempotentHint,omitempty"`
	OpenWorld   *bool  `json:"openWorldHint,omitempty"`
}

// Risk is what a tool can do. A tool that does not say is treated as the
// worst case.
type Risk string

const (
	Reads   Risk = "read"
	Changes Risk = "change"
	Risky   Risk = "risky"
)

// RiskOf reads the hints of a tool.
func RiskOf(t Tool) Risk {
	a := t.Annotations
	switch {
	case a != nil && a.ReadOnly != nil && *a.ReadOnly:
		return Reads
	case a != nil && a.ReadOnly != nil && a.Destructive != nil && !*a.Destructive:
		return Changes
	}
	return Risky
}

// riskOfCall also looks at the arguments: force overwrites what somebody has
// changed in the meantime, so it always needs a question.
func riskOfCall(t Tool, args json.RawMessage) Risk {
	r := RiskOf(t)
	var a struct {
		Force any `json:"force"`
	}
	if r == Changes && json.Unmarshal(args, &a) == nil && a.Force != nil && a.Force != false {
		return Risky
	}
	return r
}

// Verdict is the outcome of the rules.
type Verdict int

const (
	Deny Verdict = iota
	NeedsYes
	Allow
)

// Decide applies the rules. remembered means that the user said yes to this
// tool for the rest of the conversation; it never covers risky tools.
func Decide(m Mode, r Risk, remembered bool) Verdict {
	switch {
	case r == Reads:
		return Allow
	case m == Auto && r == Changes:
		return Allow
	case m == Ask && r == Changes && remembered:
		return Allow
	case m == Ask, m == Auto:
		return NeedsYes
	}
	return Deny // View, and any mode that this version does not know
}
