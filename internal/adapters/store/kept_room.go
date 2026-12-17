package store

import (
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
type keptRoom struct {
	maxEntries int
	maxBytes   int64

	mu      sync.Mutex
	entries int
	bytes   int64
}

// take counts one more entry; false when the room holds maxEntries.
func (r *keptRoom) take() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.entries >= r.maxEntries {
		return false
	}
	r.entries++
	return true
}

// grow adds delta bytes and answers whether the room is past maxBytes.
func (r *keptRoom) grow(delta int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.bytes += delta
	return r.bytes > r.maxBytes
}

// release gives back one entry of size bytes.
func (r *keptRoom) release(size int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries--
	r.bytes -= size
}

// held answers the entries and the bytes the room holds.
func (r *keptRoom) held() (int, int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.entries, r.bytes
}

// WithKeptRoom bounds what the keepers hold together (WithKeeper,
// WithMotorwayKeeper): at most maxEntries entries and maxBytes bytes of
// answers, as keptSize counts them. A new question past maxEntries makes
// room by dropping its keeper's entry asked longest ago (none with a read
// in flight); when the keeper has none to drop, the question is read on
// its request, as one asked of no keeper, and is not kept. An answer that
// takes the bytes past maxBytes drops its keeper's other entries asked
// longest ago until it fits, or else is not kept itself. Each drop is
// logged. A no-op without WithKeeper.
func (s *Store) WithKeptRoom(maxEntries int, maxBytes int64) *Store {
	if s.landKept == nil {
		return s
	}
	room := &keptRoom{maxEntries: maxEntries, maxBytes: maxBytes}
	s.landKept.kept.setRoom(room)
	s.nationalKept.setRoom(room)
	s.affectedKept.setRoom(room)
	s.exitsKept.setRoom(room)
	s.motorwaysKept.setRoom(room)
	s.lampsKept.setRoom(room)
	s.alertsKept.setRoom(room)
	s.provKept.setRoom(room)
	s.nowKept.setRoom(room)
	if s.motorwayKept != nil {
		s.motorwayKept.setRoom(room)
	}
	return s
}

// admitLocked counts a new entry of key in the room, dropping the entry
// asked longest ago when the room is full; false, logged, when there is
// none to drop. k.mu is held.
func (k *kept[V]) admitLocked(key string, now time.Time) bool {
	room := k.set.room
	if room == nil || room.take() {
		return true
	}
	if k.evictLocked(nil, now) && room.take() {
		return true
	}
	entries, bytes := room.held()
	k.log.Warn("kept: no room", "read", k.name, "key", key, "entries", entries, "bytes", bytes)
	return false
}

// resizeLocked counts size bytes for e's answer, and when the room is past
// its bytes drops the keeper's other entries asked longest ago until it is
// not, or else e itself. k.mu is held.
func (k *kept[V]) resizeLocked(e *keptEntry[V], size int64) {
	room := e.room
	if room == nil {
		return
	}
	over := room.grow(size - e.size)
	e.size = size
	now := k.now()
	for over && k.evictLocked(e, now) {
		over = room.grow(0)
	}
	if over {
		k.dropLocked(e.key, e)
		entries, bytes := room.held()
		k.log.Warn("kept: answer too large for the room", "read", k.name, "key", e.key, "bytes", size, "room_entries", entries, "room_bytes", bytes)
	}
}

// evictLocked drops the entry asked longest ago, other than except and
// none with a read in flight; false when there is none. k.mu is held.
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
	return typeSize(rv.Type()) + sizeBelow(rv, map[uintptr]bool{})
}

// sizeBelow is the bytes v reaches beyond its own size.
func sizeBelow(v reflect.Value, seen map[uintptr]bool) int64 {
	switch v.Kind() {
	case reflect.String:
		return int64(v.Len())
	case reflect.Pointer:
		if v.IsNil() || seen[v.Pointer()] {
			return 0
		}
		seen[v.Pointer()] = true
		return typeSize(v.Type().Elem()) + sizeBelow(v.Elem(), seen)
	case reflect.Interface:
		if v.IsNil() {
			return 0
		}
		e := v.Elem()
		return typeSize(e.Type()) + sizeBelow(e, seen)
	case reflect.Slice:
		if v.IsNil() || seen[v.Pointer()] {
			return 0
		}
		seen[v.Pointer()] = true
		n := int64(v.Cap()) * typeSize(v.Type().Elem())
		for i := range v.Len() {
			n += sizeBelow(v.Index(i), seen)
		}
		return n
	case reflect.Array:
		var n int64
		for i := range v.Len() {
			n += sizeBelow(v.Index(i), seen)
		}
		return n
	case reflect.Map:
		if v.IsNil() || seen[v.Pointer()] {
			return 0
		}
		seen[v.Pointer()] = true
		n := int64(v.Len()) * (typeSize(v.Type().Key()) + typeSize(v.Type().Elem()) + mapEntryOverhead)
		for it := v.MapRange(); it.Next(); {
			n += sizeBelow(it.Key(), seen) + sizeBelow(it.Value(), seen)
		}
		return n
	case reflect.Struct:
		var n int64
		for i := range v.NumField() {
			n += sizeBelow(v.Field(i), seen)
		}
		return n
	default:
		return 0
	}
}

// typeSize is t's size in bytes.
func typeSize(t reflect.Type) int64 {
	return int64(t.Size()) // #nosec G115 -- a type's size is far below 2^63
}

// mapEntryOverhead is a map entry's bytes beyond its key and value: its
// control byte and its share of the table's free slots.
const mapEntryOverhead = int64(unsafe.Sizeof(uintptr(0)))
