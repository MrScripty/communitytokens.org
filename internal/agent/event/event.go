// Package event holds the shapes of the JSON lines ct-agent writes on standard output for a
// supervisor: the result or error of `--json` on enroll, configure, status and version, and the
// lifecycle events of `run --events json`. Every shape is here, so the field names have one home;
// event_test.go pins them, and docs/architecture/3-components-agent.md documents them.
//
// Each line is one JSON object that opens with "v" (SchemaVersion), "type" and "time". A field
// is added in a later release without a new version; a rename or a removal takes a new version.
// Prompt and answer text appear in no event.
package event

import (
	"encoding/json"
	"io"
	"sync"
	"time"
)

// SchemaVersion is "v" on every line.
const SchemaVersion = 1

// TimeFormat is "time" on every line: RFC 3339 in UTC with milliseconds.
const TimeFormat = "2006-01-02T15:04:05.000Z07:00"

// Event is one JSON line. Kind is its "type".
type Event interface {
	Kind() string
	header() *Head
}

// Head opens every line. Writer fills it.
type Head struct {
	V    int    `json:"v"`
	Type string `json:"type"`
	Time string `json:"time"`
}

func (h *Head) header() *Head { return h }

// List is a list of names that is written as [] when empty, so a reader never meets null.
type List []string

// MarshalJSON writes an empty list as [].
func (l List) MarshalJSON() ([]byte, error) {
	if l == nil {
		return []byte("[]"), nil
	}
	return json.Marshal([]string(l))
}

// Engine names the engine at an address.
type Engine struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	URL     string `json:"url"`
}

// Starting: run has taken the configuration's lock and is about to read the engine.
type Starting struct {
	Head
	Box          string `json:"box"`
	Server       string `json:"server"`
	Config       string `json:"config"`
	AgentVersion string `json:"agent_version"`
	EngineURL    string `json:"engine_url"`
	Models       List   `json:"models"` // the models config.json shares
}

// EngineDetected: run read the engine and found shared models on it, at start, after a new
// enrollment, or (Recovered) when a call reached the engine again after an EngineLost.
type EngineDetected struct {
	Head
	Engine       Engine `json:"engine"`
	Models       List   `json:"models"`       // the shared models the engine has
	Capabilities List   `json:"capabilities"` // the endpoints the card offers
	Recovered    bool   `json:"recovered"`
}

// EngineLost: the engine did not answer, at start (run then ends with an error) or on a call.
type EngineLost struct {
	Head
	EngineURL string `json:"engine_url"`
	Reason    string `json:"reason"`
}

// Connected: the gateway welcomed the agent, and the box is online.
type Connected struct {
	Head
	Box    string `json:"box"`
	API    string `json:"api"`
	Models List   `json:"models"`
}

// ModelsChanged: a rescan changed the shared models while run serves, and the next hello carries
// Models. Count is len(Models); none left is 0. It names models only, never a prompt.
type ModelsChanged struct {
	Head
	Models List `json:"models"`
	Count  int  `json:"count"`
}

// Disconnected: the connection ended or could not open (WasConnected false). Run connects again
// after RetryInMS; when TokenRefused, it reads config.json again first.
type Disconnected struct {
	Head
	Reason       string `json:"reason"`
	WasConnected bool   `json:"was_connected"`
	TokenRefused bool   `json:"token_refused"`
	RetryInMS    int64  `json:"retry_in_ms"`
}

// The outcomes of a Call.
const (
	OutcomeCompleted = "completed" // the engine's answer went back whole, with Status
	OutcomeRefused   = "refused"   // the agent answered Status itself and the engine never saw the call
	OutcomeFailed    = "failed"    // the call ended with an error frame; Error says why
	OutcomeCancelled = "cancelled" // the gateway or a stop cancelled the call before its answer ended
)

// Call: one relayed call ended. It carries counts and timings; prompt and answer text never.
type Call struct {
	Head
	Request    int64  `json:"request,omitempty"` // the number in run's log lines; absent for a call refused before it got one
	Endpoint   string `json:"endpoint"`          // the path, such as /v1/chat/completions
	Model      string `json:"model,omitempty"`
	Status     int    `json:"status,omitempty"` // the HTTP status sent back; absent when none was
	Outcome    string `json:"outcome"`
	Error      string `json:"error,omitempty"`      // the agent's own reason for a failed call
	TokensIn   *int   `json:"tokens_in,omitempty"`  // the engine's prompt token count; absent when it reported none
	TokensOut  *int   `json:"tokens_out,omitempty"` // the engine's completion token count; absent when it reported none
	DurationMS int64  `json:"duration_ms"`
}

