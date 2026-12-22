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
// Regenerate (needs the platform's core and digest builds;
// nothing here reads a provider or a database):
//
//   PLATFORM_CORE_DIST=<the platform's core build> \
//   PLATFORM_DIGEST_DIST=<the platform's digest build> \
//   node --conditions=viafrei-dist test/parity/translation/gen.mjs
import { createHash } from "node:crypto";
import { readFileSync, writeFileSync } from "node:fs";
import { join, dirname } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

// The default sort's order, made explicit: strings by UTF-16 code unit, as
// Array.prototype.sort compares them, so every golden keeps its order.
const byCodeUnit = (a, b) => (a < b ? -1 : a > b ? 1 : 0);

const corePkg = process.env.PLATFORM_CORE_DIST;
const digest = process.env.PLATFORM_DIGEST_DIST;
if (!corePkg || !digest) {
  console.error("set PLATFORM_CORE_DIST and PLATFORM_DIGEST_DIST to the platform's core and digest builds");
  process.exit(2);
}
const imp = (dir, path) => import(pathToFileURL(join(dir, path)).href);
const rt = await imp(corePkg, "analysis/road-text/index.js");
const grammar = await imp(corePkg, "analysis/road-text/grammar.js");
const { SITE_INTL } = await imp(corePkg, "platform/site-langs.js");
const { LICENCE_CATALOGUE, mayTranslateMessage, mayTranslateMessageOf } = await imp(corePkg, "platform/index.js");
const core = await imp(corePkg, "index.js");
const { roadNowKindOf, policeMessageKind } = await imp(corePkg, "analysis/road-now.js");
const { gateSource } = core;
const { createCardTranslator, itemNames } = await imp(digest, "src/translation/attach.js");
const { presentableSource } = await imp(digest, "src/analysis/digest.js");

const here = dirname(fileURLToPath(import.meta.url));
const LANGS = Object.keys(rt.ROAD_TEXT_PACKS).sort(byCodeUnit);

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

