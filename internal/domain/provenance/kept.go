package provenance

import "context"

type keptKey struct{}

// WithKept marks the provenance read under ctx as one a kept read may answer
// (#402): the site's Land page answers (the national picture, the motorway
// catalogue, a Land's service alerts) read the same families on every page,
// and their rows already come from kept reads, as of their read. Any other
// answer reads its families' provenance live.
func WithKept(ctx context.Context) context.Context {
	return context.WithValue(ctx, keptKey{}, true)
}

// Kept reports whether the provenance read under ctx may be answered from a
// kept read (WithKept).
func Kept(ctx context.Context) bool {
	k, _ := ctx.Value(keptKey{}).(bool)
	return k
}