// The modes of ShuttingDown.
const (
	ModeDrain = "drain" // SIGTERM: calls in flight finish, up to the drain timeout; new calls get 503
	ModeAbort = "abort" // Ctrl-C, a second signal or the drain timeout: calls in flight stop at once
)

// ShuttingDown: run is stopping.
type ShuttingDown struct {
	Head
	Mode           string `json:"mode"`
	InFlight       int    `json:"in_flight"`
	DrainTimeoutMS int64  `json:"drain_timeout_ms,omitempty"`
}

// The reasons of Stopped.
const (
	ReasonStopped        = "stopped"         // a stop ended run
	ReasonDrained        = "drained"         // every call in flight finished before the drain timeout
	ReasonDrainTimeout   = "drain_timeout"   // the drain timeout stopped the calls still in flight
	ReasonAlreadyServing = "already_serving" // another run serves this box from this configuration
)

// Stopped: run is about to exit 0. It is the last line of a run that ends without an error.
type Stopped struct {
	Head
	Box    string `json:"box"`
	Reason string `json:"reason"`
}

// Version is the result of `version --json`.
type Version struct {
	Head
	Version  string `json:"version"`
	Revision string `json:"revision"`
}

// StatusEngine is the engine part of Status.
type StatusEngine struct {
	URL       string `json:"url"`
	Answering bool   `json:"answering"`
	Name      string `json:"name,omitempty"`
	Version   string `json:"version,omitempty"`
	Missing   List   `json:"missing,omitempty"` // shared models the engine lacks
	Error     string `json:"error,omitempty"`   // why the address is refused, or that nothing answers there
}

// Status is the result of `status --json`.
type Status struct {
	Head
	Box            string       `json:"box"`
	Server         string       `json:"server"`
	API            string       `json:"api"`
	Models         List         `json:"models"`
	AllowTools     bool         `json:"allow_tools"`
	AllowEndpoints List         `json:"allow_endpoints"`
	VouchedOnly    bool         `json:"vouched_only"`
	Engine         StatusEngine `json:"engine"`
	BoxStatus      string       `json:"box_status"`                 // the gateway's word for the box, such as online; "" when it gave none
	BoxStatusError string       `json:"box_status_error,omitempty"` // why the gateway gave none
	BoxTokenSource string       `json:"box_token_source"`           // where run gets the box token: BoxToken*
	Config         string       `json:"config"`
}

// Configured is the result of `configure --json`.
type Configured struct {
	Head
	Box            string `json:"box"`
	Config         string `json:"config"`
	Engine         Engine `json:"engine"`
	Models         List   `json:"models"`
	AllowTools     bool   `json:"allow_tools"`
	AllowEndpoints List   `json:"allow_endpoints"`
	VouchedOnly    bool   `json:"vouched_only"`
}

// Confirm: enroll redeemed the code, and the producer types ConfirmCode on the page and presses
// Confirm before ExpiresAt. Enroll writes it before it waits, then Enrolled or Failure.
type Confirm struct {
	Head
	ConfirmCode string `json:"confirm_code"` // XXX-XXX, as the page asks for it
	ExpiresAt   string `json:"expires_at"`   // TimeFormat
}

// Enrolled is the result of `enroll --json`.
type Enrolled struct {
	Head
	Box            string `json:"box"`
	Server         string `json:"server"`
	API            string `json:"api"`
	Card           string `json:"card"`
	Config         string `json:"config"`
	Engine         Engine `json:"engine"`
	Models         List   `json:"models"`
	AllowTools     bool   `json:"allow_tools"`
	AllowEndpoints List   `json:"allow_endpoints"`
	VouchedOnly    bool   `json:"vouched_only"`
	// BoxToken is the new box token, present only with --no-save-token: the supervisor keeps it
	// and passes it to run with --token-stdin or --token-fd (ADR 0021).
	BoxToken string `json:"box_token,omitempty"`
}

