package httpapi

import (
	"context"
	"net/http"
	"reflect"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/app/features"
	"github.com/mavrovde/viafrei-api/internal/app/health"
)

const noStore = "no-store"

// privateNoStore is the Cache-Control of a fuel answer: no cache, shared or
// private, may keep it (the steward's ruling of 2026-12-01, api#345).
const privateNoStore = "private, no-store"

// HealthBody is the liveness answer.
type HealthBody struct {
	Status string `json:"status" enum:"ok" doc:"Always ok when the process answers."`
}

// HealthOutput is the liveness response.
type HealthOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         HealthBody
}

func registerHealth(api huma.API, s *server, op huma.Operation) {
	op.Summary = "Liveness"
	op.Description = "The process runs and answers. Never touches storage (FR-SVC-004)."
	huma.Register(api, op, func(_ context.Context, _ *struct{}) (*HealthOutput, error) {
		return &HealthOutput{CacheControl: noStore, Body: HealthBody{Status: "ok"}}, nil
	})
}

// ReadinessBody is the readiness answer. It never carries versions,
// addresses or error text.
type ReadinessBody struct {
	Status string            `json:"status" enum:"ready,not_ready" doc:"ready when every check passes."`
	Checks map[string]string `json:"checks,omitempty" doc:"Per check: pass or fail (punctuality_snapshot: pass, stale or unreadable). Present when not ready, or when a detail that leaves the instance ready fails (bound_values_unlogged: the database session may log bound values, so locateSpot is switched off; punctuality_snapshot: stale when the newest snapshot of the areas' punctuality is older than db.punctuality_snapshot_max_age or missing, unreadable when its age could not be read; either way no area answers punctuality figures; source_register: the last read of the sources and their terms failed, so those of the last good read are in use)."`
}

// ReadinessOutput is the readiness response.
type ReadinessOutput struct {
	Status       int
	CacheControl string `header:"Cache-Control"`
	Body         ReadinessBody
}

func registerReadiness(api huma.API, s *server, op huma.Operation) {
	op.Summary = "Readiness"
	op.Description = "Storage answers within the readiness timeout, and the read-contract version this build carries is the one required (FR-SVC-004)."
	// The 503 answer carries the same body and cache header as the 200 one;
	// every other failure is a problem, as on every operation.
	reg := api.OpenAPI().Components.Schemas
	op.Responses = map[string]*huma.Response{
		"503": {
			Description: "Not ready: a check failed.",
			Headers:     map[string]*huma.Param{"Cache-Control": {Schema: &huma.Schema{Type: huma.TypeString}}},
			Content: map[string]*huma.MediaType{
				"application/json": {Schema: reg.Schema(reflect.TypeFor[ReadinessBody](), true, "ReadinessBody")},
			},
		},
		"default": {
			Description: "Error",
			Content: map[string]*huma.MediaType{
				ProblemContentType: {Schema: reg.Schema(reflect.TypeFor[Problem](), true, "Problem")},
			},
		},
	}
	huma.Register(api, op, func(ctx context.Context, _ *struct{}) (*ReadinessOutput, error) {
		out := &ReadinessOutput{CacheControl: noStore}
		var res health.Result
		if s.ready != nil {
			res = s.ready.Check(ctx)
		}
		if res.Ready {
			out.Status = http.StatusOK
			out.Body = ReadinessBody{Status: "ready"}
			if res.Checks[health.CheckBoundValuesUnlogged] == health.Fail || res.Checks[health.CheckSourceRegister] == health.Fail || res.Checks[health.CheckPunctualitySnapshot] == health.Stale ||
				res.Checks[health.CheckPunctualitySnapshot] == health.Unreadable {
				out.Body.Checks = res.Checks
			}
			return out, nil
		}
		if res.Checks == nil {
			res.Checks = map[string]string{health.CheckStorage: health.Fail}
		}
		out.Status = http.StatusServiceUnavailable
		out.Body = ReadinessBody{Status: "not_ready", Checks: res.Checks}
		return out, nil
	})
}

// MetaData describes the running service (FR-SVC-003). It contains no secret,
// hostname or address.
type MetaData struct {
	APIVersion      string   `json:"apiVersion" doc:"Version of this build of the service."`
	BuildSha        string   `json:"buildSha" doc:"Source revision the build was made from."`
	ContractVersion string   `json:"contractVersion" doc:"Read-contract version (major.minor) the service is built for."`
	PlatformVersion *string  `json:"platformVersion" nullable:"true" doc:"ViaFrei platform version: the API's own release version, the value apiVersion states. The type stays nullable; this service always states it."`
	OpenAPI         string   `json:"openapi" format:"uri" doc:"URL of the OpenAPI document."`
	Languages       []string `json:"languages" doc:"Languages the service answers in."`
}

// MetaEnvelope is the enveloped meta answer (ENV-001).
type MetaEnvelope struct {
	Data  MetaData     `json:"data"`
	Meta  ResponseMeta `json:"meta"`
	Links Links        `json:"links"`
}

// MetaOutput is the meta response.
type MetaOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         MetaEnvelope
}

func registerMeta(api huma.API, s *server, op huma.Operation) {
	op.Summary = "Service metadata"
	op.Description = "The API version, the build revision, the read-contract version and the platform version, which is the API's own release version."
	platform := s.build.Version
	huma.Register(api, op, func(ctx context.Context, _ *struct{}) (*MetaOutput, error) {
		return &MetaOutput{
			CacheControl: noStore,
			Body: MetaEnvelope{
				Data: MetaData{
					APIVersion:      s.build.Version,
					BuildSha:        s.build.Commit,
					ContractVersion: s.contractVersion,
					PlatformVersion: &platform,
					OpenAPI:         s.cfg.Server.PublicBaseURL + "/v1/openapi.json",
					Languages:       []string{features.DefaultLanguage},
				},
				Meta:  s.envelopeMeta(ctx),
				Links: s.selfLink(ctx),
			},
		}, nil
	})
}
