package httpapi

import (
	"context"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// The states of a page's address an answer can carry (PageAddress.State).
// The other three are problems: gone, not-found and not-ready.
const (
	PageCurrent = "current"
	PageMoved   = "moved"
)

// PageAddress is meta.page of a read that a page on viafrei.de is about: one
// form for every kind of page.
type PageAddress struct {
	State          string     `json:"state" enum:"current,moved" doc:"current: the object was asked by its id or by its page's present address. moved: it was asked by an address its page had before; slug is the present one, always in one step. The other answers to an address are problems: 410 gone (the page has ended), 404 not-found (no page ever had the address) and 503 not-ready (it cannot be told now; ask again after Retry-After)."`
	Slug           *string    `json:"slug" nullable:"true" doc:"The page's present address, as listCatalogue names it (for a Land's road <land>/<road>, for a junction <motorway>/<junction>); null when the page's address is not given to this key."`
	LastReportedAt *time.Time `json:"lastReportedAt" nullable:"true" doc:"Set while the source of the object no longer lists it but the wait of pages.gone_after (14 days by default) is not over: when the source last reported it. The answer then holds the last facts known. null while the source lists it."`
}

// PageMeta is the meta member of an answer about one page's object.
type PageMeta struct {
	DataMeta
	Page *PageAddress `json:"page,omitempty" doc:"The address of the object's page on viafrei.de; absent when it has no page, or none this key is told of."`
}

// pageAddress is the address of the page of an object asked by asked, whose
// present slug is slug (nil: none, or not for the key) and which its source
// last reported at last (nil: it lists it now). bySlug tells that asked was
// an address and not an id. Nil when there is nothing to say.
func pageAddress(asked string, bySlug bool, slug *string, last *time.Time) *PageAddress {
	if slug == nil && last == nil {
		return nil
	}
	out := &PageAddress{State: PageCurrent, Slug: slug, LastReportedAt: utc(last)}
	if bySlug && slug != nil && *slug != asked {
		out.State = PageMoved
	}
	return out
}

// fixedPage is the address of a page that is named by an official number or
// name, which never moves.
func fixedPage(slug string) *PageAddress {
	return &PageAddress{State: PageCurrent, Slug: &slug}
}

// notedPage is p, and tells the cache what of it the answer shows, so that an
// answer stored for one state is never confirmed for another.
func notedPage(ctx context.Context, p *PageAddress) *PageAddress {
	if p != nil {
		last := ""
		if p.LastReportedAt != nil {
			last = p.LastReportedAt.Format(time.RFC3339)
		}
		noteShown(ctx, "page "+p.State+" "+strOr(p.Slug)+" "+last)
	}
	return p
}

// pageResponses adds what an address can be answered beside its page to op,
// after featureResponses: ended says when it is gone.
func pageResponses(op *huma.Operation, ended string) {
	goneResponse(op, ended)
	op.Responses["503"].Description += " Also when the address is known but its object is missing while its source is stale or not loaded (not-ready): whether the page has ended cannot be told then, so it is neither 404 nor 410; Retry-After is pages.unsure_retry."
}
