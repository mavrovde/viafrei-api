// The around block's parity golden: the platform's own around analysis
// (aroundOf, the motorway page's "around you" block) run on a synthetic
// motorway, its figures written to golden.json beside the fixture they were
// answered from. internal/domain/roads/around_parity_test.go runs
// MotorwayAroundOf on the same fixture and compares every figure.
//
// Regenerate (needs the platform's dist directory, its built analysis
// modules; nothing here reads a provider or a database):
//
//   PLATFORM_DIST=<the platform's dist directory> node test/parity/around/gen.mjs
//
// The fixture is the platform's own test fixture for the block (21 points
// due north along 9.5° E, 0.05° apart; every fifth a rest area, point 10 an
// Autobahnkreuz) and the five cases its parity test asks.
import { writeFileSync } from "node:fs";
import { join, dirname } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

// The default sort's order, made explicit: strings by UTF-16 code unit, as
// Array.prototype.sort compares them, so every golden keeps its order.
const byCodeUnit = (a, b) => (a < b ? -1 : a > b ? 1 : 0);

const dist = process.env.PLATFORM_DIST;
if (!dist) {
  console.error("set PLATFORM_DIST to the platform's dist directory");
  process.exit(2);
}
const { aroundOf, positionAreaM } = await import(pathToFileURL(join(dist, "src/analysis/motorway-around.js")).href);
const { relatedCandidates, relatedOf } = await import(pathToFileURL(join(dist, "src/analysis/motorway-related.js")).href);

const NOW = new Date("2026-10-21T08:00:00Z");
const LINE = [];
const JUNCTIONS = [];
for (let i = 0; i <= 20; i += 1) {
  const lat = 51 + i * 0.05;
  const service = i % 5 === 4;
  LINE.push({ lcd: 40000 + i, lat, lon: 9.5, junction: service ? null : JUNCTIONS.length, service, name: service ? `Rastanlage R${i}` : `Ort ${i}` });
  if (!service) JUNCTIONS.push({ lcd: 40000 + i, type: i === 10 ? "AK" : "AS", no: String(i), name: `Ort ${i}`, landAgs: "06", town: null, lat, lon: 9.5 });
}
const at = (i, dLon = 0) => ({ lat: 51 + i * 0.05, lon: 9.5 + dLon });
const item = (kind, p, extra = {}) => ({ kind, blocked: false, section: null, what: null, direction: null, delaySeconds: null, at: p, segments: 1, ...extra });
const jamItem = (tail, head) =>
  item("jam", at(tail), { jam: { extent: { lengthM: 5000, tail: at(tail), head: at(head), segments: [] }, endText: null, endPlace: null, causes: [], routeRecommendations: [], trend: null, usual: null, howLong: null } });
const parking = (i) => ({ group: "car", kind: "rest", name: `P${i}`, capacity: 10, truck: null, attribution: { licenceId: "autobahn", text: "x", url: null, purposeLimited: false }, drawn: true, listed: true, j: null, ...at(i, 0.002) });

function page(items = {}) {
  return {
    road: "A7", at: NOW, staticState: "ok", junctions: JUNCTIONS, lands: [], towns: [],
    live: {
      state: "live", asOf: NOW,
      counts: { closures: 0, jams: items.jams?.length ?? 0, warnings: 0, roadworks: 0 }, toolCounts: { closures: 0, jams: items.jams?.length ?? 0, warnings: 0, roadworks: 0 },
      closures: [], jams: items.jams ?? [], warnings: [], roadworks: [], moreClosures: 0, moreRoadworks: 0, moreJams: 0, header: null,
    },
    attributions: [], line: [LINE],
    layers: { parking: { state: "ok", items: items.parking ?? [], caveatFeeds: [], shareAlike: [], osm: [], osmAttribution: null }, cameras: null, roadWeather: null, warnings: { state: "none" }, failedReads: 0 },
  };
}

// The cases of the platform's parity test of the block.
const cases = [
  { name: "on road, parking around", pos: at(8), r: 25, how: "browser", parking: [4, 8, 9, 14].map(parking) },
  { name: "off road", pos: at(9, 0.3), r: 25, how: "manual", parking: [8].map(parking) },
  { name: "IP area", pos: at(3), r: 5, how: "ip" },
  { name: "jam ahead", pos: at(4), r: 50, how: "browser", jams: [jamItem(8, 7)] },
  { name: "context", pos: at(10), r: 25, how: "browser", dir: "pos" },
];

const round = (v) => Math.round(v * 1000) / 1000;
const out = {
  fixture: { now: NOW.toISOString(), line: LINE.map((p) => ({ code: p.lcd, lat: p.lat, lon: p.lon, junction: p.junction, service: p.service, name: p.name })),
    junctions: JUNCTIONS.map((j) => ({ code: j.lcd, type: j.type, no: j.no, name: j.name, land: j.landAgs, lat: j.lat, lon: j.lon })) },
  cases: [],
};
for (const c of cases) {
  const p = page({ parking: c.parking, jams: c.jams });
  const a = aroundOf({ page: p, at: c.pos, radiusKm: c.r, charging: [], dir: c.dir ?? null, chosen: null, areaM: positionAreaM(c.how) });
  out.cases.push({
    name: c.name, pos: c.pos, radiusKm: c.r, how: c.how, dir: c.dir ?? null,
    parking: (c.parking ?? []).map((x) => ({ name: x.name, lat: x.lat, lon: x.lon })),
    jams: (c.jams ?? []).map((x) => ({ tail: x.jam.extent.tail, head: x.jam.extent.head, lengthM: x.jam.extent.lengthM })),
    around: {
      onRoad: a.onRoad, nearestOffM: round(a.nearest.offM), nearestAlong: round(a.nearest.along),
      entry: a.entry === null ? null : { j: a.entry.j, metres: round(a.entry.metres) },
      anchorAlong: round(a.anchor.along),
      stretch: a.stretch, piece: a.piece, trip: a.trip,
      items: a.items.map((i) => ({ kind: i.ref.kind, name: i.ref.item.name ?? null, along: round(i.along), metres: round(i.metres), side: i.side, j: i.j,
        jam: i.jam === undefined ? null : { where: i.jam.where, toEndM: i.jam.toEndM === null ? null : round(i.jam.toEndM), toEndMin: i.jam.toEndMin, lastExit: i.jam.lastExit, lastRest: i.jam.lastRest, dark: i.jam.dark } })),
    },
  });
}

