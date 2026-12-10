// The around block's parity golden: the platform's own around analysis
// (aroundOf, the motorway page's "around you" block) run on a synthetic
// motorway, its figures written to golden.json beside the fixture they were
// answered from. internal/domain/roads/around_parity_test.go runs
// MotorwayAroundOf on the same fixture and compares every figure.
//
// Regenerate (needs a build of the platform's digest package; nothing here
// reads a provider or a database):
//
//   VIAFREI_DIGEST_DIST=<checkout>/packages/digest/dist node test/parity/around/gen.mjs
//
// The fixture is the platform's own test fixture for the block (21 points
// due north along 9.5° E, 0.05° apart; every fifth a rest area, point 10 an
// Autobahnkreuz) and the five cases its parity test asks.
import { writeFileSync } from "node:fs";
import { join, dirname } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const dist = process.env.VIAFREI_DIGEST_DIST;
if (!dist) {
  console.error("set VIAFREI_DIGEST_DIST to the digest package's dist directory");
  process.exit(2);
}
const { aroundOf, positionAreaM } = await import(pathToFileURL(join(dist, "src/analysis/motorway-around.js")).href);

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
const file = join(dirname(fileURLToPath(import.meta.url)), "golden.json");
writeFileSync(file, JSON.stringify(out, null, 2) + "\n");
console.log(`wrote ${file}: ${out.cases.length} cases`);
