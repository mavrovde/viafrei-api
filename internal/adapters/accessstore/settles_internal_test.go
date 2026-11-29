package accessstore

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// fakeConn is a listener connection driven by the test.
type fakeConn struct {
	mu        sync.Mutex
	execs     []string
	failOn    string // an Exec whose SQL starts with it fails
	notes     chan *pgconn.Notification
	waitErr   chan error
	closed    bool
	listening chan string
}

func newFakeConn() *fakeConn {
	return &fakeConn{notes: make(chan *pgconn.Notification, 4), waitErr: make(chan error, 1), listening: make(chan string, 16)}
}

func (c *fakeConn) Exec(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.execs = append(c.execs, sql)
	if c.failOn != "" && strings.HasPrefix(sql, c.failOn) {
		return pgconn.CommandTag{}, errors.New("exec failed")
	}
	c.listening <- sql
	return pgconn.CommandTag{}, nil
}

func (c *fakeConn) WaitForNotification(ctx context.Context) (*pgconn.Notification, error) {
	select {
	case n := <-c.notes:
		return n, nil
	case err := <-c.waitErr:
		return nil, err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *fakeConn) Close(context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	return nil
}

// connector hands out the given connections in turn, failing first when
// failFirst is set.
type connector struct {
	mu        sync.Mutex
	conns     []*fakeConn
	failFirst bool
	calls     int
}

func (k *connector) connect(context.Context) (listenConn, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.calls++
	if k.failFirst && k.calls == 1 {
		return nil, errors.New("no connection")
	}
	c := k.conns[0]
	if len(k.conns) > 1 {
		k.conns = k.conns[1:]
	}
	return c, nil
}

func poked(t *testing.T, p chan struct{}, what string) {
	t.Helper()
	select {
	case <-p:
	case <-time.After(hangGuard):
		t.Fatalf("not poked: %s", what)
	}
}

func execd(t *testing.T, c *fakeConn, want string) {
	t.Helper()
	select {
	case got := <-c.listening:
		if got != want {
			t.Fatalf("exec %q, want %q", got, want)
		}
	case <-time.After(hangGuard):
		t.Fatalf("no exec, want %q", want)
	}
}

// hangGuard only tells a listener that never acts from a slow one: every
// wait of these tests is on an event the listener sends (the injected pause
// is a millisecond), so a pass takes no wall-clock time and the guard is
// never part of it. Two seconds failed on a stalled CI runner under -race
// -shuffle (#160); a hang still fails, after this.
const hangGuard = 30 * time.Second

const listenSQL = `listen "live_refresh_settled"`

func TestSettlesListensPokesAndForgets(t *testing.T) {
	c := newFakeConn()
	k := &connector{conns: []*fakeConn{c}, failFirst: true}
	h := newSettles(k.connect, time.Millisecond)
	// Both asks are registered before the listener runs: the listen pokes
	// the asks it finds, and an ask that comes later reads after it is
	// registered, so it needs no such poke.
	var loop func()
	h.start = func(l func()) { loop = l }
	defer h.close()

	p := h.add("7")
	q := h.add("8")
	go loop()
	execd(t, c, listenSQL)
	poked(t, p, "listening")
	poked(t, q, "listening")
	c.notes <- &pgconn.Notification{Channel: "elsewhere", Payload: "7"}
	c.notes <- &pgconn.Notification{Channel: "live_refresh_settled", Payload: "8"}
	poked(t, q, "the settle of 8")
	c.notes <- &pgconn.Notification{Channel: "live_refresh_settled", Payload: "7"}
	poked(t, p, "the settle of 7")
	h.remove("7", p)
	h.remove("8", q)
	h.mu.Lock()
	left := len(h.waiters)
	h.mu.Unlock()
	if left != 0 || k.calls != 2 {
		t.Fatalf("%d ids left, %d connects, want none and a failed one and an open one", left, k.calls)
	}
}

func TestSettlesOpensALostConnectionAgain(t *testing.T) {
	for _, fail := range []string{"listen", ""} {
		t.Run(fail, func(t *testing.T) {
			c1, c2 := newFakeConn(), newFakeConn()
			c1.failOn = fail
			k := &connector{conns: []*fakeConn{c1, c2}}
			h := newSettles(k.connect, time.Millisecond)
			defer h.close()

			p := h.add("7")
			if fail == "" {
				execd(t, c1, listenSQL)
				poked(t, p, "listening on c1")
				c1.waitErr <- errors.New("connection lost")
			}
			execd(t, c2, listenSQL)
			poked(t, p, "listening on c2")
			c1.mu.Lock()
			closed := c1.closed
			c1.mu.Unlock()
			if !closed {
				t.Fatal("the lost connection was not closed")
			}
		})
	}
}

// The ask that starts the listener is registered before the listener runs:
// its first connection already finds the ask, so the poke the listen sends
// every ask reaches it however the goroutines are scheduled. The start is
// held until the loop has connected, the order a loaded host can give.
func TestTheFirstAskIsRegisteredBeforeTheListenerStarts(t *testing.T) {
	var h *settles
	seen := make(chan int, 1)
	h = newSettles(func(context.Context) (listenConn, error) {
		h.mu.Lock()
		n := len(h.waiters)
		h.mu.Unlock()
		select {
		case seen <- n:
		default:
		}
		return nil, errors.New("no connection")
	}, time.Hour)
	connected := make(chan int, 1)
	h.start = func(loop func()) {
		go loop()
		n := <-seen
		connected <- n
	}
	defer h.close()
	h.add("7")
	select {
	case n := <-connected:
		if n != 1 {
			t.Fatalf("the listener's first connection found %d asks, want the one that started it", n)
		}
	case <-time.After(hangGuard):
		t.Fatal("the listener never connected")
	}
}

func TestSettlesCloseWithoutAWait(t *testing.T) {
	h := newSettles((&connector{}).connect, time.Millisecond)
	h.close()
	h.remove("1", make(chan struct{}))
	// A second close of a listener that never started returns too (a
	// store closed twice hung on it).
	h.close()
}

// TestAnswerReserveIsTheConfiguredReserve: the store hands back the
// reserve it was built with.
func TestAnswerReserveIsTheConfiguredReserve(t *testing.T) {
	if got := (&Store{reserve: 3 * time.Second}).AnswerReserve(); got != 3*time.Second {
		t.Fatalf("AnswerReserve = %v, want 3s", got)
	}
}

// TestCapWait: a wait stops the reserve short of the ask's deadline, and
// an ask with no deadline waits as long as it was given.
func TestCapWait(t *testing.T) {
	const second, reserve = time.Second, time.Second / 4
	if got := capWait(context.Background(), second, reserve); got != second {
		t.Errorf("no deadline: %v", got)
	}
	ctx, cancel := context.WithTimeout(context.Background(), second)
	defer cancel()
	if got := capWait(ctx, 5*second, reserve); got > second-reserve || got <= 0 {
		t.Errorf("a 1 s deadline: %v", got)
	}
	if got := capWait(ctx, second/100, reserve); got != second/100 {
		t.Errorf("a wait inside the deadline: %v", got)
	}
}
