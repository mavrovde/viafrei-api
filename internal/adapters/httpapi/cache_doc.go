package httpapi

import (
	"maps"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
)

// cacheDoc says what the caching headers of a data answer mean.
const cacheDoc = "Sent on a data answer built from source families: the ETag changes with the asked input, what the key may read and the version of every family read; Cache-Control is private, with the smallest max-age of the families' domains."

// ageDoc says what the Age header of a replayed answer means. A 304 never
// carries one: its max-age counts from the 304.
const ageDoc = "Sent when the body was read for an earlier request: the whole seconds since that read. The body is the one read then, so its ageS, dataAsOf and generatedAt are as of that read: add Age to ageS for the data's age now. max-age counts from the read. A 304 carries no Age; its max-age counts from the 304."

// cacheHeaders documents the validator and freshness headers.
func cacheHeaders() map[string]*huma.Param {
	out := map[string]*huma.Param{}
	for _, name := range []string{"ETag", "Cache-Control", "Vary", "Last-Modified"} {
		out[name] = sharedHeader(name)
	}
	return out
}

// documentCaching adds the validator and freshness headers to the 200 of
// every data operation, and the 304 it answers a matching If-None-Match
// with. listPlaceCards validates its own answer (cardsValidator) and
// documents its headers itself, so only its 304 is added.
func documentCaching(api huma.API) {
	for _, item := range api.OpenAPI().Paths {
		op := item.Get
		if op != nil && op.OperationID == "listPlaceCards" {
			op.Responses["304"] = notModified()
		}
		if op == nil || !cacheable(op) {
			continue
		}
		if ok := op.Responses["200"]; ok != nil {
			if ok.Headers == nil {
				ok.Headers = map[string]*huma.Param{}
			}
			maps.Copy(ok.Headers, cacheHeaders())
			ok.Headers["Age"] = sharedHeader("Age")
		}
		op.Responses["304"] = notModified()
	}
}

func notModified() *huma.Response {
	return &huma.Response{
		Description: "Not modified: If-None-Match names the answer's current ETag. Counts against the quota like any answer.",
		Headers:     cacheHeaders(),
	}
}

// personalDoc says what an answer to a request that accepts terms carries
// (answerPersonally).
const personalDoc = "Sent noindex on every answer the operation gives a request that passes accept_terms. Such an answer is for the end user who accepted the terms alone: it is sent Cache-Control no-store, with no ETag and no Last-Modified, and is never stored, replayed or answered 304."

// documentPersonal adds X-Robots-Tag to every answer an operation that reads
// accept_terms gives (answerPersonally): all but the 401 of the key gate,
// which answers before the operation, and the 304, which an accepting
// request is never given. Each response is copied before its header is
// added, so a response object another operation shares stays as it was.
func documentPersonal(api huma.API) {
	for _, item := range api.OpenAPI().Paths {
		op := item.Get
		if op == nil || !readsAcceptance(op) {
			continue
		}
		for status, r := range op.Responses {
			if status == "304" || status == "401" {
				continue
			}
			c := *r
			c.Headers = map[string]*huma.Param{}
			maps.Copy(c.Headers, r.Headers)
			c.Headers["X-Robots-Tag"] = stringHeader(personalDoc)
			op.Responses[status] = &c
		}
	}
}

// readsAcceptance reports whether op takes accept_terms: its data a family's
// terms gate.
func readsAcceptance(op *huma.Operation) bool {
	for _, p := range op.Parameters {
		if p.In == "query" && p.Name == access.AcceptParameter {
			return true
		}
	}
	return false
}
