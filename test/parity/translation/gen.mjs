// The translation path's parity golden: the platform's own sentence planner
// (the split, the template table, the masking, the cache key, the
// unmasking) and its place render's translation step run on a set of
// German traffic messages, their answers written to golden.json; the road
// text tables the planner reads are written to the API's copy of them
// (internal/domain/translation/roadtext.json). internal/domain/translation
// and internal/app/features run the API's port on the same messages and
// compare every byte: the key, the model value, the masked sentence, its
// placeholders, the text a cached translation fills back, and the state.
//
// Regenerate (needs a build of the platform's ingest and digest packages;
// nothing here reads a provider or a database):
//
//   VIAFREI_INGEST_DIST=<the platform's ingest dist directory> \
//   VIAFREI_DIGEST_DIST=<the platform's digest dist directory> \
//   node --conditions=viafrei-dist test/parity/translation/gen.mjs
import { writeFileSync } from "node:fs";
import { join, dirname } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const ingest = process.env.VIAFREI_INGEST_DIST;
const digest = process.env.VIAFREI_DIGEST_DIST;
if (!ingest || !digest) {
  console.error("set VIAFREI_INGEST_DIST and VIAFREI_DIGEST_DIST to the platform's ingest and digest dist directories");
  process.exit(2);
}
const imp = (dir, path) => import(pathToFileURL(join(dir, path)).href);
const rt = await imp(ingest, "analysis/road-text/index.js");
const grammar = await imp(ingest, "analysis/road-text/grammar.js");
const { SITE_INTL } = await imp(ingest, "platform/site-langs.js");
const { LICENCE_CATALOGUE, mayTranslateMessage } = await imp(ingest, "platform/index.js");
const { createCardTranslator, itemNames } = await imp(digest, "src/translation/attach.js");

const here = dirname(fileURLToPath(import.meta.url));
const LANGS = Object.keys(rt.ROAD_TEXT_PACKS).sort();

// The tables the planner reads, for the API's copy.
const tables = {
  valueRe: grammar.VALUE_RE,
  phrases: grammar.PHRASES.map((p) => ({ key: p.key, de: p.de })),
  locPrefix: grammar.LOC_PREFIX.map((p) => ({ key: p.key, de: p.de })),
  locAlone: grammar.LOC_ALONE.map((p) => ({ key: p.key, de: p.de })),
  nameParticles: [...grammar.NAME_PARTICLES],
  packs: Object.fromEntries(LANGS.map((l) => {
    const p = rt.ROAD_TEXT_PACKS[l];
    return [l, { intl: SITE_INTL[l], phrases: p.phrases, loc: p.loc, date: p.date, approx: p.approx, dateTimeSep: p.dateTimeSep }];
  })),
};
writeFileSync(join(here, "../../../internal/domain/translation/roadtext.json"), JSON.stringify(tables, null, 1) + "\n");

