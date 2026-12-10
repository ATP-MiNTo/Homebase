// Package manifest parses and validates homebase.json (docs/app-protocol.md). It is pure: it
// takes bytes and returns a value or the first error with its field path and a stable code.
package manifest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// FileName is the manifest at an app's repository root.
const FileName = "homebase.json"

// MaxSize is the largest accepted manifest.
const MaxSize = 16 << 10

// HomeBasePort is the port of HomeBase itself, never an app's.
const HomeBasePort = 4300

// Error codes.
const (
	CodeTooLarge      = "manifest_too_large"
	CodeSyntax        = "manifest_syntax"
	CodeUnknownField  = "manifest_unknown_field"
	CodeMissing       = "manifest_missing_field"
	CodeType          = "manifest_bad_type"
	CodeProtocol      = "manifest_bad_protocol"
	CodeID            = "manifest_bad_id"
	CodeName          = "manifest_bad_name"
	CodeBranch        = "manifest_bad_branch"
	CodeStart         = "manifest_bad_start"
	CodeHealth        = "manifest_bad_health"
	CodeOpen          = "manifest_bad_open"
	CodeRequires      = "manifest_bad_requires"
	CodePort          = "manifest_bad_port"
	CodeNotifications = "manifest_bad_notifications"
	CodeTrailingValue = "manifest_trailing_value"
)

// Error is a validation failure for one field.
type Error struct {
	Field   string
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Field + ": " + e.Message }

// Start holds the start command for each OS family.
type Start struct {
	Unix    []string
	Windows []string
}

// For returns the command for goos ("windows" or any other).
func (s Start) For(goos string) []string {
	if goos == "windows" {
		return s.Windows
	}
	return s.Unix
}

// Requirement is a minimum tool version.
type Requirement struct {
	Tool    string
	Version Version
}

// Limits of the notifications field.
const (
	MaxAccepts = 32
	MaxFrom    = 64
	maxTypeLen = 64
	// AnySender in the from list lets every app notify this one.
	AnySender = "*"
)

var typePattern = regexp.MustCompile(`^[a-z0-9]+(?:[.-][a-z0-9]+)*$`)

// Notifications is what an app declares to receive messages from other apps
// (docs/notifications-protocol.md). An app without it can still send.
type Notifications struct {
	Accepts []string // message types
	Webhook string   // path on the app that takes POSTed messages
	From    []string // sender ids, or exactly ["*"]
}

// Manifest is a validated homebase.json.
type Manifest struct {
	Protocol int
	ID       string
	Name     string
	Branch   string
	Start    Start
	Health   string
	Open     string        // path HomeBase calls to get a sign-in link; "" when the app has none
	Requires []Requirement // sorted by tool name
	Port     int           // 0 when proxied

	Notifications *Notifications // nil when the app does not receive
}

// Tools known to the requires field.
var Tools = []string{"git", "go", "node", "pnpm"}

var idPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,30}[a-z0-9])?$`)

type rawStart struct {
	Unix    *[]string `json:"unix"`
	Windows *[]string `json:"windows"`
}

type raw struct {
	Protocol *json.RawMessage  `json:"protocol"`
	ID       *string           `json:"id"`
	Name     *string           `json:"name"`
	Branch   *string           `json:"branch"`
	Start    *rawStart         `json:"start"`
	Health   *string           `json:"health"`
	Open     *string           `json:"open"`
	Requires map[string]string `json:"requires"`
	Port     *json.RawMessage  `json:"port"`

	Notifications *rawNotifications `json:"notifications"`
}

type rawNotifications struct {
	Accepts *[]string `json:"accepts"`
	Webhook *string   `json:"webhook"`
	From    *[]string `json:"from"`
}

// Parse decodes and validates data.
func Parse(data []byte) (Manifest, *Error) {
	if len(data) > MaxSize {
		return Manifest{}, &Error{Field: "", Code: CodeTooLarge, Message: fmt.Sprintf("larger than %d bytes", MaxSize)}
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var r raw
	if err := dec.Decode(&r); err != nil {
		return Manifest{}, decodeError(err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Manifest{}, &Error{Code: CodeTrailingValue, Message: "must hold exactly one JSON object"}
	}
	return validate(r)
}

func decodeError(err error) *Error {
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		field := typeErr.Field
		return &Error{Field: field, Code: CodeType, Message: "has the wrong type, want " + typeErr.Type.String()}
	}
	msg := err.Error()
	if name, ok := strings.CutPrefix(msg, "json: unknown field "); ok {
		name = strings.Trim(name, `"`)
		return &Error{Field: name, Code: CodeUnknownField, Message: "is not a field of protocol 1"}
	}
	return &Error{Code: CodeSyntax, Message: "is not valid JSON: " + strings.TrimPrefix(msg, "json: ")}
}

