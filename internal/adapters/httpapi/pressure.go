package httpapi

import (
	"context"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// Pressure reports whether the service's reads are saturated: every slot
// taken and a read waiting for one.
type Pressure interface {
	Saturated() bool
	// ExpectedWait is how long a read asked now would wait for a slot, from
	// the measured time of the reads before it; 0 while a slot is free.
	ExpectedWait() time.Duration
}

// PressureData is the answer of getPressure.
type PressureData struct {
	State string `json:"state" enum:"ok,saturated" doc:"saturated while every read slot is taken and a read waits for one; ok otherwise. A client that shows live data can hold back its refreshes while it reads saturated."`
	// ExpectedWaitMs is additive.
	ExpectedWaitMs int64 `json:"expectedWaitMs" minimum:"0" doc:"How long a read asked now would wait for a slot, in milliseconds: the reads that wait, at the measured time a read takes now; 0 while a slot is free. A server that answers people can compare it with the time it has for a page."`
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

func registerPressure(api huma.API, s *server, op huma.Operation) {
	op.Summary = "Whether the service is saturated now"
	op.Description = "One word: saturated while every read slot is taken and a read waits for one, ok otherwise (the site's pressure word), and how long a read asked now would wait. It counts slots, never a request, an address or a key."
	huma.Register(api, op, func(ctx context.Context, _ *struct{}) (*PressureOutput, error) {
		data := PressureData{State: "ok"}
		if s.pressure != nil {
			data.ExpectedWaitMs = s.pressure.ExpectedWait().Milliseconds()
			if s.pressure.Saturated() {
				data.State = "saturated"
			}
		}
		return &PressureOutput{CacheControl: noStore, Body: PressureEnvelope{Data: data, Meta: s.envelopeMeta(ctx), Links: s.selfLink(ctx)}}, nil
	})
}