// The messages: police, Land and city words as the feeds publish them, each
// with the fields of the row it is shown on (itemNames reads its road,
// place, junction, street, stretch and direction as names).
const MESSAGES = [
  { text: "A 7 Hamburg Richtung Hannover zwischen Hamburg-Stellingen und Hamburg-Volkspark Unfall, 2 Fahrstreifen gesperrt. Dauer bis ca. 12.10.2026 05:00 Uhr.", item: { road: "A7", section: "Hamburg-Stellingen - Hamburg-Volkspark", direction: "Hamburg → Hannover" }, place: "Hamburg" },
  { text: "Die Max-Brauer-Allee ist zwischen Holstenstraße und Bahnhof Altona voll gesperrt. Eine Umleitung ist ausgeschildert.", item: { nearStreet: "Max-Brauer-Allee" }, place: "Hamburg" },
  { text: "Fahrbahnverengung auf 3,5 m, Höchstgeschwindigkeit 30 km/h. Gefahr durch Ölspur!", item: { road: "B96" }, place: "Berlin" },
  { text: "Im Bereich Bad Hersfeld kommt es zu Behinderungen durch die Bauarbeiten an der Brücke Obersberg.", item: { road: "A4", junction: { name: "Bad Hersfeld" }, section: "Bad Hersfeld bis Kirchheim" }, place: "Bad Hersfeld" },
  { text: "[Baustelle] Sanierung der L441 bei Ober-Ramstadt, Sa 25.10., 20:00 Uhr bis Mo 27.10. 5:00 Uhr. Die Zufahrt zum Gewerbegebiet bleibt frei.", item: { road: "L441" }, place: "Ober-Ramstadt" },
  { text: "„Achtung“ – Gegenstände auf der Fahrbahn.  Bitte   vorsichtig fahren!", item: { road: "A1" }, place: null },
  { text: "Am Rastplatz ist der Gehweg z. B. für Fußgänger gesperrt. Läufer am Ostufer beachten.", item: { nearStreet: "Seestraße" }, place: "Kiel" },
  { text: "Stau 5 km, Zeitverlust ca. 15 min. Die Ausfahrt Kassel-Nord (13) ist gesperrt, die Anschlussstellen (8, 12) sind frei.", item: { road: "A7", junction: { name: "Kassel-Nord" } }, place: "Kassel" },
  { text: "A1 Hamburg Richtung Geesthacht Einfahrt Hamburg-Moorfleet", item: { road: "A1" }, place: "Hamburg" },
  { text: "Auf der B96A und der St2144 sowie der K 69 und der E45 ist mit 10 Minuten Wartezeit zu rechnen.", item: { road: "B96A" }, place: "Neustadt an der Weinstraße" },
  { text: "Unfall", item: { road: "A3" }, place: null },
  { text: "Gesperrt", item: { road: "A3", direction: "Köln / Frankfurt" }, place: null },
  { text: "Zwischen Frankfurt am Main und Offenbach ist die Strecke ab 17:30 Uhr bis 22.12. wegen Bauarbeiten am Kaiserlei-Kreisel gesperrt.", item: { road: "A661", section: "Frankfurt am Main, Offenbach" }, place: "Frankfurt am Main" },
  { text: "Höhe Parkplatz Wildeck Richtung Kirchheimer Dreieck: Tiere auf der Fahrbahn.", item: { road: "A4" }, place: "Wildeck" },
  { text: "Die Brücke ist für Fahrzeuge über 7,5 t gesperrt. Ein Ende ist nicht abzusehen.", item: { road: "B27" }, place: "Tübingen" },
  { text: "Unfall, Gefahr durch Gegenstände auf der Fahrbahn. Rettungsgasse bilden!", item: { road: "A2" }, place: null },
  { text: "zwischen Kreuz Leverkusen und Dreieck Langenfeld in beiden Richtungen Stau.", item: { road: "A3" }, place: "Leverkusen" },
  { text: "Willy-Brandt-Straße gesperrt. Ca. 12.10.2026 ab 05:00 Uhr wieder frei; Anlieger bis 3,5 t frei.", item: { road: null }, place: "Hamburg" },
  // the template table's values and connectors, read and missed
  { text: "Gesperrt bis voraussichtlich 31.12.2026. Gesperrt vom 12.10. bis zum 14.10.2026 ca. 05:00 Uhr. Gesperrt ab 32.10. Gesperrt bis 12.10.", item: {}, place: null },
  { text: "Täglich zwischen 20:00 und 05:00 Uhr gesperrt. Täglich von ca. 20.00 Uhr bis 25:00 gesperrt. 3 km Stau. Höchstgeschwindigkeit 2,5 km/h.", item: {}, place: null },
  { text: "Zwischen Kreuz und Dreieck gesperrt. Zwischen Hamm gesperrt. Zwischen Hamm und gesperrt. Einfahrt gesperrt. Hamm bis gesperrt.", item: {}, place: null },
  { text: "Hamm bis Unna Unfall. Ortseingang Hamm Unfall. In Höhe Kreuz Kamen Unfall. Frankfurt am Main Richtung Kassel Unfall. Höhe Richtung Unfall.", item: {}, place: null },
  { text: "A2 Dortmund Richtung Hannover, in beiden Richtungen, Stau. Ausfahrt Kamen-Zentrum gesperrt. Unfall, Stau.", item: { road: "A2" }, place: "Kamen" },
  { text: "Prüfung am 31.13. und um 25:70 Uhr, Messung 12,5 % und 1,5 m.", item: {}, place: null },
  { text: "überholverbot bis 12.10.2026 12:30. Fahrstreifen gesperrt ab ca. 7:30 Uhr.", item: {}, place: null },
  { text: "Gesperrt, bis voraussichtlich 31.12.2026. Gesperrt, vom 12.10. bis zum 14.10.2026 ca. 05:00 Uhr. Gesperrt, ab 32.10. Gesperrt, bis 12.10. Gesperrt, täglich von ca. 20.00 Uhr bis 23:00 Uhr. Gesperrt, täglich von 20:00 Uhr bis 25:00 Uhr. Unfall, 3 km Stau. Gesperrt, seit ca. 24.10.2026.", item: {}, place: null },
  { text: "A1 zwischen Kreuz und Dreieck Stau. A1 zwischen Hamm Stau. A1 zwischen Hamm und Stau. A1 zwischen Hamm und Unna Stau. A1 zwischen Richtung Hamm und Unna Stau.", item: { road: "A1" }, place: null },
];

const slotsOut = (m) => m.slots.map((s) => ({ kind: s.kind, de: s.de }));

