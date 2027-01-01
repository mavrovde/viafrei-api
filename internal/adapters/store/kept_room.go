package store

import (
	"math/bits"
	"reflect"
	"sync"
	"time"
	"unsafe"
)

// keptRoom is what every keeper of a store may hold together: at most
// maxEntries entries and maxBytes bytes of answers (db.kept_max_entries,
// db.kept_max_bytes). An entry was held for as long as it was asked within
// db.kept_idle, however many the questions were, and the instance's memory
// grew with every new question asked (a road at each limit and family set)
// until the container's limit ended it (2.14.0 on prod, 2026-12-17).
//
// Each keeper holds a share of the room (keptShare): a reserve of its own,
// reservedPercent of the room split evenly over the keepers
// (db.kept_reserved_percent), which no other keeper's entries can take,
// and the rest of the room, shared by all of them. A keeper that is asked
// many questions (one per road, limit and family set) fills the shared
// rest and then makes room among its own entries; it never takes another
// keeper's reserve, and never drops another keeper's entry.
type keptRoom struct {
	maxEntries int
	maxBytes   int64
	// reservedEntries and reservedBytes are each share's reserve;
	// sharedEntries and sharedBytes the rest of the room, which every
	// share may hold past its reserve.
	reservedEntries int
	reservedBytes   int64
	sharedEntries   int
	sharedBytes     int64

	mu sync.Mutex
	// entries and bytes are what the room holds; overEntries and
	// overBytes what the shares hold past their reserves, which is at most
	// sharedEntries and sharedBytes.
	entries     int
	bytes       int64
	overEntries int
	overBytes   int64
}

// keptShare is one keeper's share of a room: what it holds, and its
// reserve. Its counts are the room's to guard (keptRoom.mu).
type keptShare struct {
	room            *keptRoom
	entries         int
	bytes           int64
	reservedEntries int
	reservedBytes   int64
}

// newKeptRoom is a room of maxEntries entries and maxBytes bytes, of which
// reservedPercent is reserved, split evenly over shares (at least 1)
// keepers.
func newKeptRoom(maxEntries int, maxBytes int64, reservedPercent, shares int) *keptRoom {
	r := &keptRoom{maxEntries: maxEntries, maxBytes: maxBytes}
	r.reservedEntries = maxEntries * reservedPercent / 100 / shares
	r.reservedBytes = maxBytes * int64(reservedPercent) / 100 / int64(shares)
	r.sharedEntries = maxEntries - shares*r.reservedEntries
	r.sharedBytes = maxBytes - int64(shares)*r.reservedBytes
	return r
}

// share is one keeper's share of r, with its reserve.
func (r *keptRoom) share() *keptShare {
	return &keptShare{room: r, reservedEntries: r.reservedEntries, reservedBytes: r.reservedBytes}
}

// count moves s by entries and bytes, and the room's totals with it.
// r.mu is held.
func (r *keptRoom) count(s *keptShare, entries int, bytes int64) {
	r.overEntries -= max(0, s.entries-s.reservedEntries)
	r.overBytes -= max(0, s.bytes-s.reservedBytes)
	s.entries += entries
	s.bytes += bytes
	r.entries += entries
	r.bytes += bytes
	r.overEntries += max(0, s.entries-s.reservedEntries)
	r.overBytes += max(0, s.bytes-s.reservedBytes)
}

// take counts one more entry of s: within its reserve, or else in the
// shared rest of the room while that has one free; false when neither.
func (s *keptShare) take() bool {
	r := s.room
	r.mu.Lock()
	defer r.mu.Unlock()
	if s.entries >= s.reservedEntries && r.overEntries >= r.sharedEntries {
		return false
	}
	r.count(s, 1, 0)
	return true
}

// grow adds delta bytes to s and answers whether s is past its reserve
// while the shares together are past the shared rest of the room: then s
// must give bytes back.
func (s *keptShare) grow(delta int64) bool {
	r := s.room
	r.mu.Lock()
	defer r.mu.Unlock()
	r.count(s, 0, delta)
	return s.bytes > s.reservedBytes && r.overBytes > r.sharedBytes
}

// most is how many bytes s could hold if it held nothing now: its reserve and
// what the other shares leave of the shared rest of the room.
func (s *keptShare) most() int64 {
	r := s.room
	r.mu.Lock()
	defer r.mu.Unlock()
	return s.reservedBytes + r.sharedBytes - (r.overBytes - max(0, s.bytes-s.reservedBytes))
}

// release gives back one entry of size bytes.
func (s *keptShare) release(size int64) {
	r := s.room
	r.mu.Lock()
	defer r.mu.Unlock()
	r.count(s, -1, -size)
}

// held answers the entries and the bytes the room holds.
func (r *keptRoom) held() (int, int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.entries, r.bytes
}

// held answers the entries and the bytes s holds.
func (s *keptShare) held() (int, int64) {
	s.room.mu.Lock()
	defer s.room.mu.Unlock()
	return s.entries, s.bytes
}

