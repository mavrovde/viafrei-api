package provenance

import (
	"context"
	"slices"
)

type sharedKey struct{}

// Shared is the provenance one request reads once for every answer it
// builds (WithShared): the rows of every family, in a language, read on the
// first ask and filtered for each answer after.
type Shared struct {
	// turn lets one read run at a time; a reader that cannot have it waits
	// until it can or its request ends.
	turn chan struct{}
	read map[string][]Family
}

// WithShared marks ctx as a request that builds several answers (a page's
// cards): their provenance reads are answered from one read of every
// family (Pick). A family's row does not depend on the other families read
// with it, so each answer's rows are those its own read would have given.
func WithShared(ctx context.Context) context.Context {
	return context.WithValue(ctx, sharedKey{}, &Shared{turn: make(chan struct{}, 1), read: map[string][]Family{}})
}

// SharedOf is the shared provenance of ctx (WithShared), or nil.
func SharedOf(ctx context.Context) *Shared {
	sh, _ := ctx.Value(sharedKey{}).(*Shared)
	return sh
}

// Pick answers the rows of families in lang, in the read's order, from the
// request's one read of every family in lang; readAll makes that read on the
// first ask. A failed read is not kept: the next ask reads again.
func (sh *Shared) Pick(ctx context.Context, families []string, lang string,
	readAll func(ctx context.Context, lang string) ([]Family, error)) ([]Family, error) {
	select {
	case sh.turn <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-sh.turn }()
	all, ok := sh.read[lang]
	if !ok {
		var err error
		if all, err = readAll(ctx, lang); err != nil {
			return nil, err
		}
		sh.read[lang] = all
	}
	out := []Family{}
	for _, f := range all {
		if slices.Contains(families, f.Source.Family) {
			f.Notes = slices.Clone(f.Notes)
			out = append(out, f)
		}
	}
	return out, nil
}