// The values of Status.BoxTokenSource.
const (
	BoxTokenSaved      = "saved"      // config.json holds it
	BoxTokenSupervisor = "supervisor" // enroll ran with --no-save-token: the supervisor passes it to run
	BoxTokenMissing    = "missing"    // neither: enroll again or pass it to run
)

// Failure is the last line of a command that failed: Error is a stable code (Code*), Message the
// text a person reads, and ExitCode the process's exit status.
type Failure struct {
	Head
	Command  string `json:"command"`
	Error    string `json:"error"`
	Message  string `json:"message"`
	ExitCode int    `json:"exit_code"`
}

func (*Starting) Kind() string       { return "starting" }
func (*EngineDetected) Kind() string { return "engine_detected" }
func (*EngineLost) Kind() string     { return "engine_lost" }
func (*Connected) Kind() string      { return "connected" }
func (*Disconnected) Kind() string   { return "disconnected" }
func (*ModelsChanged) Kind() string  { return "models_changed" }
func (*Call) Kind() string           { return "call" }
func (*ShuttingDown) Kind() string   { return "shutting_down" }
func (*Stopped) Kind() string        { return "stopped" }
func (*Version) Kind() string        { return "version" }
func (*Status) Kind() string         { return "status" }
func (*Configured) Kind() string     { return "configured" }
func (*Confirm) Kind() string        { return "confirm" }
func (*Enrolled) Kind() string       { return "enrolled" }
func (*Failure) Kind() string        { return "error" }

// The error codes of Failure. A code keeps its meaning; new ones may be added.
const (
	CodeUsage              = "usage"               // a command, flag or argument is wrong
	CodeNotEnrolled        = "not_enrolled"        // no config.json
	CodeConfigInvalid      = "config_invalid"      // config.json cannot be read or lacks what the command needs
	CodeEngineAddress      = "engine_address"      // the engine address is not a loopback address
	CodeEngineUnavailable  = "engine_unavailable"  // no engine answers
	CodeModelUnavailable   = "model_unavailable"   // the engine lacks the model, or has none
	CodeGatewayUnreachable = "gateway_unreachable" // the gateway cannot be reached
	CodeGatewayRefused     = "gateway_refused"     // the gateway answered with an error
	CodeTokenRefused       = "token_refused"       // the gateway no longer accepts the box token
	CodeBoxDisabled        = "box_disabled"        // the operator disabled the box
	CodeConfirmTimeout     = "confirm_timeout"     // nobody pressed Confirm within 10 minutes
	CodeLocked             = "locked"              // another run serves another box from this configuration
	CodeStopped            = "stopped"             // a signal stopped the command before it finished
	CodeInternal           = "internal"            // anything else
)

// ExitCode is the exit status a command that fails with code ends with under --json or
// --events json: 2 usage, 3 configuration, 4 engine and models, 5 gateway, 6 another run, and 1
// for anything else. "" is success, 0.
func ExitCode(code string) int {
	switch code {
	case "":
		return 0
	case CodeUsage:
		return 2
	case CodeNotEnrolled, CodeConfigInvalid:
		return 3
	case CodeEngineAddress, CodeEngineUnavailable, CodeModelUnavailable:
		return 4
	case CodeGatewayUnreachable, CodeGatewayRefused, CodeTokenRefused, CodeBoxDisabled, CodeConfirmTimeout:
		return 5
	case CodeLocked:
		return 6
	}
	return 1
}

// Writer writes events as JSON lines, one Write at a time, so lines from many goroutines stay whole.
type Writer struct {
	mu  sync.Mutex
	w   io.Writer
	now func() time.Time
}

// NewWriter writes to w, stamping each line with now.
func NewWriter(w io.Writer, now func() time.Time) *Writer {
	if now == nil {
		now = time.Now
	}
	return &Writer{w: w, now: now}
}

// Write fills ev's head and writes it as one line.
func (w *Writer) Write(ev Event) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	h := ev.header()
	h.V, h.Type, h.Time = SchemaVersion, ev.Kind(), w.now().UTC().Format(TimeFormat)
	b, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	_, err = w.w.Write(append(b, '\n'))
	return err
}
