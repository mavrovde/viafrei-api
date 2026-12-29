package httpapi

import (
	"context"
	"errors"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/admission"
	"github.com/mavrovde/viafrei-api/internal/app/auth"
)

// Pressure reports whether the service's reads are saturated: every slot
// taken and a read waiting for one.
type Pressure interface {
	Saturated() bool
	// ExpectedWait is how long a read of the caller asked now would wait for
	// a slot, from the measured time of the reads served before it; 0 while
	// it would get one at once.
	ExpectedWait(admission.Caller) time.Duration
}

// PressureData is the answer of getPressure.
type PressureData struct {
	State string `json:"state" enum:"ok,saturated" doc:"saturated while every read slot is taken and a read waits for one; ok otherwise. A client that shows live data can hold back its refreshes while it reads saturated."`
	// ExpectedWaitMs is additive.
	ExpectedWaitMs int64 `json:"expectedWaitMs" minimum:"0" doc:"How long a read asked now with the presented key would wait for a slot, in milliseconds: the waiting reads that are served before one of its plan's tier, at the measured time a read takes now; 0 while it would get a slot at once. Without a key, with one that is not valid and when the key cannot be checked just then, it is the wait of the standard tier. A server that answers people can compare it with the time it has for a page."`
}

// PressureEnvelope is the enveloped answer of getPressure.
type PressureEnvelope struct {
	Data  PressureData `json:"data"`
	Meta  ResponseMeta `json:"meta"`
	Links Links        `json:"links"`
}

// PressureOutput is the response of getPressure.
type PressureOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         PressureEnvelope
}

// waitingCaller is whose wait getPressure states: the presented key's reads,
// or, without a key that can be checked, a standard read of no key. A key is
// never refused here: the operation needs none.
func (s *server) waitingCaller(ctx context.Context, in *PressureInput) admission.Caller {
	if s.auth != nil && in.presented != "" {
		p, err := s.auth.Authenticate(ctx, in.presented, in.client)
		if err == nil {
			return admission.Caller{Tier: admission.TierNamed(p.Key.Plan.Tier), Key: p.Key.ID}
		}
		// The caller's own fault (a key that is not valid) is its own to
		// know; a store that does not answer is the service's.
		if errors.Is(err, auth.ErrUnavailable) {
			s.log.WarnContext(ctx, "the key of a pressure request could not be checked; it is told the standard tier's wait", "requestId", RequestIDFrom(ctx), "error", err)
		}
	}
	return admission.Caller{Tier: admission.Standard}
}

// PressureInput is the input of getPressure: the key the request presents, if
// any.
type PressureInput struct{ presented, client string }

// Resolve reads the presented key.
func (in *PressureInput) Resolve(ctx huma.Context) []error {
	in.presented, in.client = presented(ctx), clientAddress(ctx)
	return nil
}

func registerPressure(api huma.API, s *server, op huma.Operation) {
	op.Summary = "Whether the service is saturated now"
	op.Description = "One word: saturated while every read slot is taken and a read waits for one, ok otherwise (the site's pressure word), and how long a read asked now with the presented key would wait. No key is needed: without one, with one that is not valid, or when the key cannot be checked just then, the wait is the standard tier's; a key that is not valid or has expired counts as a failed key check of its address. It counts slots, never a request, an address or a key."
	huma.Register(api, op, func(ctx context.Context, in *PressureInput) (*PressureOutput, error) {
		data := PressureData{State: "ok"}
		if s.pressure != nil {
			data.ExpectedWaitMs = s.pressure.ExpectedWait(s.waitingCaller(ctx, in)).Milliseconds()
			if s.pressure.Saturated() {
				data.State = "saturated"
			}
		}
		return &PressureOutput{CacheControl: noStore, Body: PressureEnvelope{Data: data, Meta: s.envelopeMeta(ctx), Links: s.selfLink(ctx)}}, nil
	})
}
