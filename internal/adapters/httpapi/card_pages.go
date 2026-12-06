package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/mavrovde/viafrei-api/internal/domain/access"
	"github.com/mavrovde/viafrei-api/internal/domain/provenance"
)

// MotorwayCardInput is the input of a paged motorway card list.
type MotorwayCardInput struct {
	MotorwayRoadInput
	CardPageQuery
}

// CardPageQuery is the paging every motorway card list takes: the platform's
// card shows its first entries and pages the rest ("more").
type CardPageQuery struct {
	Limit  int    `query:"limit" minimum:"1" maximum:"500" doc:"Most entries of the page; default every entry from the cursor on (one page)."`
	Cursor string `query:"cursor" maxLength:"14" pattern:"^[0-9]{1,5}(\\.[0-9a-f]{8})?$" doc:"The meta.page.nextCursor of the page before; omit for the first page. A cursor minted on data that has changed since is refused with 409 cursor-stale (ask the first page again); one past the last entry with 400. Car-park and charging lists also return 409 if versions change during the read; their cursors conservatively track all family versions."`
}

// CardPage is the page of a card list.
type CardPage struct {
	Limit      int     `json:"limit" doc:"The limit applied; the entries on the page when none was asked."`
	HasMore    bool    `json:"hasMore" doc:"True when entries follow the page."`
	NextCursor *string `json:"nextCursor" nullable:"true" doc:"The cursor of the next page; null on the last."`
	Total      int     `json:"total" doc:"How many entries the whole list holds."`
}

// CardMeta is the meta member of a paged card list.
type CardMeta struct {
	DataMeta
	Page CardPage `json:"page"`
}

// cardCursorConflictDoc documents the 409 of a card list.
const cardCursorConflictDoc = "The cursor was minted on data that has changed since, or the car-park or charging list changed during the read (cursor-stale): ask the first page again."

// cardResponses adds the card paging's 409 to an operation's responses.
func cardResponses(api huma.API, op *huma.Operation) {
	op.Responses["409"] = &huma.Response{Description: cardCursorConflictDoc, Content: map[string]*huma.MediaType{ProblemContentType: {
		Schema: api.OpenAPI().Components.Schemas.Schema(reflect.TypeFor[Problem](), true, "Problem"),
	}}}
}

// cursorTag is the fingerprint of the versions of the families an answer is
// built from, as the versions read now state them; empty when no versions
// are read (no cursor is then refused as stale).
func cursorTag(vs provenance.Versions, ok bool, fams []provenance.Family) string {
	if !ok {
		return ""
	}
	names := make([]string, 0, len(fams))
	for _, f := range fams {
		names = append(names, f.Source.Family)
	}
	slices.Sort(names)
	h := sha256.New()
	for _, n := range slices.Compact(names) {
		h.Write([]byte(n + "=" + vs.Families[n] + "\n"))
	}
	h.Write([]byte("register=" + vs.Register))
	return hex.EncodeToString(h.Sum(nil))[:8]
}

// pageCard cuts the page q asks of a card list of total entries whose
// answer rests on fams: the first index and the end of the page, and the
// page member. A cursor of other versions is cursor-stale; one past the end
// of a non-empty list, or past the start of an empty one, is invalid.
func pageCard(ctx context.Context, s *server, total int, fams []provenance.Family, q CardPageQuery) (from, to int, page CardPage, err error) {
	vs, ok := s.versions.get(ctx)
	return pageCardWithTag(ctx, total, cursorTag(vs, ok, fams), q)
}

// cardVersions reads directly rather than using the TTL cache: two reads
// around a list can then detect an update while that list was being built.
func (s *server) cardVersions(ctx context.Context) (provenance.Versions, bool) {
	if s.versions.reader == nil {
		return provenance.Versions{}, false
	}
	rctx, cancel := serviceRead(ctx)
	defer cancel()
	vs, err := s.versions.reader.FreshnessVersions(rctx)
	return vs, err == nil
}

// stableCardTag includes all family versions because even a family that
// contributed no rows can change the next list. Unavailable versions retain
// the existing unversioned cursor fallback.
func (s *server) stableCardTag(ctx context.Context, before provenance.Versions, ok bool) (string, error) {
	if !ok {
		return "", nil
	}
	after, ok := s.cardVersions(ctx)
	if !ok {
		return "", nil
	}
	if before.Register != after.Register || !maps.Equal(before.Families, after.Families) {
		return "", newProblem(ctx, SlugCursorStale, "The list changed while it was read; ask the first page again.", 0)
	}
	fams := make([]provenance.Family, 0, len(before.Families))
	for name := range before.Families {
		fams = append(fams, provenance.Family{Source: access.Source{Family: name}})
	}
	return cursorTag(before, true, fams), nil
}

func pageCardWithTag(ctx context.Context, total int, tag string, q CardPageQuery) (from, to int, page CardPage, err error) {
	if q.Cursor != "" {
		off, minted, _ := strings.Cut(q.Cursor, ".")
		from, _ = strconv.Atoi(off)
		if minted != "" && tag != "" && minted != tag {
			return 0, 0, CardPage{}, newProblem(ctx, SlugCursorStale, "The list changed after this cursor was minted; ask the first page again.", 0)
		}
		if from > 0 && from >= total {
			p := newProblem(ctx, SlugInvalidParameter, "One or more parameters are invalid.", 0)
			p.Errors = append(p.Errors, ParamError{Parameter: "query.cursor", Code: "invalid", Detail: "the cursor is past the last entry"})
			return 0, 0, CardPage{}, p
		}
	}
	to = total
	if q.Limit > 0 && from+q.Limit < total {
		to = from + q.Limit
	}
	page = CardPage{Limit: q.Limit, HasMore: to < total, Total: total}
	if q.Limit == 0 {
		page.Limit = to - from
	}
	if page.HasMore {
		next := strconv.Itoa(to)
		if tag != "" {
			next += "." + tag
		}
		page.NextCursor = &next
	}
	return from, to, page, nil
}