// The related motorways (motorway-related): five synthetic motorways of the
// location code list, every point a named junction (AS, an AK where noted),
// each chain linked by its positive offsets. A980 branches off A7 at its
// own first point (spur / joins, at an outer end); A66 is broken at A7, its
// two pieces 1.4 km apart (bridge / bridged across a short gap, which the
// crossed filter drops); A44 is broken for 14 km, and A33 runs along the gap
// 1.1 km away, coming from and going back north (bridge / bridged across a
// real interruption, its gap ends not read again as a spur).
let code = 50000;
const POINTS = [];
function chain(road, pts, ak = []) {
  const first = code;
  pts.forEach(([lat, lon], i) => {
    POINTS.push({ road, lcd: code, tcd: 1, stcd: ak.includes(i) ? 1 : 3, junction_no: String(code - first + 1), name: `${road} P${code}`,
      neg_off_lcd: i === 0 ? null : code - 1, pos_off_lcd: i === pts.length - 1 ? null : code + 1, lat, lon, gemeinde_ags: null, town_ags: null, town_name: null });
    code += 1;
  });
}
const steps = (n, f) => Array.from({ length: n }, (_, i) => f(i));
chain("A7", steps(21, (i) => [50 + i * 0.05, 9.5]), [10]);
chain("A980", steps(6, (i) => [50.5, 9.51 + i * 0.1]));
chain("A66", steps(6, (i) => [50.8, 9.0 + i * 0.098]));
chain("A66", steps(6, (i) => [50.8, 9.51 + i * 0.098]));
chain("A44", steps(5, (i) => [51.5, 8.0 + i * 0.1]));
chain("A44", steps(5, (i) => [51.5, 8.6 + i * 0.1]));
chain("A33", [[51.8, 8.35], [51.65, 8.36], [51.51, 8.38], [51.51, 8.45], [51.51, 8.55], [51.51, 8.62], [51.65, 8.64], [51.8, 8.65]]);
// The national interchange read joins A7 with A66 and with A980.
const INTERCHANGES = [{ road: "A7", lcd: 50010, meets: "A66" }, { road: "A66", lcd: 50032, meets: "A7" }, { road: "A980", lcd: 50021, meets: "A7" }];
const junctionOut = (j) => (j === null ? null : { code: j.lcd, type: j.type, no: j.no, name: j.name });
const relatedOut = (e) => ({ kind: e.kind, road: e.road, here: junctionOut(e.here), there: junctionOut(e.there), gap: e.gap === null ? null : e.gap.map(junctionOut),
  metres: round(e.metres), beyondCrossing: e.beyondCrossing });
const cand = relatedCandidates(POINTS);
const roadsOfFixture = [...new Set(POINTS.map((p) => p.road))].sort(byCodeUnit);
out.related = {
  points: POINTS.map((p) => ({ road: p.road, code: p.lcd, type: p.tcd, subtype: p.stcd, no: p.junction_no, name: p.name, next: p.pos_off_lcd ?? 0, lat: p.lat, lon: p.lon })),
  interchanges: INTERCHANGES.map((r) => ({ road: r.road, meets: r.meets })),
  candidates: Object.fromEntries(roadsOfFixture.map((r) => [r, (cand.get(r) ?? []).map(relatedOut)])),
  shown: Object.fromEntries(roadsOfFixture.map((r) => [r, relatedOf(r, cand, INTERCHANGES).map(relatedOut)])),
};
// The motorway page sends every related road as relatedOf answers it, not
// filtered by the around block's radius: a position on the A7 at its north
// end, 5 km, whose spur's junction lies some 50 km south.
const hav = (a, b) => {
  const r = Math.PI / 180, x = Math.sin(((b.lat - a.lat) * r) / 2) ** 2 + Math.cos(a.lat * r) * Math.cos(b.lat * r) * Math.sin(((b.lon - a.lon) * r) / 2) ** 2;
  return 2 * 6371008.8 * Math.asin(Math.sqrt(x));
};
const aroundPos = { lat: 50.95, lon: 9.5 };
out.related.around = {
  road: "A7", pos: aroundPos, radiusKm: 5,
  sent: out.related.shown.A7,
  hereM: relatedOf("A7", cand, INTERCHANGES).map((e) => round(hav(aroundPos, POINTS.find((p) => p.lcd === e.here.lcd)))),
};
const file = join(dirname(fileURLToPath(import.meta.url)), "golden.json");
writeFileSync(file, JSON.stringify(out, null, 2) + "\n");
console.log(`wrote ${file}: ${out.cases.length} cases, ${Object.values(out.related.candidates).flat().length} related`);
