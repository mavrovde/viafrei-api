package roads

import (
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// StatedWindow is a window the road operator's description states; a nil
// bound is not stated.
type StatedWindow struct {
	From, To *time.Time
}

var (
	statedDay   = `(\d{1,2})\.(\d{1,2})\.((?:20)?\d{2})`
	statedTime  = `(\d{1,2}):(\d{2})`
	statedPhase = regexp.MustCompile(js(statedDay + `\s+(?:um\s+|von\s+)?` + statedTime + `(?:\s*Uhr)?\s+bis(?:\s+zum)?\s+` + statedDay + `\s+(?:um\s+)?` + statedTime))
	statedBegin = regexp.MustCompile(js(`Beginn:\s*` + statedDay + `\s+(?:um\s+)?` + statedTime))
	statedEnd   = regexp.MustCompile(js(`Ende:\s*` + statedDay + `\s+(?:um\s+)?` + statedTime))
)

// StatedWindowsOf are the windows the road operator's description lines
// state, as the platform reads them (autobahnStatedWindows): each "D.M.YY
// HH:MM bis zum D.M.YY HH:MM" phase, else the "Beginn:" and "Ende:" lines
// as one window; Berlin wall clock, 24:00 the next day's midnight, a bound
// out of range not stated.
func StatedWindowsOf(lines []*string) []StatedWindow {
	at := func(m []string) *time.Time {
		n := make([]int, 5)
		for i, s := range m {
			n[i], _ = strconv.Atoi(s)
		}
		d, mo, h, mi := n[0], n[1], n[3], n[4]
		if mo < 1 || mo > 12 || d < 1 || d > 31 || h > 24 || mi > 59 {
			return nil
		}
		y := m[2]
		year, _ := strconv.Atoi("20" + y[len(y)-2:])
		t := time.Date(year, time.Month(mo), d, h, mi, 0, 0, berlin).UTC()
		return &t
	}
	out := []StatedWindow{}
	var begin, end *time.Time
	for _, l := range lines {
		if l == nil {
			continue
		}
		for _, m := range statedPhase.FindAllStringSubmatch(*l, -1) {
			out = append(out, StatedWindow{From: at(m[1:6]), To: at(m[6:11])})
		}
		if m := statedBegin.FindStringSubmatch(*l); m != nil {
			begin = at(m[1:6])
		}
		if m := statedEnd.FindStringSubmatch(*l); m != nil {
			end = at(m[1:6])
		}
	}
	if len(out) == 0 && (begin != nil || end != nil) {
		out = append(out, StatedWindow{From: begin, To: end})
	}
	return out
}

// seenEntry is what a reader sees of a closure or works row, and what its
// lamp reads beyond that: the platform's seenKey of a listed row (its
// entry but the map point and the register span; its kind, blocked flag,
// scope and stated windows; a listed row states no delay, start, jam or
// safety word). Its impact and its when follow from the kind, blocked
// flag, scope and stated windows, so they are in it by those.
type seenEntry struct {
	Kind      string         `json:"k"`
	Where     string         `json:"w"`
	PlacedBy  string         `json:"p"`
	Town      *Town          `json:"t"`
	Land      *string        `json:"l"`
	Direction string         `json:"d"`
	What      *string        `json:"m"`
	Blocked   bool           `json:"b"`
	Scope     string         `json:"s"`
	Stated    []StatedWindow `json:"x"`
}

// directionOfEntry is the platform's entry direction of a direction text
// (directionOfEntry): both when it says so, toward the destination an
// arrow or "Richtung" names (at most 60 characters), else unknown; the
// destination is "" for both and unknown.
func directionOfEntry(text string) (kind, toward string) {
	t := strings.TrimSpace(spaces.ReplaceAllString(text, " "))
	if bothWays.MatchString(t) {
		return "both", ""
	}
	to := ""
	if m := towardArrow.FindStringSubmatch(t); m != nil {
		to = m[2]
	} else if m := towardWord.FindStringSubmatch(t); m != nil {
		to = m[1]
	}
	if to = strings.TrimSpace(to); to != "" && utf16Len(to) <= 60 {
		return "toward", to
	}
	return "unknown", ""
}

// seenKeyOf is the key of a closure or works row on the register r as the
// platform's page sees it (seenKey of its foldedEntry): placed by its own
// point on the line, else by the ends its title's stretch names, turned
// into the direction of travel when one is named; copies naming more than
// one direction are both ways.
func seenKeyOf(r Register, e ExitEvent) string {
	text := ""
	if len(e.Directions) == 1 {
		text = e.Directions[0]
	}
	kind, toward := directionOfEntry(text)
	if len(e.Directions) > 1 {
		kind, toward = "both", ""
	}
	var pts []ll
	if e.At != nil {
		pts = []ll{{e.At.Lat, e.At.Lon}}
	}
	ends := sectionEnds(e.Section)
	p, by := r.placeOn(pts, nil), "viafrei"
	if !p.Placed() {
		p, by = r.placeOn(nil, ends), "publisher"
	}
	k := seenEntry{Kind: e.Kind, PlacedBy: by, Direction: kind + "\x01" + toward, What: e.What, Blocked: e.Blocked, Scope: string(e.Scope), Stated: e.Stated}
	switch {
	case p.Placed():
		if kind == "toward" && r.travelSense(p, text, ends) == -1 {
			p.From, p.To = p.To, p.From
		}
		k.Where = "pair\x01" + strconv.Itoa(p.From.Code) + "\x01" + strconv.Itoa(p.To.Code)
		if p.lo == p.hi {
			k.Where = "at\x01" + strconv.Itoa(p.From.Code)
		}
		k.Town, k.Land = p.Town, p.Land
	case jsTrim(textOf(e.Section)) != "":
		k.Where = "publisher\x01" + jsTrim(textOf(e.Section))
	default:
		k.Where = "none"
	}
	b, _ := json.Marshal(k)
	return string(b)
}

// FoldSeen folds the rows a reader would see as the same entry into one,
// as the platform's page does after the title fold (foldSeen, on the
// register the page renders with): their copies' ids, directions and
// points gathered, each once, the first row's fields kept.
func FoldSeen(r Register, items []ExitEvent) []ExitEvent {
	out := []ExitEvent{}
	byKey := map[string]int{}
	for _, i := range items {
		key := seenKeyOf(r, i)
		at, seen := byKey[key]
		if !seen {
			byKey[key] = len(out)
			i.IDs, i.Directions, i.Points = slices.Clone(i.IDs), slices.Clone(i.Directions), slices.Clone(i.Points)
			out = append(out, i)
			continue
		}
		f := &out[at]
		f.IDs = append(f.IDs, i.IDs...)
		for _, d := range i.Directions {
			if !slices.Contains(f.Directions, d) {
				f.Directions = append(f.Directions, d)
			}
		}
		for _, p := range i.Points {
			if !slices.Contains(f.Points, p) {
				f.Points = append(f.Points, p)
			}
		}
	}
	return out
}
