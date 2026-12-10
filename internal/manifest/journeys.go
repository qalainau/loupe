package manifest

type JourneyEdit struct {
	Field string `json:"field"`
	Value string `json:"value"`
}
type RetrySave struct {
	Edits   []JourneyEdit `json:"edits"`
	Save    string        `json:"save"`
	Request RequestMatch  `json:"request"`
	Error   string        `json:"error"`
	Retry   string        `json:"retry"`
	Saved   string        `json:"saved"`
	Reopen  string        `json:"reopen"`
	Count   string        `json:"count"` // visible output containing the persisted record count
	Before  string        `json:"before"`
}
type ConcurrentEdit struct {
	First    JourneyEdit `json:"first"`
	Second   JourneyEdit `json:"second"`
	Save     string      `json:"save"`
	Saved    string      `json:"saved"`
	Peer     string      `json:"peer,omitempty"`
	Conflict string      `json:"conflict,omitempty"`
}
type HistoryCheck struct {
	Edits          []JourneyEdit `json:"edits,omitempty"`
	Link           string        `json:"link"`
	Detail         string        `json:"detail,omitempty"`
	Scroll         bool          `json:"scroll,omitempty"`
	ScrollSelector string        `json:"scroll_selector,omitempty"`
	Reload         bool          `json:"reload,omitempty"`
}
