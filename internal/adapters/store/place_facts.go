package store

import "github.com/mavrovde/viafrei-api/internal/domain/placefacts"

// sharedDest is what the columns every table of places has for its facts
// (parkingStated) scan into.
func sharedDest(c *placefacts.Columns) []any {
	return []any{&c.Phone, &c.Website, &c.Wheelchair, &c.Fee, &c.PriceText, &c.Payment, &c.Kind, &c.StatedOn}
}