// The messages: police, Land and city words as the sources publish them, each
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
    place: m.place, names: [...own].sort(byCodeUnit), sentences: rt.splitMessageSentences(m.text), plans: {},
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
const licence = Object.keys(LICENCE_CATALOGUE).sort(byCodeUnit).find((id) => mayTranslateMessage(id));
const STATE_CASES = [
  { name: "done", message: 0, lang: "en", cache: "all", queue: true },
  { name: "done pivot", message: 4, lang: "ru", cache: "all", queue: true },
  { name: "pending", message: 1, lang: "fr", cache: "none", queue: true },
  { name: "pending part", message: 7, lang: "pl", cache: "first", queue: true },
  { name: "none", message: 2, lang: "tr", cache: "none", queue: false },
  { name: "refused placeholder", message: 3, lang: "en", cache: "doubled", queue: true },
  { name: "template only", message: 10, lang: "es", cache: "none", queue: true },
  // no translator: the cache is never read, a warm row neither
  { name: "none, cache warm", message: 1, lang: "fr", cache: "all", queue: false },
  { name: "none, template only served", message: 11, lang: "it", cache: "none", queue: false },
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

// The digest's licence list: which source family's messages it translates
// (the row's own source and the origin a relay names, mayTranslateMessageOf),
// for every source the platform knows. Written to the API's copy
// (internal/domain/translation/licences.json); each family is proven
// through the place render's step below.
// A name the public tree may not carry (test/scope/denylist.sha256, the
// scope lint's list) is written as the SHA-256 of the name, in hex, under
// familyHashes, and its golden rows carry that hash in place of the name:
// the API compares by hash, so every family keeps the platform's rule and no
// such name is carried.
const denied = new Set(readFileSync(join(here, "../../scope/denylist.sha256"), "utf8").split("\n").map((l) => l.trim()).filter((l) => /^[0-9a-f]{64}$/.test(l)));
const sha = (n) => createHash("sha256").update(n).digest("hex");
const nameDenied = (n) => denied.has(sha(n.toLowerCase()));
const families = [...new Set([...core.allFeedKeys(), ...core.CATALOG_PROVIDERS])].sort(byCodeUnit);
const familyLicence = (f) => presentableSource({ source: f })?.licenceId;
// A family whose rows the platform cannot credit (presentableSource null) is
// absent: its own licence is no author of the note.
const credited = families.flatMap((f) => {
  const own = familyLicence(f);
  return own === undefined ? [] : [[f, mayTranslateMessageOf([own])]];
});
// The sources the platform credits but does not read itself, by the name their
// rows carry in the newer store: each one's licence is its entry in the
// platform's attribution register, judged by the platform's own list of
// licences that permit an adaptation. Without an entry the generator stops.
const REGISTER_FAMILIES = { "bochum-baustellen": "bochum_baustellen", "norderstedt-baustellen": "norderstedt_baustellen", "rostock-baustellen": "rostock_baustellen" };
// The licence that asks for a change to be stated in the credit.
const CHANGE_STATED = "dl-de/by-2-0";
const registered = Object.entries(REGISTER_FAMILIES).map(([family, id]) => {
  const row = core.ATTRIBUTION[id];
  if (row === undefined || core.holdsNoData(row)) throw new Error(`no register entry ${id}`);
  if (families.includes(family)) throw new Error(`the platform reads ${family} itself`);
  return { family, licence: row.license, translated: core.ADAPTATION_LICENCE_LABELS.has(row.license) };
});
out.registerFamilies = registered;
const licences = {
  families: Object.fromEntries([...credited.filter(([f]) => !nameDenied(f)), ...registered.map((r) => [r.family, r.translated])].sort(([a], [b]) => byCodeUnit(a, b))),
  changeStated: registered.filter((r) => r.translated && r.licence === CHANGE_STATED).map((r) => r.family),
  familyHashes: Object.fromEntries(credited.filter(([f]) => nameDenied(f)).map(([f, may]) => [sha(f), may]).sort(([a], [b]) => (a < b ? -1 : 1))),
  credits: Object.fromEntries(Object.values(core.RELAY_ORIGIN_CREDITS).map((id) => [id, mayTranslateMessage(id)])),
};
writeFileSync(join(here, "../../../internal/domain/translation/licences.json"), JSON.stringify(licences, null, 1) + "\n");
out.families = [];
for (const f of [...families, "no_such_family"]) {
  for (const origins of [[], ...Object.keys(core.RELAY_ORIGIN_CREDITS).map((o) => [o])]) {
    const own = familyLicence(f);
    const noteAuthors = [...(own === undefined ? [] : [own]), ...origins.map((o) => core.RELAY_ORIGIN_CREDITS[o])];
    const item = { kind: "closure", road: null, section: null, direction: null, note: MESSAGES[10].text, noteAuthors };
    const got = await createCardTranslator({ read: async () => new Map(), queue: null })({ place: { name: null }, cards: [{ id: "roads", items: [item] }] }, "en");
    out.families.push({ ...(nameDenied(f) ? { familyHash: sha(f) } : { family: f }), credits: origins.map((o) => core.RELAY_ORIGIN_CREDITS[o]), translated: got.cards[0].items[0].noteTranslation !== undefined });
  }
}

// The road card's rows (roadListing over the place read's events, the
// street and junction reads asked as the card's read asks them) and the
// names the translation step masks on each (itemNames): road, stretch,
// direction, street, junction, the page's place. The note is the
// publisher's description through the entry rule (cleanRoadEntryText).
const P = { lat: 50.1, lon: 8.6 };
let seq = 0;
const ev = (o) => {
  const n = ++seq;
  const source = o.source ?? "nms_events";
  // A message the core reads as a queue record is classed by its rule
  // (policeMessageKind): a queue no longer in force is works when its words
  // say works, a restriction else.
  const kind = o.jamRecord === undefined ? o.kind ?? "roadworks"
    : policeMessageKind(roadNowKindOf({ origin: "road_event", eventType: o.eventType, abnormalTrafficType: null }), o.jamRecord, o.worksText ?? null);
  return {
    key: `${source}:s${n}#p${n}`, origin: source === "autobahn" ? "autobahn" : "road_event", source,
    licenceId: gateSource(source).licenceId ?? source, kind, eventType: o.eventType ?? null,
    what: o.what ?? o.eventType ?? o.kind ?? "roadworks",
    where: { road: null, referentFrom: null, referentTo: null, distanceFromM: null, distanceToM: null, lon: P.lon + (o.dx ?? 0.001 * n), lat: P.lat, extent: null, subtitle: null, ...o.where },
    ...(o.detail === undefined ? {} : { detailText: o.detail }),
    ...(o.origins === undefined ? {} : { origins: o.origins }),
    ...(o.jamRecord === undefined ? {} : { jamRecord: o.jamRecord, worksText: o.worksText ?? null }),
    since: null, until: null, delaySeconds: null, lastSeenAt: new Date("2026-12-10T08:00:00Z"), band: 3, rank: n,
    ...(source === "autobahn" ? {} : { publicationId: `p${n}` }),
  };
};
const CARD_CASES = [
  { name: "stretch from the title", place: "Frankfurt am Main", events: [ev({ what: "A5 | Frankfurt-Westkreuz - Frankfurt-Niederrad", where: { road: "A5", subtitle: "Kassel -> Basel" }, detail: "Fahrbahn zwischen Frankfurt-Westkreuz und Frankfurt-Niederrad gesperrt." })] },
  { name: "stretch from the place words", place: "Frankfurt am Main", events: [ev({ eventType: "roadworks", where: { road: "B44", placeText: "Mörfelder Landstraße - Isenburger Schneise", subtitle: "Mörfelden --> Frankfurt" }, detail: "Bauarbeiten an der Mörfelder Landstraße, Richtung Mörfelden frei." })] },
  { name: "stretch from the referents", place: "Offenbach am Main", events: [ev({ eventType: "accident", kind: "accident", where: { road: "A661", referentFrom: "Offenbach-Taunusring", referentTo: "6407080D" }, detail: "Unfall bei Offenbach-Taunusring. Rettungsgasse bilden!" })] },
  { name: "both referents named", place: null, events: [ev({ where: { road: "A3", referentFrom: " Kreuz Offenbach ", referentTo: "Obertshausen" }, detail: "Zwischen Kreuz Offenbach und Obertshausen Fahrbahnverengung." })] },
  { name: "same referent twice", place: null, events: [ev({ where: { road: "A3", referentFrom: "Hanau", referentTo: "Hanau" }, detail: "Bei Hanau gesperrt." })] },
  { name: "no road, a street read", place: "Kassel", streets: ["Friedrich-Ebert-Straße"], events: [ev({ source: "traffic_kassel", where: {}, detail: "Friedrich-Ebert-Straße voll gesperrt. Umleitung über die Kölnische Straße." })] },
  { name: "no road, a blank street", place: "Kassel", streets: ["  "], events: [ev({ source: "traffic_kassel", where: {}, detail: "Gesperrt." })] },
  { name: "no road, place words", place: "Kassel", streets: ["Wilhelmshöher Allee"], events: [ev({ source: "traffic_kassel", where: { placeText: "Wilhelmshöher Allee / Kunoldstraße" }, detail: "Wilhelmshöher Allee zwischen Kunoldstraße und Bahnhof gesperrt." })] },
  { name: "a road, no stretch", place: "Hanau", streets: ["Hauptstraße"], events: [ev({ where: { road: "L3195", subtitle: "Hanau → Bruchköbel" }, detail: "Die L3195 bei Bruchköbel ist gesperrt." })] },
  { name: "a direction without an arrow", place: null, events: [ev({ where: { road: "A66", subtitle: "Richtung Wiesbaden" }, detail: "Richtung Wiesbaden Stau." })] },
  { name: "a long direction", place: null, events: [ev({ where: { road: "A66", subtitle: `${"Wiesbaden ".repeat(9)}-> Frankfurt` }, detail: "Stau." })] },
  { name: "a slash direction", place: null, events: [ev({ where: { road: "A66", subtitle: "  Wiesbaden / Mainz  ->   Frankfurt / Hanau " }, detail: "Wiesbaden und Mainz Richtung Frankfurt gesperrt." })] },
  { name: "both directions folded", place: "Eschborn", events: [
    ev({ what: "A66 | Eschborn - Frankfurt-Höchst", where: { road: "A66", subtitle: "Wiesbaden -> Frankfurt" }, detail: "Fahrbahn gesperrt zwischen Eschborn und Frankfurt-Höchst.", dx: 0.0001 }),
    ev({ what: "A66 | Eschborn - Frankfurt-Höchst", where: { road: "A66", subtitle: "Frankfurt -> Wiesbaden" }, detail: "Fahrbahn gesperrt zwischen Eschborn und Frankfurt-Höchst.", dx: 0.0002 }),
  ] },
  { name: "the road operator's row, a junction read", place: "Kassel", junctions: ["Kassel-Nord"], events: [ev({ source: "autobahn", kind: "closure", what: "A7 Kassel-Nord", where: { road: "A7", subtitle: "Hannover -> Würzburg" } })] },
  { name: "a road event, a junction read", place: "Kassel", junctions: ["Kassel-Mitte"], events: [ev({ where: { road: "A49", subtitle: "Kassel -> Marburg" }, detail: "Kassel-Mitte Auffahrt gesperrt." })] },
  { name: "a relayed message", place: "Hamburg", events: [ev({ where: { road: "A7", placeText: "Hamburg-Othmarschen" }, origins: ["polizei_hamburg"], detail: "Unfall bei Hamburg-Othmarschen, der linke Fahrstreifen ist gesperrt." })] },
  { name: "a Verkehrswarndienst source", place: "Stuttgart", events: [ev({ source: "traffic_bw", where: { road: "A8", placeText: "Stuttgart-Degerloch" }, detail: "Stau bei Stuttgart-Degerloch." })] },
  // the entry rule on the description (#877, #878, #902)
  { name: "note: markers and lengths", place: null, events: [ev({ where: { road: "A4" }, detail: "Sanierung über 9,916 km - AK Aachen - __TB 001 FR D - FR D" })] },
  { name: "note: a contact clause", place: null, events: [ev({ where: { road: "B9" }, detail: "Fahrbahnerneuerung in der IngelheimerStraße. Auftraggeber: Stadt Mainz, Tel.: 06131 12345, info@example.org" })] },
  { name: "note: a lost character", place: null, events: [ev({ where: { road: "B9" }, detail: "Lerchenstra?e gesperrt. Gro?e Umleitung." })] },
  { name: "note: one that cannot be repaired", place: null, events: [ev({ where: { road: "B9" }, detail: "Bauarbeiten in der Ha?ptgasse." })] },
  { name: "note: a placeholder only", place: null, events: [ev({ where: { road: "B9" }, detail: "null - null" })] },
  { name: "note: said twice", place: null, events: [ev({ where: { road: "A52" }, detail: "A52 von Ickten nach Essen-Kettwig Beschilderungsarbeiten - A52 von Ickten nach Essen-Kettwig Beschilderungsarbeiten" })] },
  { name: "note: an internal id and a record", place: null, events: [ev({ where: { road: "A544" }, detail: "STR_Einbahnstraße_Bischofsweg_Richtung_Osten - 5103027A - xx_BP 4.0 beide FR" })] },
  // a queue record the core re-classes (policeMessageKind)
  { name: "a cleared queue read as works, folded", place: "Darmstadt", events: [
    ev({ eventType: "abnormalTraffic", jamRecord: false, worksText: true, where: { road: "A5", referentFrom: "Darmstadt", referentTo: "Weiterstadt", subtitle: "Frankfurt -> Basel" }, detail: "Baustelle zwischen Darmstadt und Weiterstadt, Fahrstreifen verengt.", dx: 0.0001 }),
    ev({ eventType: "abnormalTraffic", jamRecord: false, worksText: true, where: { road: "A5", referentFrom: "Weiterstadt", referentTo: "Darmstadt", subtitle: "Basel -> Frankfurt" }, detail: "Baustelle zwischen Weiterstadt und Darmstadt, Fahrstreifen verengt.", dx: 0.0002 }),
  ] },
  { name: "a queue in force, not folded", place: "Darmstadt", events: [
    ev({ eventType: "abnormalTraffic", jamRecord: true, where: { road: "A67", subtitle: "Frankfurt -> Mannheim" }, detail: "Stau zwischen Darmstadt und Pfungstadt.", dx: 0.0001 }),
    ev({ eventType: "abnormalTraffic", jamRecord: true, where: { road: "A67", subtitle: "Mannheim -> Frankfurt" }, detail: "Stau zwischen Pfungstadt und Darmstadt.", dx: 0.0002 }),
  ] },
];
const { roadListing } = await imp(digest, "src/cards/shared/road-listing.js");
const { junctionAsks, unnamedRoadPoints } = await imp(digest, "src/cards/roads/sql.js");
const flat = (e) => ({ key: e.key, source: e.source, origin: e.origin, kind: e.kind, eventType: e.eventType, what: e.what, road: e.where.road, subtitle: e.where.subtitle,
  placeText: e.where.placeText ?? null, referentFrom: e.where.referentFrom, referentTo: e.where.referentTo, detail: e.detailText ?? null, origins: e.origins ?? [], lat: e.where.lat, lon: e.where.lon,
  ...(e.jamRecord === undefined ? {} : { jamRecord: e.jamRecord, worksText: e.worksText }) });
out.cards = [];
for (const c of CARD_CASES) {
  const asked = junctionAsks(c.events, P.lat, P.lon).map((e) => e.key);
  const unnamed = unnamedRoadPoints(c.events, P.lat, P.lon).map((u) => u.key);
  const roadJunctions = { ok: true, value: asked.flatMap((key, i) => (c.junctions?.[i] === undefined ? [] : [{ key, name: c.junctions[i], metres: 400 }])) };
  const roadStreets = { ok: true, value: unnamed.flatMap((key, i) => (c.streets?.[i] === undefined ? [] : [{ key, street: c.streets[i] }])) };
  const l = roadListing({ roadStreets, roadJunctions }, P, c.events, () => true);
  const i = l.items[0];
  const site = l.sites[0];
  out.cards.push({
    name: c.name, place: c.place, events: site.members.map((m) => flat(m.e)), first: i.messageKey,
    streetAsks: unnamed, streets: Object.fromEntries(roadStreets.value.map((r) => [r.key, r.street])), junctions: Object.fromEntries(roadJunctions.value.map((r) => [r.key, r.name])),
    bothDirections: site.bothDirections,
    item: { road: i.road, section: i.section, direction: i.direction, nearStreet: i.nearStreet ?? null, junction: i.junction?.name ?? null, note: i.note ?? null, noteAuthors: i.noteAuthors ?? [] },
    names: [...itemNames(i, c.place)].sort(byCodeUnit),
  });
}

// The city and Land open-data roadworks and Hamburg's own roadworks: the
// road card lists them in their own blocks (cityWorks, hhRoadworks), not as
// its rows, and the translation step touches only its rows: their words are
// shown in German on the German page only, never translated, and no street
// is read for them. A row of the same words beside them, as the control,
// is translated. The road card reads no street for them
// (unnamedRoadPoints reads only its rows' events).
{
  const words = "Kanalbau, Vollsperrung der Fahrbahn.";
  const cityWork = { title: "Kanalbau Rosenhang", place: "Rosenhang", until: null, closure: true, permit: false, metres: 300, lat: P.lat, lon: P.lon, source: "roadworks_kassel" };
  const hhWork = { title: "Kanalbau Rosenhang", until: null, hotspot: false, metres: 300, lat: P.lat, lon: P.lon };
  const control = roadListing({ roadStreets: { ok: true, value: [] }, roadJunctions: { ok: true, value: [] } }, P, [ev({ source: "traffic_kassel", where: { road: "B3" }, detail: words })], () => true).items[0];
  const cards = { place: { name: "Kassel" }, cards: [{ id: "roads", items: [control], cityWorks: [cityWork], hhRoadworks: [hhWork] }] };
  const got = (await createCardTranslator({ read: async () => new Map(), queue: null })(cards, "en")).cards[0];
  out.cityWorks = {
    description: words, controlTranslated: got.items[0].noteTranslation !== undefined,
    cityWorksTranslated: JSON.stringify(got.cityWorks) !== JSON.stringify([cityWork]), hhRoadworksTranslated: JSON.stringify(got.hhRoadworks) !== JSON.stringify([hhWork]),
  };
}

writeFileSync(join(here, "golden.json"), JSON.stringify(out, null, 1) + "\n");
console.log(`wrote golden.json: ${out.messages.length} messages x ${LANGS.length} languages, ${out.states.length} states, ${out.families.length} family rows, ${out.cards.length} card rows, the city works rule`);
