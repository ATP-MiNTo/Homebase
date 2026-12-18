package hub

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/events"
	"github.com/ATP-MiNTo/HomeBase/server/internal/hubrules"
	"github.com/ATP-MiNTo/HomeBase/server/internal/store"
)

// ErrInboxFull is returned when a receiver already has hubrules.MaxQueuedPerReceiver messages that
// were not delivered.
var ErrInboxFull = errors.New("the receiver has too many undelivered messages")

// Delivery statuses in the answer to a send.
const (
	StatusDelivering = "delivering"
	StatusQueued     = "queued"
	StatusInboxFull  = "inbox_full"
)

// Store is what the hub keeps in SQLite.
type Store interface {
	InsertNotifications(ctx context.Context, batch []store.NewNotification, maxQueued int) ([]string, error)
	QueuedFor(ctx context.Context, to string, limit int) ([]store.Notification, error)
	MarkDelivered(ctx context.Context, to string, ids []string, at time.Time, pushed bool) ([]string, error)
	RecordAttempt(ctx context.Context, id, lastError string) error
}

// Apps is what the hub knows about apps, from memory (package supervisor).
type Apps interface {
	Receivers() []hubrules.Peer
	Receiver(id string) (hubrules.Peer, bool)
	// Opener returns the port and open path of app id; ok only when it is approved, ready and
	// running and declared an open path.
	Opener(id string) (port int, open string, ok bool)
}

// Updater is the supervisor's side of POST /hub/v1/self/update. It is called in process. The hub
// never starts or stops a process; it only maps the errors in problemOf (package supervisor).
type Updater interface {
	RequestSelfUpdate(id, version string) error
}

// Publisher sends SSE events.
type Publisher interface {
	Publish(event string, payload any) error
}

// Notices is told about each stored batch, in process (package notices); it may be nil.
type Notices interface {
	Added(at time.Time, n int)
}

// Config holds what the service needs.
type Config struct {
	Store Store
	Apps  Apps
	// Updater takes the update requests of apps; nil refuses them as not a desktop run.
	Updater   Updater
	Tokens    *Tokens
	Publisher Publisher
	// Notices counts the new notifications for the tray; nil when nothing counts them.
	Notices Notices
	Log     *slog.Logger
	Clock   func() time.Time
	// Rand makes message ids; crypto/rand when nil.
	Rand io.Reader
	// Sleep waits between the tries of a delivery and returns false when ctx ended first; nil waits
	// for real.
	Sleep func(ctx context.Context, d time.Duration) bool
	// Timeout is the limit of one webhook call; 5 seconds when zero.
	Timeout time.Duration
}

// Service stores messages and delivers them to the apps that are running.
type Service struct {
	cfg    Config
	client *http.Client
	ctx    context.Context //nolint:containedctx // the lifetime of every worker
	cancel context.CancelFunc
	wg     sync.WaitGroup
	obs    *eventQueue

	mu      sync.Mutex
	workers map[string]*worker // by receiver id
	closed  bool
}

