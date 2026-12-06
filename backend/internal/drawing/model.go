package drawing

import "encoding/json"

type DocumentSnapshot struct {
    Store  map[string]json.RawMessage `json:"store"`
    Schema json.RawMessage            `json:"schema"`
}

type Snapshot struct {
    Document DocumentSnapshot `json:"document"`
    Session  json.RawMessage  `json:"session"`
}

type ClientMessage struct {
	Type     string            `json:"type"`
	Snapshot *Snapshot         `json:"snapshot,omitempty"`
	Added    []json.RawMessage `json:"added,omitempty"`
	Updated  []json.RawMessage `json:"updated,omitempty"`
	Removed  []string          `json:"removed,omitempty"`
}

type ServerMessage struct {
	Type     string            `json:"type"`
	Snapshot *Snapshot         `json:"snapshot,omitempty"`
	Added    []json.RawMessage `json:"added,omitempty"`
	Updated  []json.RawMessage `json:"updated,omitempty"`
	Removed  []string          `json:"removed,omitempty"`
}
