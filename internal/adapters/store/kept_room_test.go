package store

import (
	"context"
	"fmt"
	"log/slog"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"
)

// newRoomKept is a keeper of byte answers held within room.
func newRoomKept(t *testing.T, room *keptRoom) (*kept[[]byte], *clock, *syncBuf) {
	t.Helper()
	c := &clock{t: time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)}
	buf := &syncBuf{}
	k := newKept[[]byte]("test", keptTestSet, c.now, slog.New(slog.NewTextHandler(buf, nil)))
	k.setRoom(room)
	return k, c, buf
}

// answer reads n bytes.
func answer(n int) func(context.Context) ([]byte, error) {
	return func(context.Context) ([]byte, error) { return make([]byte, n), nil }
}

// ask asks key once and lets one step read it.
func ask(k *kept[[]byte], c *clock, key string, n int) {
	k.lookup(key, answer(n), false)
	k.step(context.Background(), 10*time.Second)
	c.add(time.Second)
}

// TestTheKeepersHoldNoMoreEntriesThanTheRoom: a new question past the
// room's entries drops the keeper's entry asked longest ago, and each
// drop is logged; the room's count follows every entry kept and dropped.
func TestTheKeepersHoldNoMoreEntriesThanTheRoom(t *testing.T) {
	room := &keptRoom{maxEntries: 3, maxBytes: 1 << 30}
	k, c, buf := newRoomKept(t, room)
	for i := range 5 {
		ask(k, c, fmt.Sprint("k", i), 100)
	}
	if n, _ := room.held(); n != 3 || len(k.entries) != 3 {
		t.Fatalf("held %d entries, the keeper %d, want 3", n, len(k.entries))
	}
	for _, gone := range []string{"k0", "k1"} {
		if k.entries[gone] != nil || !strings.Contains(buf.String(), "key="+gone) {
			t.Errorf("%s not dropped for room, logged: %s", gone, buf.String())
		}
	}
	// Asked again, k2 is the newest, so k3 goes next.
	k.lookup("k2", answer(100), false)
	c.add(time.Second)
	ask(k, c, "k5", 100)
	if k.entries["k3"] != nil || k.entries["k2"] == nil {
		t.Error("the entry asked longest ago was not the one dropped")
	}
	// Idle entries give their room back.
	c.add(2 * time.Hour)
	k.step(context.Background(), 10*time.Second)
	if n, b := room.held(); n != 0 || b != 0 {
		t.Errorf("after the idle drop the room holds %d entries, %d bytes", n, b)
	}
}

// TestAQuestionWithNoEntryToDropIsNotKept: when the room is full and the
// keeper asked holds no entry it may drop (none, or every one in flight),
// the question is not kept, and that is logged.
func TestAQuestionWithNoEntryToDropIsNotKept(t *testing.T) {
	room := &keptRoom{maxEntries: 1, maxBytes: 1 << 30}
	other, oc, _ := newRoomKept(t, room)
	ask(other, oc, "theirs", 10)
	k, _, buf := newRoomKept(t, room)
	if _, _, ok := k.lookup("mine", answer(10), false); ok || k.entries["mine"] != nil {
		t.Fatal("a question was kept past a full room")
	}
	if !strings.Contains(buf.String(), "kept: no room") {
		t.Errorf("not logged: %s", buf.String())
	}
	// An entry in flight is not dropped for room either.
	other.entries["theirs"].flight = make(chan struct{})
	if other.lookup("next", answer(10), false); other.entries["next"] != nil || other.entries["theirs"] == nil {
		t.Error("an entry in flight was dropped for room")
	}
}

// TestAnAnswerPastTheRoomsBytesDropsTheOldestOrIsNotKept: an answer that
// takes the room past its bytes drops the keeper's other entries asked
// longest ago until it fits; one larger than the room is not kept, and
// that is logged. A stale answer gives its bytes back.
func TestAnAnswerPastTheRoomsBytesDropsTheOldestOrIsNotKept(t *testing.T) {
	room := &keptRoom{maxEntries: 100, maxBytes: 3000}
	k, c, buf := newRoomKept(t, room)
	ask(k, c, "a", 1000)
	ask(k, c, "b", 1000)
	ask(k, c, "c", 1500)
	if k.entries["a"] != nil || k.entries["b"] == nil || k.entries["c"] == nil {
		t.Fatalf("kept %v, want b and c", keys(k))
	}
	if _, b := room.held(); b > 3000 {
		t.Errorf("the room holds %d bytes past 3000", b)
	}
	ask(k, c, "huge", 4000)
	if k.entries["huge"] != nil || !strings.Contains(buf.String(), "kept: answer too large for the room") {
		t.Errorf("an answer larger than the room was kept: %v; %s", keys(k), buf.String())
	}
	if n, b := room.held(); n != 0 || b != 0 {
		t.Errorf("the room holds %d entries, %d bytes after every entry was dropped", n, b)
	}
	// Stale: its bytes go back, its entry stays to be read again.
	ask(k, c, "s", 500)
	k.entries["s"].read = func(context.Context) ([]byte, error) { return nil, context.DeadlineExceeded }
	c.add(6 * time.Minute)
	k.step(context.Background(), 10*time.Second)
	if n, b := room.held(); n != 1 || b != 0 {
		t.Errorf("a stale entry holds %d entries, %d bytes, want 1 and 0", n, b)
	}
}

