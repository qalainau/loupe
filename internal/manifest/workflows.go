package manifest

type OrderCheck struct {
	Fields   []string          `json:"fields"`
	Output   string            `json:"output"`
	Values   map[string]string `json:"values,omitempty"`
	Expected *string           `json:"expected,omitempty"`
}
type SearchRace struct {
	Settled    string `json:"settled,omitempty"`
	ObserveMs  int    `json:"observe_ms,omitempty"`
	Field      string `json:"field"`
	First      string `json:"first"`
	Latest     string `json:"latest"`
	LatestPath string `json:"latest_path"`
	HoldPath   string `json:"hold_path"`
	Output     string `json:"output"`
	Expected   string `json:"expected"`
}
type Persistence struct {
	Preflight  string   `json:"preflight,omitempty"`
	Absent     string   `json:"absent,omitempty"`
	Fields     []string `json:"fields"`
	Save       string   `json:"save"`
	Saved      string   `json:"saved"`
	Reopen     string   `json:"reopen"`
	Cleanup    string   `json:"cleanup,omitempty"`
	Cleaned    string   `json:"cleaned,omitempty"`
	OrderScope string   `json:"order_scope,omitempty"`
	Order      []string `json:"order,omitempty"`
}

// CleanupGuard identifies a record created by a scenario whose save acknowledgement was lost.
type CleanupGuard struct {
	Absent string            `json:"absent" yaml:"absent"`
	Values map[string]string `json:"values" yaml:"values"`
}