// New starts the service. Close stops it.
func New(cfg Config) *Service {
	if cfg.Rand == nil {
		cfg.Rand = rand.Reader
	}
	if cfg.Sleep == nil {
		cfg.Sleep = sleep
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = 5 * time.Second
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{
		cfg: cfg, ctx: ctx, cancel: cancel, obs: newEventQueue(), workers: map[string]*worker{},
		// Like the health check: no proxy, no redirects, and only ever the address of a running app.
		client: &http.Client{
			Timeout: cfg.Timeout,
			Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true,
				DialContext: (&net.Dialer{Timeout: cfg.Timeout}).DialContext},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	s.wg.Go(s.observe)
	return s
}

// Close stops every worker and waits for them. Messages not delivered stay queued.
func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.cancel()
	s.wg.Wait()
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// Delivery is the outcome of a send for one receiver.
type Delivery struct {
	To, ID, Status string
}

// Accepted is the answer to a send.
type Accepted struct {
	// ID is the id of the first stored delivery.
	ID         string
	CreatedAt  time.Time
	Deliveries []Delivery
}

// Send validates a message from sender, stores one copy for each receiver in one transaction
// and hands the copies of running receivers to their workers. The errors are those of package
// hubrules, a *hubrules.FieldError and ErrInboxFull.
func (s *Service) Send(ctx context.Context, sender string, msg hubrules.Message) (Accepted, error) {
	if err := hubrules.Validate(msg); err != nil {
		return Accepted{}, err
	}
	targets, err := hubrules.Resolve(s.cfg.Apps.Receivers(), sender, msg.To, msg.Type)
	if err != nil {
		return Accepted{}, err
	}
	now := s.cfg.Clock()
	batch := make([]store.NewNotification, len(targets))
	for i, p := range targets {
		id, err := s.newID()
		if err != nil {
			return Accepted{}, err
		}
		env := hubrules.NewEnvelope(msg, id, sender, p.ID, now)
		body, err := json.Marshal(env)
		if err != nil {
			return Accepted{}, fmt.Errorf("encode message: %w", err)
		}
		batch[i] = store.NewNotification{ID: id, From: sender, To: p.ID, Type: msg.Type, Priority: env.Priority, Envelope: body}
	}
	full, err := s.cfg.Store.InsertNotifications(ctx, batch, hubrules.MaxQueuedPerReceiver)
	if err != nil {
		return Accepted{}, err
	}
	if len(full) == len(targets) {
		return Accepted{}, ErrInboxFull
	}
	out := Accepted{CreatedAt: now, Deliveries: make([]Delivery, len(targets))}
	for i, p := range targets {
		d := Delivery{To: p.ID, ID: batch[i].ID, Status: StatusQueued}
		switch {
		case slices.Contains(full, p.ID):
			d.ID, d.Status = "", StatusInboxFull
		case p.Running() && s.push(p.ID, item{id: batch[i].ID, body: batch[i].Envelope}):
			d.Status = StatusDelivering
		}
		out.Deliveries[i] = d
		if out.ID == "" {
			out.ID = d.ID
		}
	}
	stored := len(targets) - len(full)
	if stored > 0 && s.cfg.Notices != nil {
		s.cfg.Notices.Added(now, stored)
	}
	s.changed(stored)
	return out, nil
}

func (s *Service) newID() (string, error) {
	var b [16]byte
	if _, err := io.ReadFull(s.cfg.Rand, b[:]); err != nil {
		return "", fmt.Errorf("make message id: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// Receivers lists the apps sender may notify, sorted by id, those that accept typ when it is not
// empty.
func (s *Service) Receivers(sender, typ string) []hubrules.Peer {
	var out []hubrules.Peer
	for _, p := range s.cfg.Apps.Receivers() {
		if hubrules.Visible(p, sender) && (typ == "" || p.AcceptsType(typ)) {
			out = append(out, p)
		}
	}
	slices.SortFunc(out, func(a, b hubrules.Peer) int {
		switch {
		case a.ID < b.ID:
			return -1
		case a.ID > b.ID:
			return 1
		}
		return 0
	})
	return out
}

// Inbox returns the oldest messages addressed to app that were not delivered.
func (s *Service) Inbox(ctx context.Context, app string, limit int) ([]store.Notification, error) {
	return s.cfg.Store.QueuedFor(ctx, app, limit)
}

// Ack marks app's messages in ids as delivered and returns the ones it changed.
func (s *Service) Ack(ctx context.Context, app string, ids []string) ([]string, error) {
	done, err := s.cfg.Store.MarkDelivered(ctx, app, ids, s.cfg.Clock(), false)
	if err != nil {
		return nil, err
	}
	s.changed(len(done))
	return done, nil
}

// changed tells the open pages that the delivery log changed.
func (s *Service) changed(n int) {
	if n == 0 || s.cfg.Publisher == nil {
		return
	}
	if err := s.cfg.Publisher.Publish(events.Notification, map[string]int{"count": n}); err != nil {
		s.cfg.Log.Error("publish", "err", err)
	}
}

// AppRunning implements supervisor.Observer: the app's queued messages go out in the order they
// were sent. It only queues the event, so the supervisor never waits for the database.
func (s *Service) AppRunning(id string) { s.obs.add(observed{id: id, running: true}) }

// AppStopped implements supervisor.Observer: the app's worker stops. Messages not delivered stay
// queued.
func (s *Service) AppStopped(id string) { s.obs.add(observed{id: id}) }

type observed struct {
	id      string
	running bool
}

// eventQueue is an unbounded queue, so adding never blocks and events keep their order.
type eventQueue struct {
	mu    sync.Mutex
	items []observed
	wake  chan struct{}
}

func newEventQueue() *eventQueue { return &eventQueue{wake: make(chan struct{}, 1)} }

func (q *eventQueue) add(e observed) {
	q.mu.Lock()
	q.items = append(q.items, e)
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *eventQueue) take() []observed {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := q.items
	q.items = nil
	return out
}

func (s *Service) observe() {
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.obs.wake:
		}
		for _, e := range s.obs.take() {
			if s.ctx.Err() != nil {
				return
			}
			if e.running {
				s.flush(e.id)
			} else {
				s.stopWorker(e.id)
			}
		}
	}
}

// flush pushes the queued messages of a receiver that became ready, loaded in one query.
func (s *Service) flush(id string) {
	rows, err := s.cfg.Store.QueuedFor(s.ctx, id, hubrules.MaxQueuedPerReceiver)
	if err != nil {
		if s.ctx.Err() == nil {
			s.cfg.Log.Error("load queued messages", "app", id, "err", err)
		}
		return
	}
	for _, n := range rows {
		if !s.push(id, item{id: n.ID, body: n.Envelope}) {
			return
		}
	}
}
