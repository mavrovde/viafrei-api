package httpapi

import "net/http"

// NewHandlerWatched is NewHandler with how many requests wait for an
// identical request's answer now (resultCache.waiting), so a test waits for
// its followers to join a flight rather than sleeping.
func NewHandlerWatched(d Deps) (http.Handler, func() int, error) {
	h, s, _, err := buildServer(d, nil, onPublic)
	if err != nil {
		return nil, nil, err
	}
	return h, s.results.waiting, nil
}
