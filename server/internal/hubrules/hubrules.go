// Package hubrules holds the pure rules of the notification hub (docs/features/notifications.md):
// the message envelope and its limits, who may notify whom, broadcast expansion, the delivery
// signature and the retry schedule. It does no network, file system, process or clock work, so
// the envelope does not depend on how a message travels.
package hubrules

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"time"
	"unicode"
	"unicode/utf8"
)

// HubURL is the base URL apps get in HOMEBASE_HUB_URL. HomeBase's port is fixed.
const HubURL = "http://127.0.0.1:4300/hub/v1"

// Broadcast is the `to` value that addresses every eligible receiver.
const Broadcast = "*"

// EnvelopeVersion is the version of the envelope.
const EnvelopeVersion = 1

// Limits.
const (
	MaxTitleRunes = 200
	MaxBodyRunes  = 4000
	MaxDataBytes  = 16 << 10
	// MaxQueuedPerReceiver is how many undelivered messages one receiver may have.
	MaxQueuedPerReceiver = 500
	// MaxInboxBatch is the most messages one inbox read or acknowledgement covers.
	MaxInboxBatch = 200
)

// Priorities.
const (
	PriorityLow    = "low"
	PriorityNormal = "normal"
	PriorityHigh   = "high"
)

// typePattern is the shape of a message type, also used by the manifest's accepts list.
var typePattern = regexp.MustCompile(`^[a-z0-9]+(?:[.-][a-z0-9]+)*$`)

// MaxTypeLen is the longest message type.
const MaxTypeLen = 64

// ValidType reports whether s is a valid message type.
func ValidType(s string) bool { return len(s) <= MaxTypeLen && typePattern.MatchString(s) }

// Errors of Resolve, in the order the hub checks them.
var (
	ErrSameApp        = errors.New("an app cannot notify itself")
	ErrUnknownTo      = errors.New("no app with this id receives notifications")
	ErrNotAccepted    = errors.New("the app does not accept this message type")
	ErrNotAllowed     = errors.New("the app does not accept messages from this sender")
	ErrNoReceivers    = errors.New("no app accepts this message from this sender")
	ErrInvalidMessage = errors.New("the message is invalid")
)

// FieldError names the field of a message that broke a rule.
type FieldError struct {
	Field   string
	Message string
}

func (e *FieldError) Error() string { return e.Field + ": " + e.Message }

// Is makes errors.Is(err, ErrInvalidMessage) true for every field error.
func (e *FieldError) Is(target error) bool { return target == ErrInvalidMessage }

// Message is what a sender submits.
type Message struct {
	To       string
	Type     string
	Priority string // empty means normal
	Title    string
	Body     string
	Data     json.RawMessage // a JSON object; empty means none
}

// Envelope is the message as a receiver gets it. The hub sets everything but the content, so a
// sender cannot claim another app's name.
type Envelope struct {
	Version   int             `json:"version"`
	ID        string          `json:"id"`
	From      string          `json:"from"`
	To        string          `json:"to"`
	Type      string          `json:"type"`
	Priority  string          `json:"priority"`
	Title     string          `json:"title"`
	Body      string          `json:"body,omitempty"`
	Data      json.RawMessage `json:"data,omitempty"`
	CreatedAt string          `json:"createdAt"`
}

// Validate checks the rules the schema cannot express and returns the first broken one.
func Validate(m Message) *FieldError {
	switch {
	case m.To != Broadcast && !validID(m.To):
		return &FieldError{"to", "must be an app id or *"}
	case !ValidType(m.Type):
		return &FieldError{"type", "must be lower case words joined by . or -, at most 64 characters"}
	case m.Priority != "" && !slices.Contains([]string{PriorityLow, PriorityNormal, PriorityHigh}, m.Priority):
		return &FieldError{"priority", "must be low, normal or high"}
	}
	if n := utf8.RuneCountInString(m.Title); n < 1 || n > MaxTitleRunes || !utf8.ValidString(m.Title) || hasControl(m.Title) {
		return &FieldError{"title", "must be 1 to 200 characters without control characters"}
	}
	if utf8.RuneCountInString(m.Body) > MaxBodyRunes || !utf8.ValidString(m.Body) || hasBodyControl(m.Body) {
		return &FieldError{"body", "must be at most 4000 characters without control characters other than line breaks and tabs"}
	}
	if len(m.Data) > 0 {
		if len(m.Data) > MaxDataBytes {
			return &FieldError{"data", "must be at most 16 KiB"}
		}
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(m.Data, &obj); err != nil || obj == nil {
			return &FieldError{"data", "must be a JSON object"}
		}
	}
	return nil
}

// NewEnvelope builds the envelope for one receiver. The message must have passed Validate.
func NewEnvelope(m Message, id, from, to string, createdAt time.Time) Envelope {
	e := Envelope{Version: EnvelopeVersion, ID: id, From: from, To: to, Type: m.Type, Priority: m.Priority,
		Title: m.Title, Body: m.Body, Data: m.Data, CreatedAt: createdAt.UTC().Format(time.RFC3339)}
	if e.Priority == "" {
		e.Priority = PriorityNormal
	}
	return e
}

var idPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,30}[a-z0-9])?$`)

// validID reports whether s has the shape of an app id.
func validID(s string) bool { return idPattern.MatchString(s) }

func hasControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func hasBodyControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' {
			return true
		}
	}
	return false
}

// Peer is an approved app that declared notifications in homebase.json.
type Peer struct {
	ID      string
	Name    string
	Accepts []string
	Webhook string
	From    []string // sender ids, or exactly ["*"]
	// Port is the loopback port of the running app, 0 when it is not running.
	Port int
}

// Running reports whether the peer can be called now.
func (p Peer) Running() bool { return p.Port > 0 }

// AllowsSender reports whether the peer's from list names sender.
func (p Peer) AllowsSender(sender string) bool {
	return slices.Contains(p.From, "*") || slices.Contains(p.From, sender)
}

// AcceptsType reports whether the peer lists typ in accepts.
func (p Peer) AcceptsType(typ string) bool { return slices.Contains(p.Accepts, typ) }

// Eligible reports whether sender may send a message of type typ to p: never to itself, and only
// when p accepts the type and allows the sender.
func Eligible(p Peer, sender, typ string) bool {
	return p.ID != sender && p.AcceptsType(typ) && p.AllowsSender(sender)
}

// Visible reports whether p belongs in sender's receiver list.
func Visible(p Peer, sender string) bool { return p.ID != sender && p.AllowsSender(sender) }

// Resolve returns the receivers of a message from sender to `to`, sorted by id. A direct
// message fails with the first rule it breaks; a broadcast goes to every eligible peer and fails
// with ErrNoReceivers when there is none.
func Resolve(peers []Peer, sender, to, typ string) ([]Peer, error) {
	if to == Broadcast {
		var out []Peer
		for _, p := range peers {
			if Eligible(p, sender, typ) {
				out = append(out, p)
			}
		}
		if len(out) == 0 {
			return nil, ErrNoReceivers
		}
		slices.SortFunc(out, func(a, b Peer) int { return compare(a.ID, b.ID) })
		return out, nil
	}
	if to == sender {
		return nil, ErrSameApp
	}
	i := slices.IndexFunc(peers, func(p Peer) bool { return p.ID == to })
	switch {
	case i < 0:
		return nil, ErrUnknownTo
	case !peers[i].AllowsSender(sender):
		return nil, ErrNotAllowed
	case !peers[i].AcceptsType(typ):
		return nil, ErrNotAccepted
	}
	return []Peer{peers[i]}, nil
}

func compare(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// RetryDelays is the wait before each new try of a failed delivery: four tries in all. After the
// last one the message stays queued for the receiver's inbox.
var RetryDelays = []time.Duration{time.Second, 4 * time.Second, 15 * time.Second}

// RetryDelay returns the wait after try number attempt (1 is the first try) and whether another
// try follows.
func RetryDelay(attempt int) (time.Duration, bool) {
	if attempt < 1 || attempt > len(RetryDelays) {
		return 0, false
	}
	return RetryDelays[attempt-1], true
}

// MaxOpenPathBytes is the longest sign-in path an app may answer to its open call.
const MaxOpenPathBytes = 2048

// ValidOpenPath reports whether p is acceptable as the path an app answers to its open call: it
// starts with exactly one "/", is at most MaxOpenPathBytes long and has no control character,
// space or backslash. It may hold "?" and "#". HomeBase puts the path after an address it chose
// itself, so a path can never name another host.
func ValidOpenPath(p string) bool {
	if len(p) == 0 || len(p) > MaxOpenPathBytes || p[0] != '/' || (len(p) > 1 && p[1] == '/') {
		return false
	}
	for _, r := range p {
		if unicode.IsControl(r) || unicode.IsSpace(r) || r == '\\' {
			return false
		}
	}
	return true
}

// Signature is the value of X-HomeBase-Signature: sha256= and the hex HMAC-SHA256, keyed with the
// receiver's own token, of the timestamp, a dot and the exact body.
func Signature(token, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(token))
	mac.Write([]byte(timestamp))
	mac.Write([]byte("."))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// VerifySignature compares got with the expected signature in constant time.
func VerifySignature(token, timestamp string, body []byte, got string) bool {
	return hmac.Equal([]byte(Signature(token, timestamp, body)), []byte(got))
}

// Refusals of a self-update request (POST /hub/v1/self/update). The supervisor returns them and
// the hub maps them to problem codes, so neither package imports the other.
var (
	// ErrNotDesktopRun means the caller's run is not a desktop run.
	ErrNotDesktopRun = errors.New("the caller's run is not a desktop run")
	// ErrUpdateNotApproved means the approved manifest does not allow updates through HomeBase.
	ErrUpdateNotApproved = errors.New("the approved manifest does not allow updates through HomeBase")
	// ErrRunNotReady means the run has not answered health yet, or is stopping.
	ErrRunNotReady = errors.New("the run has not answered health yet, or is stopping")
	// ErrUpdateInProgress means an update install is already pending or running for the app.
	ErrUpdateInProgress = errors.New("an update is installing")
)

// UpdateTooSoonError says an install run started for this app less than the install limit ago.
type UpdateTooSoonError struct {
	// Wait is how long until the next install run may start.
	Wait time.Duration
}

func (e *UpdateTooSoonError) Error() string {
	return "an update was installed for this app a few minutes ago; try again in " + e.Wait.Round(time.Second).String()
}
