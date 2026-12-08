package hub

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/ATP-MiNTo/HomeBase/server/internal/hubrules"
)

const (
	// workerQueue is how many messages wait for one receiver; the rest stays queued in the
	// database for its inbox.
	workerQueue = hubrules.MaxQueuedPerReceiver
	// workerBatch is how many messages one pass takes from the queue before it writes their
	// status.
	workerBatch = 32
	// errorLimit is the longest last_error.
	errorLimit = 120
)

// item is a message on its way to a webhook: the stored envelope, sent as it is.
type item struct {
	id   string
	body []byte
}

var errNotRunning = errors.New("the receiver is not running")

type statusError int

func (e statusError) Error() string { return "HTTP " + strconv.Itoa(int(e)) }

// worker delivers the messages of one receiver in order, one at a time.
type worker struct {
	s      *Service
	id     string
	ctx    context.Context //nolint:containedctx // ends with the worker
	cancel context.CancelFunc
	done   chan struct{}
	queue  chan item

	mu      sync.Mutex
	pending map[string]struct{} // ids queued or being delivered
}

// push hands a message to the receiver's worker, which it starts when needed. It reports false
// when the message was not taken (the queue is full or the hub is closing); it then stays
// queued for the inbox. A message already on its way is taken once.
func (s *Service) push(to string, it item) bool {
	w := s.worker(to)
	if w == nil {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, dup := w.pending[it.id]; dup {
		return true
	}
	select {
	case w.queue <- it:
		w.pending[it.id] = struct{}{}
		return true
	default:
		return false
	}
}

func (s *Service) worker(id string) *worker {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	if w, ok := s.workers[id]; ok {
		return w
	}
	ctx, cancel := context.WithCancel(s.ctx)
	w := &worker{s: s, id: id, ctx: ctx, cancel: cancel, done: make(chan struct{}),
		queue: make(chan item, workerQueue), pending: map[string]struct{}{}}
	s.workers[id] = w
	s.wg.Go(w.run)
	return w
}

// stopWorker ends the worker of a receiver that stopped and waits for it.
func (s *Service) stopWorker(id string) {
	s.mu.Lock()
	w := s.workers[id]
	delete(s.workers, id)
	s.mu.Unlock()
	if w != nil {
		w.cancel()
		<-w.done
	}
}

func (w *worker) run() {
	defer close(w.done)
	for {
		select {
		case <-w.ctx.Done():
			return
		case it := <-w.queue:
			w.process(w.take(it))
		}
	}
}

// take adds the messages that wait behind first, up to workerBatch.
func (w *worker) take(first item) []item {
	batch := []item{first}
	for len(batch) < workerBatch {
		select {
		case it := <-w.queue:
			batch = append(batch, it)
		default:
			return batch
		}
	}
	return batch
}

// process delivers the batch in order and records the delivered ones in one statement. When a
// message fails all its tries, the receiver is not answering: it and the messages behind it stay
// queued in the database instead of each spending its own tries. They go out when the receiver
// starts again, or it reads them from its inbox.
func (w *worker) process(batch []item) {
	var delivered []string
	defer func() { w.markDelivered(delivered) }()
	t := w.resolve()
	for i, it := range batch {
		ok := w.deliver(it, &t, func() {
			w.markDelivered(delivered)
			delivered = nil
		})
		w.forget(it.id)
		if ok {
			delivered = append(delivered, it.id)
			continue
		}
		for _, rest := range batch[i+1:] {
			w.forget(rest.id)
		}
		w.discardQueue()
		return
	}
}

// target is where and how to call a receiver: resolved once per pass, and again before a retry.
type target struct {
	url, token string
	ok         bool
}

// resolve looks up the receiver's address and token. The address is the loopback port HomeBase
// knows the app listens on and the path from its approved homebase.json; nothing of it comes
// from a request.
func (w *worker) resolve() target {
	p, ok := w.s.cfg.Apps.Receiver(w.id)
	token := w.s.cfg.Tokens.secret(w.id)
	if !ok || !p.Running() || token == "" {
		return target{}
	}
	return target{url: "http://127.0.0.1:" + strconv.Itoa(p.Port) + p.Webhook, token: token, ok: true}
}

// deliver tries one message up to the length of the retry schedule plus one. Before it waits
// to try again, it calls flush so messages delivered so far are not shown as queued meanwhile,
// and it resolves the receiver again: it may have restarted on another port or lost its token.
func (w *worker) deliver(it item, t *target, flush func()) bool {
	for attempt := 1; ; attempt++ {
		err := w.post(*t, it)
		if err == nil {
			return true
		}
		if errors.Is(err, errNotRunning) || w.ctx.Err() != nil {
			return false
		}
		flush()
		w.recordAttempt(it.id, errorText(err))
		delay, more := hubrules.RetryDelay(attempt)
		if !more || !w.s.cfg.Sleep(w.ctx, delay) {
			return false
		}
		*t = w.resolve()
	}
}

func (w *worker) forget(id string) {
	w.mu.Lock()
	delete(w.pending, id)
	w.mu.Unlock()
}

func (w *worker) discardQueue() {
	for {
		select {
		case it := <-w.queue:
			w.forget(it.id)
		default:
			return
		}
	}
}

// post calls the receiver's webhook at the resolved target.
func (w *worker) post(t target, it item) error {
	if !t.ok {
		return errNotRunning
	}
	req, err := http.NewRequestWithContext(w.ctx, http.MethodPost, t.url, bytes.NewReader(it.body))
	if err != nil {
		return err
	}
	ts := strconv.FormatInt(w.s.cfg.Clock().Unix(), 10)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-HomeBase-Message-Id", it.id)
	req.Header.Set("X-HomeBase-Timestamp", ts)
	req.Header.Set("X-HomeBase-Signature", hubrules.Signature(t.token, ts, it.body))
	resp, err := w.s.client.Do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	_ = resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return statusError(resp.StatusCode)
	}
	return nil
}

// errorText is the short reason kept with a failed try: never a response body, never an address.
func errorText(err error) string {
	var status statusError
	switch {
	case errors.As(err, &status):
		return status.Error()
	case errors.Is(err, context.DeadlineExceeded):
		return "timed out"
	}
	var timeout interface{ Timeout() bool }
	if errors.As(err, &timeout) && timeout.Timeout() {
		return "timed out"
	}
	return "could not connect"
}

// dbContext is for status writes: they must finish even when the worker was cancelled, which
// happens before the database closes.
func (w *worker) dbContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(w.ctx), 5*time.Second)
}

func (w *worker) markDelivered(ids []string) {
	if len(ids) == 0 {
		return
	}
	ctx, cancel := w.dbContext()
	defer cancel()
	done, err := w.s.cfg.Store.MarkDelivered(ctx, w.id, ids, w.s.cfg.Clock(), true)
	if err != nil {
		w.s.cfg.Log.Error("record delivered messages", "app", w.id, "err", err)
		return
	}
	w.s.changed(len(done))
}

func (w *worker) recordAttempt(id, reason string) {
	ctx, cancel := w.dbContext()
	defer cancel()
	if err := w.s.cfg.Store.RecordAttempt(ctx, id, truncate(reason, errorLimit)); err != nil {
		w.s.cfg.Log.Error("record failed delivery", "app", w.id, "err", err)
		return
	}
	w.s.changed(1)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