// TestAReadEndedWhileItsEntryWasDroppedKeepsNothing: a read that finishes
// after its entry was dropped neither answers nor takes room.
func TestAReadEndedWhileItsEntryWasDroppedKeepsNothing(t *testing.T) {
	room := &keptRoom{maxEntries: 10, maxBytes: 1 << 20}
	k, _, _ := newRoomKept(t, room)
	k.lookup("x", answer(10), false)
	e := k.entries["x"]
	k.mu.Lock()
	k.dropLocked("x", e)
	k.mu.Unlock()
	_, _, _ = k.finish(e, make(chan struct{}), time.Now(), func() ([]byte, error) { return make([]byte, 10), nil })
	if e.has || e.room != nil {
		t.Error("a dropped entry kept its read")
	}
	if n, b := room.held(); n != 0 || b != 0 {
		t.Errorf("the room holds %d entries, %d bytes", n, b)
	}
}

// TestWithKeptRoomBoundsEveryKeeper: every keeper of a store shares one
// room; a no-op without WithKeeper.
func TestWithKeptRoomBoundsEveryKeeper(t *testing.T) {
	if s := (&Store{}).WithKeptRoom(1, 1); s.landKept != nil {
		t.Fatal("a room made keepers")
	}
	s := (&Store{nowFn: time.Now}).WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2)
	s.WithKeptRoom(7, 9) // without the motorway keeper
	room := s.nowKept.set.room
	if room == nil || room.maxEntries != 7 || room.maxBytes != 9 {
		t.Fatalf("room %+v", room)
	}
	s.WithMotorwayKeeper(5*time.Minute, 10*time.Minute).WithKeptRoom(8, 10)
	room = s.motorwayKept.set.room
	for name, r := range map[string]*keptRoom{
		"land": s.landKept.kept.set.room, "national": s.nationalKept.set.room, "affected": s.affectedKept.set.room,
		"exits": s.exitsKept.set.room, "motorways": s.motorwaysKept.set.room, "lamps": s.lampsKept.set.room,
		"alerts": s.alertsKept.set.room, "provenance": s.provKept.set.room, "now": s.nowKept.set.room,
	} {
		if r != room || r.maxEntries != 8 {
			t.Errorf("%s does not share the room", name)
		}
	}
}

var unsafeSizeofSized = unsafe.Sizeof(sized{})

type sized struct {
	name  string
	tags  []string
	byKey map[string]*sized
	next  *sized
	any   any
	cells [2]string
}

// TestKeptSizeCountsWhatAnAnswerReaches: its own size, strings, slices,
// maps and pointed-to values, unexported fields too, each once.
func TestKeptSizeCountsWhatAnAnswerReaches(t *testing.T) {
	if keptSize(nil) != 0 {
		t.Error("nil has a size")
	}
	if got := keptSize("abcd"); got != 16+4 {
		t.Errorf("a string: %d", got)
	}
	if got := keptSize(7); got != 8 {
		t.Errorf("an int: %d", got)
	}
	leaf := &sized{name: "xy"}
	v := sized{name: "abc", tags: make([]string, 1, 2), byKey: map[string]*sized{"k": leaf}, next: leaf, any: "z", cells: [2]string{"pq", ""}}
	v.tags[0] = "t"
	self := &sized{}
	self.next = self
	own := int64(unsafeSizeofSized)
	want := own + 3 + // name
		2*16 + 1 + // tags: two string headers, "t"
		(16 + 8 + mapEntryOverhead) + 1 + own + 2 + // byKey: one entry, "k", leaf (its struct, "xy")
		0 + // next: leaf, counted once
		16 + 1 + // any: a string header, "z"
		2 // cells
	if got := keptSize(v); got != want {
		t.Errorf("a struct: %d, want %d", got, want)
	}
	var nilAny sized
	nilAny.tags, nilAny.byKey = nil, nil
	if got := keptSize(nilAny); got != own {
		t.Errorf("an empty struct: %d, want %d", got, own)
	}
	if got := keptSize(self); got != 8+own {
		t.Errorf("a cycle: %d, want %d", got, 8+own)
	}
	shared := []string{"ab"}
	if got := keptSize([][]string{shared, shared}); got != 24+2*24+16+2 {
		t.Errorf("a shared slice: %d", got)
	}
	var np *sized
	if got := keptSize(np); got != 8 {
		t.Errorf("a nil pointer: %d", got)
	}
	m := map[string]int{"a": 1}
	if got := keptSize([]map[string]int{m, m}); got != 24+2*8+16+8+mapEntryOverhead+1 {
		t.Errorf("a shared map: %d", got)
	}
}

// TestTheKeepersMemoryStaysWithinTheRoom: asked far more questions than the
// room holds, each answered with 1 MiB, the keepers' memory stays near the
// room's bytes (8 MiB), not near every answer read (64 MiB).
func TestTheKeepersMemoryStaysWithinTheRoom(t *testing.T) {
	const mib = 1 << 20
	room := &keptRoom{maxEntries: 1000, maxBytes: 8 * mib}
	k, c, _ := newRoomKept(t, room)
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	for i := range 64 {
		ask(k, c, fmt.Sprint("q", i), mib)
	}
	runtime.GC()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	if _, b := room.held(); b > 8*mib {
		t.Errorf("the room counts %d bytes past its 8 MiB", b)
	}
	if grew := int64(after.HeapAlloc) - int64(before.HeapAlloc); grew > 12*mib {
		t.Errorf("the heap grew %d MiB for a room of 8 MiB", grew/mib)
	}
	runtime.KeepAlive(k)
}

func keys(k *kept[[]byte]) []string {
	var out []string
	for key := range k.entries {
		out = append(out, key)
	}
	return out
}