func validate(r raw) (Manifest, *Error) {
	var m Manifest
	if r.Protocol == nil {
		return m, missing("protocol")
	}
	if string(*r.Protocol) != "1" {
		return m, &Error{Field: "protocol", Code: CodeProtocol, Message: "must be 1"}
	}
	m.Protocol = 1

	if r.ID == nil {
		return m, missing("id")
	}
	if !idPattern.MatchString(*r.ID) {
		return m, &Error{Field: "id", Code: CodeID, Message: "must be 1 to 32 of a-z, 0-9 and -, not starting or ending with -"}
	}
	if *r.ID == "homebase" {
		return m, &Error{Field: "id", Code: CodeID, Message: "homebase is reserved"}
	}
	m.ID = *r.ID

	if r.Name == nil {
		return m, missing("name")
	}
	if n := utf8.RuneCountInString(*r.Name); n < 1 || n > 60 || !utf8.ValidString(*r.Name) || hasControl(*r.Name) {
		return m, &Error{Field: "name", Code: CodeName, Message: "must be 1 to 60 characters without control characters"}
	}
	m.Name = *r.Name

	if r.Branch == nil {
		return m, missing("branch")
	}
	if !ValidBranch(*r.Branch) {
		return m, &Error{Field: "branch", Code: CodeBranch, Message: "is not a valid git branch name"}
	}
	m.Branch = *r.Branch

	if r.Start == nil {
		return m, missing("start")
	}
	if r.Start.Unix == nil {
		return m, missing("start.unix")
	}
	if r.Start.Windows == nil {
		return m, missing("start.windows")
	}
	if err := checkCommand("start.unix", *r.Start.Unix); err != nil {
		return m, err
	}
	if err := checkCommand("start.windows", *r.Start.Windows); err != nil {
		return m, err
	}
	m.Start = Start{Unix: *r.Start.Unix, Windows: *r.Start.Windows}

	m.Health = "/"
	if r.Health != nil {
		if !validPath(*r.Health) {
			return m, &Error{Field: "health", Code: CodeHealth, Message: "must be a path starting with /, without //, at most 256 characters"}
		}
		m.Health = *r.Health
	}
	if r.Open != nil {
		if !validPath(*r.Open) {
			return m, &Error{Field: "open", Code: CodeOpen, Message: "must be a path starting with /, without //, at most 256 characters"}
		}
		m.Open = *r.Open
	}

	for _, tool := range Tools {
		spec, ok := r.Requires[tool]
		if !ok {
			continue
		}
		v, ok := parseMinimum(spec)
		if !ok {
			return m, &Error{Field: "requires." + tool, Code: CodeRequires, Message: "must be >=X, >=X.Y or >=X.Y.Z"}
		}
		m.Requires = append(m.Requires, Requirement{Tool: tool, Version: v})
	}
	if len(m.Requires) != len(r.Requires) {
		for _, tool := range slices.Sorted(maps.Keys(r.Requires)) {
			if !isTool(tool) {
				return m, &Error{Field: "requires." + tool, Code: CodeRequires, Message: "is not a known tool (git, go, node, pnpm)"}
			}
		}
	}

	if r.Port != nil {
		p, err := strconv.Atoi(string(*r.Port))
		if err != nil || p < 1024 || p > 65535 || p == HomeBasePort {
			return m, &Error{Field: "port", Code: CodePort, Message: "must be a whole number from 1024 to 65535, not 4300"}
		}
		m.Port = p
	}

	if r.Notifications != nil {
		n, err := checkNotifications(r.Notifications)
		if err != nil {
			return m, err
		}
		m.Notifications = n
	}
	return m, nil
}

