package manifest

// RecordChecks describe business outcomes on a disposable application instance.
// Operation selectors come from the application or a source-informed plan.
type RecordChecks struct {
	RowEdits             []RowEdit            `json:"row_edits,omitempty"`
	DragCancels          []DragCancel         `json:"drag_cancels,omitempty"`
	EquivalentActions    []EquivalentAction   `json:"equivalent_actions,omitempty"`
	ValidationRecoveries []ValidationRecovery `json:"validation_recoveries,omitempty"`
	AutosaveSwitches     []AutosaveSwitch     `json:"autosave_switches,omitempty"`
	UploadRaces          []UploadRace         `json:"upload_races,omitempty"`
}
type RecordOperation struct {
	Action   string `json:"action"`
	Selector string `json:"selector,omitempty"`
	Value    string `json:"value,omitempty"`
}
type RowEdit struct {
	Viewport   string            `json:"viewport,omitempty"`
	Rows       string            `json:"rows"` // selector matching each record container
	Key        string            `json:"key"`  // immutable DOM attribute with the record identifier
	Target     string            `json:"target"`
	Neighbor   string            `json:"neighbor"`
	Field      string            `json:"field"` // selector relative to the row
	Value      string            `json:"value"`
	BeforeEdit []RecordOperation `json:"before_edit"` // select, sort/filter or scroll
	Save       string            `json:"save"`
	Saved      string            `json:"saved"`
	Reopen     string            `json:"reopen"`
}
type DragCancel struct {
	Active          string `json:"active,omitempty"`
	Rows            string `json:"rows"`
	Key             string `json:"key"`
	From            string `json:"from"`
	To              string `json:"to"`
	Outside         string `json:"outside,omitempty"`
	ScrollContainer string `json:"scroll_container,omitempty"`
	Probe           string `json:"probe"`        // ordinary click after cancellation
	ProbeResult     string `json:"probe_result"` // initially hidden
}
type ActionVariant struct {
	Name  string            `json:"name"`
	Start string            `json:"start"` // equivalent fresh fixture per variant
	Steps []RecordOperation `json:"steps"`
}
type Observable struct {
	Selector string `json:"selector"`
	Before   string `json:"before"`
	After    string `json:"after"`
}
type EquivalentAction struct {
	Variants []ActionVariant `json:"variants"`
	Outputs  []Observable    `json:"outputs"` // count, source and copied data on each fixture
}
type RecordField struct {
	Selector string `json:"selector"`
	Value    string `json:"value"`
}
type ValidationRecovery struct {
	ErrorText   string        `json:"error_text,omitempty"`
	Field       string        `json:"field"`
	Invalid     string        `json:"invalid"`
	Valid       string        `json:"valid"`
	Keep        []RecordField `json:"keep"`
	Save        string        `json:"save"`
	Error       string        `json:"error"`
	Saved       string        `json:"saved"`
	Request     RequestMatch  `json:"request"`
	ErrorStatus int           `json:"error_status"`
	Reopen      string        `json:"reopen"`
	Count       string        `json:"count"`
	Before      int           `json:"before"`
	Record      string        `json:"record"` // persisted corrected field on the reopened page
}
type AutosaveSwitch struct {
	Field       string       `json:"field"`
	Value       string       `json:"value"`
	OtherValue  string       `json:"other_value"`
	Switch      string       `json:"switch"`
	OtherMarker string       `json:"other_marker"`
	First       string       `json:"first"` // persisted record URLs
	Second      string       `json:"second"`
	Request     RequestMatch `json:"request"`
}
type UploadRace struct {
	Settled            string       `json:"settled,omitempty"`
	Input              string       `json:"input"`
	Request            RequestMatch `json:"request"`
	ReplacementRequest string       `json:"replacement_request,omitempty"` // same path by default
	Cancel             string       `json:"cancel,omitempty"`
	Save               string       `json:"save"`
	Saved              string       `json:"saved"`
	Reopen             string       `json:"reopen"`
	Attachments        string       `json:"attachments"`              // selector matching each persisted attachment
	NameAttribute      string       `json:"name_attribute,omitempty"` // default: textContent
}

// RecordSelection identifies fields in a rendered or virtualized collection.
type RecordSelection struct {
	Key      string `json:"key" yaml:"key"`
	Field    string `json:"field" yaml:"field"`
	Target   string `json:"target" yaml:"target"`
	Neighbor string `json:"neighbor" yaml:"neighbor"`
	Viewport string `json:"viewport,omitempty" yaml:"viewport,omitempty"`
}
