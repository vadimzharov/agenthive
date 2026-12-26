package netdiagram

// State describes the effective access represented by a diagram line.
type State string

const (
	StateAllowed     State = "allowed"
	StatePartly      State = "partly"
	StateBlocked     State = "blocked"
	StateProblem     State = "problem"
	StateOwnerCanAdd State = "ownerCanAdd"
)

// Place identifies an address, host, namespace, pod set, or gateway reachable on a line.
type Place struct {
	Kind   string   `json:"kind"`
	Value  string   `json:"value"`
	Ports  []string `json:"ports,omitempty"`
	Except []string `json:"except,omitempty"`
}

// Line contains the server-computed access state and its policy provenance.
type Line struct {
	ID      string   `json:"id"`
	State   State    `json:"state"`
	Reason  string   `json:"reason"`
	Places  []Place  `json:"places,omitempty"`
	Presets []string `json:"presets,omitempty"`
	Rules   []string `json:"rules,omitempty"`
	CanAdd  []string `json:"canAdd,omitempty"`
}

// Diagram separates inbound sources from outbound destinations.
type Diagram struct {
	In  []Line `json:"in"`
	Out []Line `json:"out"`
}
