package store

import (
	"context"
	"fmt"
	"log/slog"
	"reflect"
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
	k.setRoom(room.share())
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
	room := newKeptRoom(3, 1<<30, 0, 1)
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
	room := newKeptRoom(1, 1<<30, 0, 1)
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
// longest ago until it fits; one larger than the room is not kept, drops no
// other, is logged, and is not read again before refreshAt. A stale answer
// gives its bytes back.
func TestAnAnswerPastTheRoomsBytesDropsTheOldestOrIsNotKept(t *testing.T) {
	room := newKeptRoom(100, 3000, 0, 1)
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
	if e := k.entries["huge"]; e == nil || e.has || e.size != 0 || !strings.Contains(buf.String(), "level=ERROR msg=\"kept: answer too large for the room\"") {
		t.Errorf("an answer larger than the room was kept: %v; %s", keys(k), buf.String())
	}
	if n, _ := room.held(); n != 3 || k.entries["b"] == nil || k.entries["c"] == nil {
		t.Errorf("an answer larger than the room dropped others: %v", keys(k))
	}
	reads := 0
	k.entries["huge"].read = func(context.Context) ([]byte, error) { reads++; return make([]byte, 10), nil }
	c.add(keptTestSet.refreshAt - 2*time.Second)
	if k.step(context.Background(), 10*time.Second); reads != 0 {
		t.Error("an answer that did not fit was read again before its time")
	}
	c.add(time.Second)
	if k.step(context.Background(), 10*time.Second); reads != 1 || !k.entries["huge"].has {
		t.Errorf("an answer that did not fit was read %d times at its time", reads)
	}
	// One that would fit alone, and not beside another keeper's.
	other, oc, _ := newRoomKept(t, newKeptRoom(10, 3000, 0, 1))
	theirs, tc, _ := newRoomKept(t, other.set.room.room)
	ask(theirs, tc, "theirs", 2000)
	ask(other, oc, "mine", 500)
	mine := other.entries["mine"]
	mine.read, mine.due = answer(2000), true
	other.step(context.Background(), 10*time.Second)
	if want := keptSize(make([]byte, 500)); len(mine.value) != 500 || mine.size != want || mine.due {
		t.Errorf("the last answer did not go on: %d bytes counted as %d", len(mine.value), mine.size)
	}
	if _, b := other.set.room.held(); b != mine.size {
		t.Errorf("the share counts %d bytes for %d", b, mine.size)
	}
	// It leaves the keeper's other answers where they are, though alone it would
	// fit into the room: the other keeper holds the rest of it.
	ask(other, oc, "beside", 100)
	mine.read, mine.due, mine.wait = answer(2000), true, time.Time{}
	if other.step(context.Background(), 10*time.Second); other.entries["beside"] == nil || len(mine.value) != 500 {
		t.Errorf("an answer that could not fit dropped another: %v", keys(other))
	}
	// Exactly what the other keeper leaves is held, in the place of its own.
	size := other.set.room.most()
	mine.read, mine.due, mine.wait = answer(int(size-keptSize([]byte{}))), true, time.Time{}
	if other.step(context.Background(), 10*time.Second); mine.size != size || other.entries["beside"] != nil {
		t.Errorf("an answer of %d bytes was not held: %d, %v", size, mine.size, keys(other))
	}
	// One of its own that is being read is not dropped: beside it the next does
	// not fit, and the bytes counted are what they were.
	busy, bc, _ := newRoomKept(t, newKeptRoom(10, 3000, 0, 1))
	ask(busy, bc, "read", 1000)
	ask(busy, bc, "next", 500)
	busy.entries["read"].flight = make(chan struct{})
	_, before := busy.set.room.held()
	next := busy.entries["next"]
	next.read, next.due = answer(2500), true
	busy.step(context.Background(), 10*time.Second)
	if _, b := busy.set.room.held(); b != before || len(next.value) != 500 || busy.entries["read"] == nil {
		t.Errorf("beside one being read: %d bytes counted, before %d, %v", b, before, keys(busy))
	}
	// Older than staleFor it ends, and is still not read before its time.
	mine.at, mine.wait = oc.now().Add(-keptTestSet.staleFor), oc.now().Add(time.Second)
	if other.step(context.Background(), 10*time.Second); mine.has || mine.size != 0 || mine.flight != nil {
		t.Error("a stale answer went on, or was read before its time")
	}
	oc.add(time.Second)
	mine.read = answer(10)
	if other.step(context.Background(), 10*time.Second); !mine.has {
		t.Error("not read at its time")
	}
	k, c, _ = newRoomKept(t, newKeptRoom(100, 3000, 0, 1))
	room = k.set.room.room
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
	room := newKeptRoom(10, 1<<20, 0, 1)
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

// TestWithKeptRoomBoundsEveryKeeper: every keeper of a store holds its own
// share of one room, with an even part of the reserve; a no-op without
// WithKeeper.
func TestWithKeptRoomBoundsEveryKeeper(t *testing.T) {
	if s := (&Store{}).WithKeptRoom(1, 1, 50); s.landKept != nil {
		t.Fatal("a room made keepers")
	}
	s := (&Store{nowFn: time.Now}).WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2)
	s.WithKeptRoom(1000, 10000, 50) // without the motorway keeper: ten shares
	share := s.nowKept.set.room
	if share == nil || share.room.maxEntries != 1000 || share.reservedEntries != 50 || share.reservedBytes != 500 ||
		share.room.sharedEntries != 500 || share.room.sharedBytes != 5000 {
		t.Fatalf("share %+v of room %+v", share, share.room)
	}
	s.WithMotorwayKeeper(5*time.Minute, 10*time.Minute).WithKeptRoom(1100, 11000, 50)
	room := s.motorwayKept.set.room.room
	seen := map[*keptShare]bool{s.motorwayKept.set.room: true}
	for name, r := range map[string]*keptShare{
		"land": s.landKept.kept.set.room, "national": s.nationalKept.set.room, "affected": s.affectedKept.set.room,
		"exits": s.exitsKept.set.room, "stops": s.stopsKept.set.room, "motorways": s.motorwaysKept.set.room, "lamps": s.lampsKept.set.room,
		"alerts": s.alertsKept.set.room, "provenance": s.provKept.set.room, "now": s.nowKept.set.room,
	} {
		if r.room != room || seen[r] || r.reservedEntries != 50 || r.reservedBytes != 500 {
			t.Errorf("%s does not hold its own share of the room: %+v", name, r)
		}
		seen[r] = true
	}
}

// TestTheKeepersListEveryKeptFieldOfTheStore: every field of Store that
// holds a keeper (a *kept[...], or a *landKeeper's) is in keepers() once,
// and keepers() holds nothing else, so a keeper added to Store without the
// list fails here rather than holding answers outside the room.
func TestTheKeepersListEveryKeptFieldOfTheStore(t *testing.T) {
	s := (&Store{nowFn: time.Now}).WithKeeper(time.Minute, 5*time.Minute, time.Hour, 8*time.Second, 2).
		WithMotorwayKeeper(5*time.Minute, 10*time.Minute).WithRoadsKeeper(24*time.Hour, 72*time.Hour, 30*time.Second, 90).WithIndexKeeper(IndexKeeper{RefreshAt: 30 * time.Minute, StaleFor: 24 * time.Hour, Timeout: time.Minute, Spread: 10 * time.Minute, MaxBytes: 48 << 20}).WithFamilyRulings(true).WithNearLists(30 * time.Second)
	listed := map[uintptr]int{}
	for _, k := range s.keepers() {
		listed[reflect.ValueOf(k).Pointer()]++
	}
	v := reflect.ValueOf(s).Elem()
	fields := 0
	for i := range v.NumField() {
		f, name := v.Field(i), v.Type().Field(i).Name
		if f.Kind() != reflect.Pointer {
			continue
		}
		switch elem := f.Type().Elem(); {
		case strings.HasPrefix(elem.Name(), "kept["):
		case elem == reflect.TypeFor[landKeeper]():
			f = f.Elem().FieldByName("kept")
		default:
			continue
		}
		if name == "indexKept" {
			// Its room is its own (WithIndexKeeper).
			if f.IsNil() || listed[f.Pointer()] != 0 || s.indexKept.set.room == nil {
				t.Error("the energy index has no room of its own")
			}
			continue
		}
		fields++
		if f.IsNil() || listed[f.Pointer()] != 1 {
			t.Errorf("the keeper %s is not listed once in keepers()", name)
		}
	}
	if fields != len(s.keepers()) || fields < 10 {
		t.Errorf("Store has %d kept fields, keepers() lists %d", fields, len(s.keepers()))
	}
}

// TestAKeeperAskedManyQuestionsLeavesTheOthersTheirReserve: a keeper asked
// far more questions than the room holds (as the motorway page's keeper
// is, one per road and family set) fills its reserve and the shared rest
// of the room, then drops its own entries; another keeper still keeps its
// reserve's entries and bytes, and none of the first keeper's are dropped
// for them.
func TestAKeeperAskedManyQuestionsLeavesTheOthersTheirReserve(t *testing.T) {
	room := newKeptRoom(10, 10000, 50, 2) // each 2 entries, 2500 bytes; 6 and 5000 shared
	busy, bc, bbuf := newRoomKept(t, room)
	busyShare := busy.set.room
	other, oc, obuf := newRoomKept(t, room)
	otherShare := other.set.room
	for i := range 40 {
		ask(busy, bc, fmt.Sprint("road", i), 100)
	}
	if n, _ := busyShare.held(); n != 8 || len(busy.entries) != 8 {
		t.Fatalf("the busy keeper holds %d entries (%d), want its reserve and the shared rest, 8", n, len(busy.entries))
	}
	ask(other, oc, "land-a", 1000)
	ask(other, oc, "land-b", 1400)
	want := keptSize(make([]byte, 1000)) + keptSize(make([]byte, 1400))
	if n, b := otherShare.held(); n != 2 || b != want || len(other.entries) != 2 {
		t.Fatalf("the other keeper holds %d entries and %d bytes, want its reserve's 2 and %d", n, b, want)
	}
	before := strings.Count(bbuf.String(), "kept: dropped for room")
	if n, _ := busyShare.held(); n != 8 || busy.entries["road32"] == nil || before != 32 {
		t.Errorf("the other keeper's questions dropped the busy keeper's entries: %d left", n)
	}
	// Past its reserve, with the shared rest full, a keeper drops its own.
	ask(other, oc, "land-c", 10)
	if other.entries["land-a"] != nil || other.entries["land-c"] == nil || !strings.Contains(obuf.String(), "kept: dropped for room") {
		t.Errorf("the other keeper did not make room among its own: %v", keys(other))
	}
	if n, _ := busyShare.held(); n != 8 || strings.Count(bbuf.String(), "kept: dropped for room") != before {
		t.Errorf("the busy keeper lost entries to the other: %d", n)
	}
	// Bytes the same way: the busy keeper's large answers fill its reserve
	// and the shared rest, never the other's reserve.
	for i := range 20 {
		ask(busy, bc, fmt.Sprint("big", i), 1500)
	}
	if _, b := busyShare.held(); b > 7500 {
		t.Errorf("the busy keeper holds %d bytes, past its reserve and the shared rest (7500)", b)
	}
	ask(other, oc, "land-d", 1000)
	if n, b := otherShare.held(); other.entries["land-d"] == nil || other.entries["land-d"].size == 0 {
		t.Errorf("the other keeper's reserve was taken: %d entries, %d bytes, %v", n, b, keys(other))
	}
	if n, b := room.held(); n > 10 || b > 10000 {
		t.Errorf("the room holds %d entries and %d bytes, past 10 and 10000", n, b)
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
	// Slices of values that reach nothing are counted by length alone.
	type point struct {
		Lat, Lon float64
		IDs      [2]int32
	}
	if got := keptSize([]point{{Lat: 1, Lon: 2, IDs: [2]int32{3, 4}}, {}}); got != 24+2*24 {
		t.Errorf("a flat slice: %d", got)
	}
	if got := keptSize([]struct{ s [1]string }{{[1]string{"abc"}}}); got != 24+16+3 {
		t.Errorf("a slice of structs with arrays of strings: %d", got)
	}
	if got := keptSize([]struct{ a, b string }{{"x", "yz"}}); got != 24+32+3 {
		t.Errorf("a slice of structs with strings: %d", got)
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
	room := newKeptRoom(1000, 8*mib, 0, 1)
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
