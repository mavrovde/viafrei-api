//go:build race

package vg250

import "time"

// deadline bounds one pass under -race, where the clean run takes about 2.6 s
// on an idle machine and up to 10 s on a loaded one (2026-12-10; most of it is
// the comparison of the tokenizer with a regular expression over every arc).
// Mutation never runs with -race.
const deadline = 30 * time.Second
