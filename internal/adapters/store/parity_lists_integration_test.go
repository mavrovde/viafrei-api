//go:build integration

package store_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/adapters/store"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
)

// TestTheMotorwayListCountsTheSitesRegister: on a fixture of the register
// with a motorway only the location-code list holds (on prod the A280), the
// motorway catalogue lists exactly the roads of the platform's register
// view the site's motorway index and sitemap read (motorway_register_live),
// so both counts agree (viafrei-api#357: 120 listed against the site's 121).
func TestTheMotorwayListCountsTheSitesRegister(t *testing.T) {
	if !store.ParityOn() {
		t.Skip("the parity step's set (-args -parity)")
	}
	var gmbh []string
	owner(t, `select coalesce(array_agg(road order by road), '{}') from public.autobahn_roads where road ~ '^A[1-9][0-9]{0,2}$'`, &gmbh)
	if slices.Contains(gmbh, "A88") || len(gmbh) == 0 {
		t.Fatalf("the fixture's Autobahn GmbH list %v: the case proves nothing", gmbh)
	}
	st, pdb := private(t, `insert into public.tmc_locations (cid, tabcd, lcd, lcl_version, class, tcd, stcd, road_number, junction_no, name, geom) values `+
		strings.Join([]string{exitPoint("A88", "3", "880001", "'1'", "Eins", "12.00"), exitPoint("A88", "3", "880002", "'2'", "Zwei", "12.10")}, ", "))
	ctx := bounded(t)
	oc, err := pgx.Connect(ctx, pdb.OwnerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = oc.Close(context.WithoutCancel(ctx)) }()
	var register []string
	if err := oc.QueryRow(ctx, `select coalesce(array_agg(road order by road), '{}') from public.motorway_register_live`).Scan(&register); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(register, "A88") || len(register) <= len(gmbh) {
		t.Fatalf("the register %v holds no road beyond Autobahn GmbH's list: the case proves nothing", register)
	}
	ms, _, _, err := st.Motorways(ctx, roads.CatalogueQuery{Limit: 500}, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var listed []string
	for _, m := range ms {
		listed = append(listed, m.Road)
	}
	slices.Sort(listed)
	if len(listed) != len(register) || !slices.Equal(listed, register) {
		t.Errorf("the catalogue lists %d motorways %v, the register %d %v", len(listed), listed, len(register), register)
	}
}
