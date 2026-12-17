// Package events is the Server-Sent Events hub behind GET /events. The registry and supervisor
// publish, every connected browser tab receives. Log lines go only to the tabs that asked for that
// app's log with ?logs=. A client that does not keep up is dropped instead of slowing the others
// down.
package events

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// Defaults of Options.
const (
	DefaultHeartbeat    = 25 * time.Second
	DefaultBuffer       = 16
	DefaultWriteTimeout = 10 * time.Second
)

// Event names.
const (
	// Apps carries the app list version after a structural change; tabs refetch the list.
	Apps = "apps"
	// AppStatus carries one app's new state and the list version it makes.
	AppStatus = "app-status"
	// Log carries batched log lines of one app, to the tabs that opened its log.
	Log = "log"
	// Clone carries clone progress.
	Clone = "clone"
	// Notification says the delivery log changed: a message was stored or its status changed.
	Notification = "notification"
	// News carries how many notifications are new (package notices), for the tray's dot.
	News = "news"
)

// MaxTopics is how many log streams one connection may ask for.
const MaxTopics = 16

var topicShape = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,30}[a-z0-9])?$`)

// Snapshot returns the first frame of a topic for a new subscriber, such as the log so far.
type Snapshot func(topic string) (event string, payload any, ok bool)

// Options tune the hub. Zero fields take the defaults.
type Options struct {
	Heartbeat    time.Duration
	Buffer       int
	WriteTimeout time.Duration
	// Replay names the events whose last value a new subscriber receives.
	Replay []string
}

// Hub fans events out to subscribers. The last event of each name is kept and replayed to new
// subscribers, so a tab that connects late still learns the current state.
type Hub struct {
	opts Options

	mu       sync.Mutex
	subs     map[*Subscription]struct{}
	last     map[string][]byte
	closed   bool
	snapshot Snapshot
}

// SetSnapshot sets the function that gives a new subscriber the current state of each topic.
func (h *Hub) SetSnapshot(f Snapshot) {
	h.mu.Lock()
	h.snapshot = f
	h.mu.Unlock()
}

// NewHub creates a hub.
func NewHub(o Options) *Hub {
	if o.Heartbeat <= 0 {
		o.Heartbeat = DefaultHeartbeat
	}
	if o.Buffer <= 0 {
		o.Buffer = DefaultBuffer
	}
	if o.WriteTimeout <= 0 {
		o.WriteTimeout = DefaultWriteTimeout
	}
	return &Hub{opts: o, subs: map[*Subscription]struct{}{}, last: map[string][]byte{}}
}

// Subscription is one connected client. Frames arrive on C until Done is closed.
type Subscription struct {
	C      chan []byte
	done   chan struct{}
	once   sync.Once
	hub    *Hub
	topics []string
	// held collects live frames while Subscribe builds the snapshot outside the hub lock.
	held    [][]byte
	holding bool
}

// Done is closed when the subscription ends: the client left, fell behind, or the hub closed.
func (s *Subscription) Done() <-chan struct{} { return s.done }

// Close unsubscribes.
func (s *Subscription) Close() {
	s.hub.mu.Lock()
	delete(s.hub.subs, s)
	s.hub.mu.Unlock()
	s.once.Do(func() { close(s.done) })
}

func frame(event string, data []byte) []byte {
	out := make([]byte, 0, len(event)+len(data)+16)
	out = append(out, "event: "...)
	out = append(out, event...)
	out = append(out, "\ndata: "...)
	out = append(out, data...)
	return append(out, '\n', '\n')
}

// Publish sends an event with a JSON payload to every subscriber. Subscribers whose buffer is full
// are dropped.
func (h *Hub) Publish(event string, payload any) error {
	return h.publish("", event, payload)
}

// PublishTopic sends an event only to the subscribers of topic.
func (h *Hub) PublishTopic(topic, event string, payload any) error {
	return h.publish(topic, event, payload)
}

func (h *Hub) publish(topic, event string, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	f := frame(event, data)
	h.mu.Lock()
	defer h.mu.Unlock()
	if topic == "" && slices.Contains(h.opts.Replay, event) {
		h.last[event] = f
	}
	for s := range h.subs {
		if topic != "" && !slices.Contains(s.topics, topic) {
			continue
		}
		if s.holding {
			if len(s.held) < cap(s.C) {
				s.held = append(s.held, f)
				continue
			}
		} else {
			select {
			case s.C <- f:
				continue
			default:
			}
		}
		delete(h.subs, s)
		s.once.Do(func() { close(s.done) })
	}
	return nil
}

// HasTopic reports whether any subscriber follows topic, so publishers can skip work nobody reads.
func (h *Hub) HasTopic(topic string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs {
		if slices.Contains(s.topics, topic) {
			return true
		}
	}
	return false
}

// Subscribe registers a client following topics and queues the replayed events and the snapshot
// of each topic for it.
func (h *Hub) Subscribe(topics ...string) *Subscription {
	s := &Subscription{
		C:    make(chan []byte, max(h.opts.Buffer, len(h.last)+len(topics)+1)),
		done: make(chan struct{}), hub: h, topics: topics,
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		s.once.Do(func() { close(s.done) })
		return s
	}
	names := make([]string, 0, len(h.last))
	for n := range h.last {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		s.C <- h.last[n]
	}
	snap := h.snapshot
	s.holding = snap != nil && len(topics) > 0
	h.subs[s] = struct{}{}
	h.mu.Unlock()
	if !s.holding {
		return s
	}
	// The snapshot may take other locks (the supervisor's) and read files, so it runs without
	// h.mu. The subscriber is already registered and holds live frames meanwhile; they follow the
	// snapshot in order, so none is lost. A line published just before the snapshot may arrive
	// twice (once in each); the page treats the snapshot as a reset, never as the only copy.
	var snaps [][]byte
	for _, t := range topics {
		if event, payload, ok := snap(t); ok {
			if data, err := json.Marshal(payload); err == nil {
				snaps = append(snaps, frame(event, data))
			}
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	s.holding = false
	if _, ok := h.subs[s]; !ok {
		return s
	}
	for _, f := range append(snaps, s.held...) {
		select {
		case s.C <- f:
		default:
			delete(h.subs, s)
			s.once.Do(func() { close(s.done) })
			return s
		}
	}
	s.held = nil
	return s
}

// ParseTopics reads the comma-separated ?logs= value. Invalid names are dropped and at most
// MaxTopics are kept.
func ParseTopics(v string) []string {
	var out []string
	for _, t := range strings.Split(v, ",") {
		if topicShape.MatchString(t) && !slices.Contains(out, t) && len(out) < MaxTopics {
			out = append(out, t)
		}
	}
	return out
}

// Clients is the number of connected subscribers.
func (h *Hub) Clients() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs)
}

// Close ends every stream and refuses new ones. It lets the HTTP server shut down, which waits for
// open responses.
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for s := range h.subs {
		delete(h.subs, s)
		s.once.Do(func() { close(s.done) })
	}
}

// ServeHTTP streams events as text/event-stream. A comment line is sent every heartbeat interval to
// keep proxies and the browser from closing an idle stream. Each write gets its own deadline
// through http.ResponseController, because the server has no WriteTimeout.
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rc := http.NewResponseController(w)
	hd := w.Header()
	hd.Set("Content-Type", "text/event-stream")
	hd.Set("Cache-Control", "no-store")
	hd.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	write := func(b []byte) bool {
		if err := rc.SetWriteDeadline(time.Now().Add(h.opts.WriteTimeout)); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return false
		}
		if _, err := w.Write(b); err != nil {
			return false
		}
		err := rc.Flush()
		return err == nil || errors.Is(err, http.ErrNotSupported)
	}

	sub := h.Subscribe(ParseTopics(r.URL.Query().Get("logs"))...)
	defer sub.Close()
	if !write([]byte(": connected\n\n")) {
		return
	}
	tick := time.NewTicker(h.opts.Heartbeat)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-sub.Done():
			return
		case f := <-sub.C:
			if !write(f) {
				return
			}
		case <-tick.C:
			if !write([]byte(": heartbeat\n\n")) {
				return
			}
		}
	}
}