const out = { routes: Object.fromEntries(LANGS.map((l) => [l, rt.routeVersion(l)])), messages: [], intact: [], states: [] };
for (const m of MESSAGES) {
  const item = { road: null, section: null, direction: null, ...m.item };
  const own = itemNames(item, m.place);
  const msg = {
    text: m.text,
    item: { road: item.road, section: item.section, direction: item.direction, junction: item.junction?.name ?? null, nearStreet: item.nearStreet ?? null },
    place: m.place, names: [...own].sort(), sentences: rt.splitMessageSentences(m.text), plans: {},
  };
  for (const l of LANGS) {
    const pack = rt.ROAD_TEXT_PACKS[l];
    const plan = rt.planMessage(m.text, l, own);
    const cached = new Map();
    const sentences = plan.sentences.map((s) => {
      // a translation that keeps every placeholder, and one that doubles the first
      const kept = `<${l}> ${s.masked.text}`;
      cached.set(s.key, kept);
      const doubled = `${kept} [1]`;
      return { de: s.de, template: s.template, masked: s.masked.text, slots: slotsOut(s.masked), key: s.key,
        kept, keptFilled: rt.unmask(kept, s.masked.slots, l, pack), doubled, doubledFilled: rt.unmask(doubled, s.masked.slots, l, pack) };
    });
    msg.plans[l] = { keys: plan.keys, sentences, assembled: rt.assembleMessage(plan, cached).text };
  }
  out.messages.push(msg);
}
for (const [t, n] of [["[1] gesperrt [2]", 2], ["[ 2 ] and [1]", 2], ["[1] [1]", 2], ["[1]", 2], ["[3] [1]", 2], ["closed", 0], ["closed [1]", 0], ["[0]", 1], ["[1234]", 1], ["[01]", 1], ["[ 1 ]", 1]]) {
  out.intact.push({ text: t, n, intact: rt.placeholdersIntact(t, n) });
}

// The place render's translation step as the digest runs it: a road row
// whose note is one of the messages, the cache read stubbed, the queue's
// jobs recorded.
const licence = Object.keys(LICENCE_CATALOGUE).sort().find((id) => mayTranslateMessage(id));
const STATE_CASES = [
  { name: "done", message: 0, lang: "en", cache: "all", queue: true },
  { name: "done pivot", message: 4, lang: "ru", cache: "all", queue: true },
  { name: "pending", message: 1, lang: "fr", cache: "none", queue: true },
  { name: "pending part", message: 7, lang: "pl", cache: "first", queue: true },
  { name: "none", message: 2, lang: "tr", cache: "none", queue: false },
  { name: "refused placeholder", message: 3, lang: "en", cache: "doubled", queue: true },
  { name: "template only", message: 10, lang: "es", cache: "none", queue: true },
];
for (const c of STATE_CASES) {
  const m = MESSAGES[c.message];
  const item = { kind: "closure", road: null, section: null, direction: null, ...m.item, note: m.text, noteAuthors: [licence] };
  const plan = rt.planMessage(m.text, c.lang, itemNames(item, m.place));
  const rows = {};
  plan.sentences.forEach((s, i) => {
    if (s.template !== null) return;
    if (c.cache === "all" || (c.cache === "first" && i === 0)) rows[s.key] = `<${c.lang}> ${s.masked.text}`;
    if (c.cache === "doubled") rows[s.key] = i === 0 ? `<${c.lang}> ${s.masked.text} [1]` : `<${c.lang}> ${s.masked.text}`;
  });
  const reads = [];
  const jobs = [];
  const queue = c.queue ? { enqueue: (j) => { jobs.push(j); return "queued"; }, touch: () => undefined, pending: () => 0, drain: async () => undefined, counts: () => ({}) } : null;
  const read = async (l, model, keys) => {
    reads.push({ lang: l, model, keys: [...keys] });
    return new Map(Object.entries(rows).filter(([k]) => keys.includes(k)));
  };
  const cards = { place: { name: m.place }, cards: [{ id: "roads", items: [item] }] };
  const got = await createCardTranslator({ read, queue })(cards, c.lang);
  const tr = got.cards[0].items[0].noteTranslation;
  out.states.push({ name: c.name, message: c.message, lang: c.lang, queue: c.queue, cache: rows, reads,
    result: { state: tr.state, text: tr.text ?? null, machine: tr.machine ?? null },
    jobs: jobs.map((j) => ({ key: j.key, lang: j.lang, masked: j.masked, slots: j.slots })) });
}

writeFileSync(join(here, "golden.json"), JSON.stringify(out, null, 1) + "\n");
console.log(`wrote golden.json: ${out.messages.length} messages x ${LANGS.length} languages, ${out.states.length} states`);