// WithKeptRoom bounds what the keepers hold together (WithKeeper,
// WithMotorwayKeeper): at most maxEntries entries and maxBytes bytes of
// answers, as keptSize counts them, of which reservedPercent is reserved,
// split evenly over the keepers (keptRoom). A new question past the
// keeper's share makes room by dropping that keeper's entry asked longest
// ago (none with a read in flight); when it has none to drop, the
// question is read on its request, as one asked of no keeper, and is not
// kept. An answer that takes the keeper past its share drops its other
// entries asked longest ago until it fits, or else is not kept: the answer
// before it goes on, and the next is read once it is due again (fitLocked).
// Each drop is logged. A no-op without WithKeeper. The energy index has a room
// of its own (WithIndexKeeper).
func (s *Store) WithKeptRoom(maxEntries int, maxBytes int64, reservedPercent int) *Store {
	if s.landKept == nil {
		return s
	}
	keepers := s.keepers()
	room := newKeptRoom(maxEntries, maxBytes, reservedPercent, len(keepers))
	for _, k := range keepers {
		k.setRoom(room.share())
	}
	if s.placesKept != nil {
		s.placesKept.setRoom(room)
	}
	if s.pointsKept != nil {
		s.pointsKept.setRoom(room)
	}
	return s
}

// WithKeptRetry makes every keeper wait after a read that failed, before it reads
// again: first after one failure, twice as long after each further one, up to
// most (db.kept_retry_max) and never more than half of the keeper's own cadence.
// Call it after every keeper is on. A no-op without WithKeeper.
func (s *Store) WithKeptRetry(first, most time.Duration) *Store {
	if s.landKept == nil {
		return s
	}
	for _, k := range s.keepers() {
		k.setRetry(first, most)
	}
	if s.indexKept != nil {
		s.indexKept.setRetry(first, most)
	}
	return s
}

// roomed is a keeper that holds its entries within a share of a room, and waits
// after a read that failed.
type roomed interface {
	setRoom(share *keptShare)
	setRetry(first, most time.Duration)
}

// keepers are the store's keepers that are on (WithKeeper, and
// WithMotorwayKeeper when it is), each once, but the energy index's, whose room
// is its own (WithIndexKeeper): the one list the room is
// shared over, so the shares' count is never stated twice. A test reads
// every kept field of Store against it. WithKeeper is on.
func (s *Store) keepers() []roomed {
	all := []roomed{s.landKept.kept, s.nationalKept, s.affectedKept, s.exitsKept, s.stopsKept, s.motorwaysKept,
		s.lampsKept, s.alertsKept, s.provKept, s.nowKept}
	if s.motorwayKept != nil {
		all = append(all, s.motorwayKept)
	}
	if s.lastingKept != nil {
		all = append(all, s.lastingKept)
	}
	if s.rulingsKept != nil {
		all = append(all, s.rulingsKept)
	}
	if s.sweepsKept != nil {
		all = append(all, s.sweepsKept, s.alertNamesKept)
	}
	return all
}

// admitLocked counts a new entry of key in the keeper's share, dropping
// its entry asked longest ago when the share is full; false, logged, when
// there is none to drop. k.mu is held.
func (k *kept[V]) admitLocked(key string, now time.Time) bool {
	share := k.set.room
	if share == nil || share.take() {
		return true
	}
	if k.evictLocked(nil, now) && share.take() {
		return true
	}
	entries, bytes := share.room.held()
	k.log.Warn("kept: no room", "read", k.name, "key", key, "entries", entries, "bytes", bytes)
	return false
}

// fitLocked counts size bytes for e's next answer in place of its last one's,
// and when the keeper is past its share drops its other entries asked longest
// ago until it is not. False when the answer does not fit even so: the bytes of
// the last one stay counted, and the caller keeps that. An answer the share could
// not hold even alone, beside what the other keepers hold, drops no other entry.
// k.mu is held.
func (k *kept[V]) fitLocked(e *keptEntry[V], size int64) bool {
	share := e.room
	if share == nil {
		return true
	}
	now := k.now()
	fits := size <= share.most()
	if fits {
		over := share.grow(size - e.size)
		for over && k.evictLocked(e, now) {
			over = share.grow(0)
		}
		if fits = !over; over {
			share.grow(e.size - size)
		}
	}
	if fits {
		e.size = size
		return true
	}
	entries, bytes := share.room.held()
	served := -1.0
	if e.has {
		served = now.Sub(e.at).Seconds()
	}
	k.log.Error("kept: answer too large for the room", "read", k.name, "key", e.key, "bytes", size, "room_entries", entries, "room_bytes", bytes, "served_age_s", served)
	return false
}

// evictLocked drops the keeper's entry asked longest ago, other than
// except and none with a read in flight; false when there is none. k.mu
// is held.
func (k *kept[V]) evictLocked(except *keptEntry[V], now time.Time) bool {
	var oldest *keptEntry[V]
	for _, e := range k.entries {
		if e != except && e.flight == nil && (oldest == nil || e.asked.Before(oldest.asked)) {
			oldest = e
		}
	}
	if oldest == nil {
		return false
	}
	k.dropLocked(oldest.key, oldest)
	k.log.Info("kept: dropped for room", "read", k.name, "key", oldest.key, "asked_s", now.Sub(oldest.asked).Seconds(), "bytes", oldest.size)
	return true
}

