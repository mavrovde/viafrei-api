package features

import (
	"context"
	"errors"
	"slices"
	"sync"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// AlongParts are the parts of what lies along a motorway the answer reads,
// in their order.
var AlongParts = []string{roads.AlongMessages, roads.AlongBridges, roads.AlongBorders, roads.AlongDetours, roads.AlongLorry, roads.AlongWebcams}

// AlongQuery is what is asked of a motorway: the parts (none: every part).
type AlongQuery struct {
	Needs []string
}

// AlongAnswer is what lies along a motorway: each part asked (nil when not
// asked) with its own outcome, and the provenance of the parts listed.
type AlongAnswer struct {
	Road     string
	Messages *roads.Messages
	Bridges  *roads.Bridges
	Borders  *roads.Borders
	Detours  *roads.SignedDetours
	Lorry    *roads.Lorry
	Webcams  *roads.Webcams
	// Failed are the parts that did not answer (timeout or unavailable)
	// with the error that stopped each, for the log.
	Failed []AlongFailure
	Meta   Answer[struct{}]
}

// AlongFailure is a part that did not answer and why.
type AlongFailure struct {
	Part string
	Err  error
}

// alongPart is one part to run: the families it reads and its read.
type alongPart struct {
	families []string
	read     func(ctx context.Context) (outcome string, credited []string, err error)
	// failed sets the part to its outcome when it does not answer, and
	// withheld when the key may read none of its families.
	failed func(outcome string)
}

// MotorwayAlong answers "what lies along this motorway" for key, as the
// platform's motorway page shows it card by card. Each part asked runs side
// by side within its own sub-deadline (compose.along_part_deadline) and
// answers its own outcome: ok, empty, unavailable (its read failed, or its
// source is not current), timeout, or withheld when the key may read none
// of its sources (named in meta.warnings as partial). Credited are the
// sources of the parts that list rows. A road the register does not hold is
// roads.ErrUnknownRoad.
func (s *Service) MotorwayAlong(ctx context.Context, key access.Record, road string, q AlongQuery) (AlongAnswer, error) {
	r, err := s.repos.Roads.Road(ctx, road)
	if err != nil {
		return AlongAnswer{}, err
	}
	reg, gate, err := s.gate(ctx, key)
	if err != nil {
		return AlongAnswer{}, err
	}
	now := s.now()
	out := AlongAnswer{Road: r.Ref}
	// The messages and the bridges are one read of every message source
	// the key may read, as the page reads them together.
	var readable []string
	for _, f := range roads.MessageFamilies() {
		if gate.Permits(f) {
			readable = append(readable, f)
		}
	}
	messagesRead := sync.OnceValues(func() (roads.MessagesRead, error) {
		rctx, cancel := context.WithTimeout(ctx, s.set.AlongPartDeadline)
		defer cancel()
		return s.repos.Motorways.MotorwayMessages(rctx, r.Ref, readable, now)
	})
	var (
		messages roads.Messages
		bridges  roads.Bridges
		judged   sync.Once
	)
	// The read runs once, within one part deadline from the first part's
	// start, so a part waits for it no longer than its own deadline.
	messagesOf := func() error {
		read, err := messagesRead()
		if err != nil {
			return err
		}
		judged.Do(func() { messages, bridges = roads.MessagesAlong(read, r.Ref, now) })
		return nil
	}
	// The border crossings and the signed detours are one read of the road
	// context along the line, as the page reads them together.
	borderFamilies := access.WithRows(roads.BorderFamilies(), reg, access.RowsBorderCrossing)
	detourFamilies := access.WithRows(roads.DetourFamilies(), reg, access.RowsMotorwayDetour)
	var contextReadable []string
	for _, f := range slices.Concat(borderFamilies, detourFamilies) {
		if gate.Permits(f) {
			contextReadable = append(contextReadable, f)
		}
	}
	contextRead := sync.OnceValues(func() (roads.ContextRead, error) {
		rctx, cancel := context.WithTimeout(ctx, s.set.AlongPartDeadline)
		defer cancel()
		return s.repos.Motorways.MotorwayContext(rctx, r.Ref, contextReadable, now)
	})
	var (
		borders     roads.Borders
		detours     roads.SignedDetours
		contextDone sync.Once
	)
	contextOf := func() error {
		read, err := contextRead()
		if err != nil {
			return err
		}
		contextDone.Do(func() { borders, detours = roads.ContextAlong(read) })
		return nil
	}
	var lorryFailed []error
	lorryFamilies := roads.LorryODbLFamilies()
	webcamFamilies := access.WithRows(roads.WebcamFamilies(), reg, access.RowsWebcam)
	parts := map[string]alongPart{
		roads.AlongMessages: {
			families: slices.DeleteFunc(slices.Clone(roads.MessageFamilies()), func(f string) bool { return slices.Contains(roads.BridgeFamilies(), f) }),
			read: func(context.Context) (string, []string, error) {
				if err := messagesOf(); err != nil {
					return "", nil, err
				}
				m := messages
				out.Messages = &m
				return m.Outcome, m.Credits, nil
			},
			failed: func(o string) {
				out.Messages = &roads.Messages{Outcome: o, Items: []roads.AlongMessage{}, Detours: []roads.Detour{}, Sight: []roads.PoliceSight{}, Credits: []string{}}
			},
		},
		roads.AlongBridges: {
			families: roads.BridgeFamilies(),
			read: func(context.Context) (string, []string, error) {
				if err := messagesOf(); err != nil {
					return "", nil, err
				}
				b := bridges
				out.Bridges = &b
				return b.Outcome, b.Credits, nil
			},
			failed: func(o string) { out.Bridges = &roads.Bridges{Outcome: o, Items: []roads.Bridge{}, Credits: []string{}} },
		},
		roads.AlongBorders: {
			families: borderFamilies,
			read: func(context.Context) (string, []string, error) {
				if err := contextOf(); err != nil {
					return "", nil, err
				}
				b := borders
				out.Borders = &b
				return b.Outcome, b.Credits, nil
			},
			failed: func(o string) {
				out.Borders = &roads.Borders{Outcome: o, Items: []roads.ContextItem{}, Credits: []string{}}
			},
		},
		roads.AlongDetours: {
			families: detourFamilies,
			read: func(context.Context) (string, []string, error) {
				if err := contextOf(); err != nil {
					return "", nil, err
				}
				d := detours
				out.Detours = &d
				return d.Outcome, d.Credits, nil
			},
			failed: func(o string) {
				out.Detours = &roads.SignedDetours{Outcome: o, Items: []roads.ContextItem{}, Standing: []roads.StandingDetour{}, Credits: []string{}}
			},
		},
		roads.AlongLorry: {
			families: lorryFamilies,
			read: func(ctx context.Context) (string, []string, error) {
				var readable []string
				for _, f := range lorryFamilies {
					if gate.Permits(f) {
						readable = append(readable, f)
					}
				}
				read, err := s.repos.Motorways.MotorwayLorry(ctx, r.Ref, readable)
				if err != nil {
					return "", nil, err
				}
				// A network whose read failed costs its block; the part
				// answers the other's, and the failure is logged.
				for _, n := range read.Networks {
					if n.Err != nil {
						lorryFailed = append(lorryFailed, n.Err)
					}
				}
				l := roads.LorryAlong(read, readable)
				out.Lorry = &l
				return l.Outcome, l.Credits, nil
			},
			failed: func(o string) {
				out.Lorry = &roads.Lorry{Outcome: o, Blocks: []roads.LorryBlock{}, Credits: []string{}}
			},
		},
		roads.AlongWebcams: {
			families: webcamFamilies,
			read: func(ctx context.Context) (string, []string, error) {
				read, err := s.repos.Motorways.MotorwayWebcams(ctx, r.Ref, slices.DeleteFunc(slices.Clone(webcamFamilies), func(f string) bool { return !gate.Permits(f) }))
				if err != nil {
					return "", nil, err
				}
				w := roads.WebcamsOf(read, now)
				out.Webcams = &w
				return w.Outcome, w.Families, nil
			},
			failed: func(o string) { out.Webcams = &roads.Webcams{Outcome: o, Items: []roads.Webcam{}} },
		},
	}
	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		credited []string
		partial  bool
	)
	panics := partPanics{log: s.log, answer: "along"}
	for _, name := range AlongParts {
		if len(q.Needs) > 0 && !slices.Contains(q.Needs, name) {
			continue
		}
		p := parts[name]
		if !slices.ContainsFunc(p.families, gate.Permits) {
			p.failed(roads.OutcomeWithheld)
			partial = true
			continue
		}
		panics.do(&wg, name, func() {
			pctx, cancel := context.WithTimeout(ctx, s.set.AlongPartDeadline)
			defer cancel()
			outcome, fams, err := p.read(pctx)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				out.Failed = append(out.Failed, AlongFailure{Part: name, Err: err})
			}
			switch {
			case err != nil && (errors.Is(err, context.DeadlineExceeded) || s.set.IsTimeout != nil && s.set.IsTimeout(err)):
				p.failed(roads.OutcomeTimeout)
			case err != nil:
				p.failed(roads.OutcomeUnavailable)
			case outcome == roads.OutcomeOK:
				credited = append(credited, fams...)
			}
		})
	}
	wg.Wait()
	panics.raise()
	if err := ctx.Err(); err != nil {
		return AlongAnswer{}, err
	}
	for _, err := range lorryFailed {
		out.Failed = append(out.Failed, AlongFailure{Part: roads.AlongLorry, Err: err})
	}
	slices.Sort(credited)
	attributed, err := s.attributed(ctx, slices.Compact(credited))
	if err != nil {
		return AlongAnswer{}, err
	}
	out.Meta = Answer[struct{}]{Families: attributed, Partial: partial, At: now}
	s.translateAlong(ctx, out.Messages, attributed)
	s.bridgesWithoutCodes(out.Bridges)
	texts := bridgeTexts(out.Bridges)
	if out.Lorry != nil {
		for _, b := range out.Lorry.Blocks {
			for i := range b.Items {
				x := &b.Items[i]
				texts = append(texts, lorryTexts(x.Family, nil, x.Street, nil, x.Days, x.Exceptions, pointAt(x.Lat, x.Lon), &x.LorryTexts)...)
			}
		}
	}
	s.translateTexts(ctx, attributed, texts)
	return out, nil
}