// validPath applies the path rules of health and notifications.webhook.
func validPath(p string) bool {
	return strings.HasPrefix(p, "/") && !strings.Contains(p, "//") && len(p) <= 256 && !hasControl(p) &&
		!strings.ContainsAny(p, " #\\")
}

func checkNotifications(r *rawNotifications) (*Notifications, *Error) {
	bad := func(field, msg string) *Error { return &Error{Field: field, Code: CodeNotifications, Message: msg} }
	if r.Accepts == nil {
		return nil, missing("notifications.accepts")
	}
	if n := len(*r.Accepts); n < 1 || n > MaxAccepts {
		return nil, bad("notifications.accepts", "must have 1 to 32 types")
	}
	for i, typ := range *r.Accepts {
		field := fmt.Sprintf("notifications.accepts[%d]", i)
		switch {
		case len(typ) > maxTypeLen || !typePattern.MatchString(typ):
			return nil, bad(field, "must be lower case words joined by . or -, at most 64 characters")
		case slices.Contains((*r.Accepts)[:i], typ):
			return nil, bad(field, "is listed twice")
		}
	}
	if r.Webhook == nil {
		return nil, missing("notifications.webhook")
	}
	if !validPath(*r.Webhook) {
		return nil, bad("notifications.webhook", "must be a path starting with /, without //, at most 256 characters")
	}
	if r.From == nil {
		return nil, missing("notifications.from")
	}
	from := *r.From
	if n := len(from); n < 1 || n > MaxFrom {
		return nil, bad("notifications.from", "must have 1 to 64 app ids, or exactly [\"*\"]")
	}
	for i, id := range from {
		field := fmt.Sprintf("notifications.from[%d]", i)
		switch {
		case id == AnySender && len(from) > 1:
			return nil, bad(field, "* must be the only entry")
		case id != AnySender && !idPattern.MatchString(id):
			return nil, bad(field, "must be an app id or *")
		case slices.Contains(from[:i], id):
			return nil, bad(field, "is listed twice")
		}
	}
	return &Notifications{Accepts: slices.Clone(*r.Accepts), Webhook: *r.Webhook, From: slices.Clone(from)}, nil
}

func missing(field string) *Error {
	return &Error{Field: field, Code: CodeMissing, Message: "is required"}
}

func isTool(name string) bool { return slices.Contains(Tools, name) }

func hasControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

// hasHidden reports control characters (including NUL and newlines) and Unicode format characters
// (category Cf, such as bidi overrides and zero-width spaces), which could make the approval
// dialog show something other than what runs.
func hasHidden(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return true
		}
	}
	return false
}

func checkCommand(field string, cmd []string) *Error {
	if len(cmd) < 1 || len(cmd) > 32 {
		return &Error{Field: field, Code: CodeStart, Message: "must have 1 to 32 items"}
	}
	for i, arg := range cmd {
		if len(arg) < 1 || len(arg) > 512 || !utf8.ValidString(arg) || hasHidden(arg) {
			return &Error{Field: fmt.Sprintf("%s[%d]", field, i), Code: CodeStart, Message: "must be 1 to 512 characters without control or invisible formatting characters"}
		}
	}
	return nil
}

// ValidBranch applies the rules of `git check-ref-format --branch` to name.
func ValidBranch(name string) bool {
	if name == "" || name == "@" || len(name) > 255 || strings.HasPrefix(name, "-") {
		return false
	}
	if strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") || strings.HasSuffix(name, ".") ||
		strings.Contains(name, "..") || strings.Contains(name, "@{") || strings.Contains(name, "//") {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || strings.ContainsRune(" ~^:?*[\\", r) {
			return false
		}
	}
	for _, part := range strings.Split(name, "/") {
		if strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return true
}