// dropLocked ends e, held under key, and gives back its room. k.mu is held.
func (k *kept[V]) dropLocked(key string, e *keptEntry[V]) {
	delete(k.entries, key)
	e.gone = true
	var zero V
	e.value, e.has = zero, false
	if e.room != nil {
		e.room.release(e.size)
		e.room, e.size = nil, 0
	}
}

// keptSize estimates the bytes v holds: its own size and that of every
// string, slice, map and pointed-to value it reaches, each counted once.
// It reads unexported fields too, as a kept answer's are.
func keptSize(v any) int64 {
	if v == nil {
		return 0
	}
	rv := reflect.ValueOf(v)
	return typeSize(rv.Type()) + sizeBelow(rv, sizing{seen: map[uintptr]bool{}})
}

// heapSize is keptSize with each allocation as large as the heap makes it: for
// many small answers of short texts and small maps, whose rounding and free
// places come to as much as their content.
func heapSize(v any) int64 {
	rv := reflect.ValueOf(v)
	return typeSize(rv.Type()) + sizeBelow(rv, sizing{seen: map[uintptr]bool{}, heap: true})
}

// sizing is one count: what it has seen, and whether it counts what the heap
// takes.
type sizing struct {
	seen map[uintptr]bool
	heap bool
}

// allocated is the bytes an allocation of n takes: the allocator's sizes are 8
// bytes apart up to 32, 16 up to 128 and then an eighth of theirs or less.
func (z sizing) allocated(n int64) int64 {
	step := int64(8)
	switch {
	case !z.heap || n == 0:
		return n
	case n > 128:
		step = int64(1) << (bits.Len64(uint64(n)) - 4)
	case n > 32:
		step = 16
	}
	return (n + step - 1) / step * step
}

// table is the bytes of a map of n entries of size bytes each: on the heap, a
// header and groups of eight places, at most seven of eight taken once there is
// more than one group.
func (z sizing) table(n, size int64) int64 {
	if !z.heap {
		return n * (size + mapEntryOverhead)
	}
	groups := int64(1)
	for n > 8 && groups*7 < n {
		groups *= 2
	}
	return 48 + z.allocated(groups*8*(size+1))
}

// sizeBelow is the bytes v reaches beyond its own size.
func sizeBelow(v reflect.Value, z sizing) int64 {
	switch v.Kind() {
	case reflect.String:
		return z.allocated(int64(v.Len()))
	case reflect.Pointer:
		if v.IsNil() || z.seen[v.Pointer()] {
			return 0
		}
		z.seen[v.Pointer()] = true
		return z.allocated(typeSize(v.Type().Elem())) + sizeBelow(v.Elem(), z)
	case reflect.Interface:
		if v.IsNil() {
			return 0
		}
		e := v.Elem()
		return z.allocated(typeSize(e.Type())) + sizeBelow(e, z)
	case reflect.Slice:
		if v.IsNil() || z.seen[v.Pointer()] {
			return 0
		}
		z.seen[v.Pointer()] = true
		n := z.allocated(int64(v.Cap()) * typeSize(v.Type().Elem()))
		if flat(v.Type().Elem()) {
			return n
		}
		for i := range v.Len() {
			n += sizeBelow(v.Index(i), z)
		}
		return n
	case reflect.Array:
		var n int64
		for i := range v.Len() {
			n += sizeBelow(v.Index(i), z)
		}
		return n
	case reflect.Map:
		if v.IsNil() || z.seen[v.Pointer()] {
			return 0
		}
		z.seen[v.Pointer()] = true
		n := z.table(int64(v.Len()), typeSize(v.Type().Key())+typeSize(v.Type().Elem()))
		for it := v.MapRange(); it.Next(); {
			n += sizeBelow(it.Key(), z) + sizeBelow(it.Value(), z)
		}
		return n
	case reflect.Struct:
		var n int64
		for i := range v.NumField() {
			n += sizeBelow(v.Field(i), z)
		}
		return n
	default:
		return 0
	}
}

// flat is whether a value of t reaches nothing beyond its own size (no
// string, pointer, slice, map or interface in it): a slice of them is
// counted by its length alone, never walked element by element (a kept
// answer of a million bytes was walked a million times).
func flat(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64, reflect.Complex64, reflect.Complex128:
		return true
	case reflect.Array:
		return flat(t.Elem())
	case reflect.Struct:
		for i := range t.NumField() {
			if !flat(t.Field(i).Type) {
				return false
			}
		}
		return true
	}
	return false
}

// typeSize is t's size in bytes.
func typeSize(t reflect.Type) int64 {
	return int64(t.Size()) // #nosec G115 -- a type's size is far below 2^63
}

// mapEntryOverhead is a map entry's bytes beyond its key and value: its
// control byte and its share of the table's free slots.
const mapEntryOverhead = int64(unsafe.Sizeof(uintptr(0)))
