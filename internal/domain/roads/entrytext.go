package roads

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The words of one road entry, as a person may be shown them: the
// platform's one cleaning rule (cleanRoadEntryText) every road source's
// entry passes through before it is shown. Placeholders, internal ids,
// record numbers, the road operator's markers and planning codes, contact
// clauses and a whole repeat are never shown; a lost character is repaired
// where the word makes it certain (else the text is refused); a length is
// rounded to one decimal; a street word glued to its name is split again.
// The platform's patterns look around a match; Go's do not, so those
// rules are written out by hand below, each with the pattern it stands for.

// isJSSpace reports whether r is JavaScript's white space (\s).
func isJSSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}

// collapse folds every run of white space into one space.
func collapse(s string) string { return foldSpaces.ReplaceAllString(s, " ") }

// entrySeparator splits a text at the publisher's own separators, the
// whitespace after one taken lazily, so a segment a planning code emptied
// is a segment of its own (SEPARATOR).
var entrySeparator = regexp.MustCompile(js(`(\s+[-–—|]\s+?|\s*[:;,]\s+?|\s*\|\s*)`))

// splitKeep is the platform's text.split(SEPARATOR): the segments with the
// separators between them, segments at the even indexes.
func splitKeep(text string) []string {
	var out []string
	at := 0
	for _, m := range entrySeparator.FindAllStringIndex(text, -1) {
		out = append(out, text[at:m[0]], text[m[0]:m[1]])
		at = m[1]
	}
	return append(out, text[at:])
}

// roadEntryPlaceholders is the closed list of the values a publisher writes
// into an empty field, lower-cased (ROAD_ENTRY_PLACEHOLDERS).
var roadEntryPlaceholders = map[string]bool{
	"null": true, "undefined": true, "nil": true, "none": true, "n/a": true, "na": true, "k.a.": true, "k. a.": true,
	"entfällt": true, "entfaellt": true, "keine": true, "keiner": true, "keines": true, "kein": true,
	"-": true, "--": true, "–": true, "—": true, "?": true, ".": true, "g": true,
	"strecke": true, "stretch": true, "genehmigungszeitraum": true, "zeitraum": true,
}

// IsRoadEntryPlaceholder reports whether one segment is a placeholder of
// the closed list.
func IsRoadEntryPlaceholder(segment string) bool {
	return roadEntryPlaceholders[strings.ToLower(jsTrim(segment))]
}

var (
	roadNumberToken   = regexp.MustCompile(`^(?:A|B|L|K|S|St|E)\d{1,4}[A-Za-z]?$`)
	dateSpan          = regexp.MustCompile(`^\d{1,2}\.\d{1,2}\.(?:\d{2,4})?(?:-\d{1,2}\.\d{1,2}\.(?:\d{2,4})?)?$`)
	postcodeToken     = regexp.MustCompile(`^(?:D-)?\d{5}$`)
	hasLower          = regexp.MustCompile(`\p{Ll}`)
	hasDigitOrScore   = regexp.MustCompile(`[\d_]`)
	recordChars       = regexp.MustCompile(`^[\p{Lu}\p{N}_;,.` + jsSpace + `/#:-]+$`)
	trailingRemark    = regexp.MustCompile(`[` + jsSpace + `]*\([^()]*\)$`)
	underscoreIdent   = regexp.MustCompile(`^[\p{L}\p{N}.-]+(?:_[\p{L}\p{N}.-]+)+$`)
	internalIDToken   = regexp.MustCompile(`^[\p{L}\p{N}]+(?:_[\p{L}\p{N}.]+)+$`)
	internalIDPrefix  = regexp.MustCompile(`^(?:STR|ID|OBJ|BST|BAU|EVT|SIT)_`)
	twoLower          = regexp.MustCompile(`\p{Ll}{2,}`)
	lostCharacter     = regexp.MustCompile(`\p{L}\?\p{L}`)
	repairStrasse     = regexp.MustCompile(`([Ss])tra[�?]e`)
	repairGrosse      = regexp.MustCompile(`([Gg])ro[�?]e`)
	repairSchloss     = regexp.MustCompile(`([Ss])chlo[�?]`)
	markerSegment     = regexp.MustCompile(js(`^(?:Lage-\d+|AlD\s+\d+)$`))
	adjectiveEnding   = regexp.MustCompile(`(?:er|e|es|en)$`)
	contactAddress    = regexp.MustCompile(js(`(?:https?://|www\.)\S+|[\p{L}\p{N}._%+-]+@[\p{L}\p{N}.-]+\.\p{L}{2,}`))
	contactTrailing   = regexp.MustCompile(`[` + jsSpace + `,;:\-–—(/]+$`)
	kmLength          = regexp.MustCompile(js(`(\d+)[,.](\d+)\s?km\b`))
	digitRune         = regexp.MustCompile(`\d`)
	planningDraft     = regexp.MustCompile(js(`(^|\s)xx_\s*`))
	planningInternal  = regexp.MustCompile(js(`(^|\s)__\(`))
	planningRampCore  = regexp.MustCompile(js(`\bRampe\s+\p{Lu}\s*(?:→|-+>)\s*\p{Lu}`))
	planningPhaseCore = anchoredOf(js(`(?:BP\s*|Bauphase\s+)\d+[a-z]?(?:\.\d+)?(?:\s+und\s+\d+[a-z]?(?:\.\d+)?)?`))
	bastMarkerCore    = anchoredOf(js(`__\p{L}+(?:\s+\d+(?:[.,]\d+)*)?`))
	directionCodeCore = anchoredOf(js(`FR\s+\p{Lu}{1,3}`))
	contactClauseCore = regexp.MustCompile(js(`(?:(?:Auftraggeber(?:in)?|Auftragnehmer(?:in)?|Ausführende[rs]?\s+(?:Firma|Unternehmen)|Ausführung|Unternehmer(?:in)?|Bauleitung(?:\s+[\p{Lu}\p{N}][\p{L}\p{N}.-]*)?|Verantwortliche\s+Person(?:en)?|Kontakt|Tel\.?|Telefon)\s*:|Baustellen-?[Hh]otline)`))
)

// isRecordIDName is the platform's isRecordIdName: a name that is a
// record's id, not a place's (no lower-case letter, a digit or an
// underscore, only id characters), or one token of parts joined by
// underscores with a digit in it, a bracketed remark after it at most.
func isRecordIDName(name string) bool {
	t := jsTrim(name)
	if t == "" {
		return false
	}
	if !hasLower.MatchString(t) && hasDigitOrScore.MatchString(t) && recordChars.MatchString(t) {
		return true
	}
	head := trailingRemark.ReplaceAllString(t, "")
	return underscoreIdent.MatchString(head) && digitRune.MatchString(head)
}

// IsRoadEntryRecordNumber reports whether a segment is a publisher's
// record number: a record id, one token, five digits or more, and neither
// a run of road numbers joined by "/", a bare postcode nor a date span.
func IsRoadEntryRecordNumber(segment string) bool {
	t := jsTrim(segment)
	if strings.IndexFunc(t, isJSSpace) >= 0 || !isRecordIDName(t) || len(digitRune.FindAllString(t, -1)) < 5 {
		return false
	}
	if postcodeToken.MatchString(t) || dateSpan.MatchString(t) {
		return false
	}
	for _, part := range strings.Split(t, "/") {
		if !roadNumberToken.MatchString(part) {
			return true
		}
	}
	return false
}

// internalID reads the words out of an internal id ("STR_Einbahnstraße_
// Bischofsweg" is "Einbahnstraße Bischofsweg"); ok false when the token is
// no id, words "" when the id has none.
func internalID(token string) (words string, ok bool) {
	if !internalIDToken.MatchString(token) {
		return "", false
	}
	var kept []string
	for _, w := range strings.Split(internalIDPrefix.ReplaceAllString(token, ""), "_") {
		if twoLower.MatchString(w) {
			kept = append(kept, w)
		}
	}
	return strings.Join(kept, " "), true
}

// repairReplacement repairs a lost character where the word makes it
// certain; ok false when one is left that cannot be repaired.
func repairReplacement(text string) (string, bool) {
	r := repairStrasse.ReplaceAllString(text, "${1}traße")
	r = repairGrosse.ReplaceAllString(r, "${1}roße")
	r = repairSchloss.ReplaceAllString(r, "${1}chloß")
	if strings.ContainsRune(r, '�') || lostCharacter.MatchString(r) {
		return "", false
	}
	return r, true
}

// streetWords are the street words German writes as the last part of a
// street name, in the platform's order.
var streetWords = []string{"Straße", "Strasse", "Str.", "Weg", "Platz", "Allee", "Gasse", "Ring", "Damm", "Ufer", "Chaussee", "Brücke", "Markt", "Steig", "Pfad", "Graben", "Wall"}

// splitGlued splits a street word glued to the name before it: an
// adjective form stands apart ("Ingelheimer Straße"), a noun joins in lower
// case ("Bismarckstraße"). The platform's pattern
// (\p{L}*?)(\p{Ll})(word)(?=$|[^\p{L}]) is read left to right: a match
// starts where the letters before the word begin (not before the last
// match's end), the word the first that follows a lower-case letter and
// stands before no letter.
func splitGlued(text string) string {
	var b strings.Builder
	done, runStart := 0, 0
	for i := 0; i < len(text); {
		r, n := utf8.DecodeRuneInString(text[i:])
		prev, _ := utf8.DecodeLastRuneInString(text[:i])
		if from := max(runStart, done); from < i && unicode.IsLower(prev) {
			if w := gluedWordAt(text, i); w != "" {
				left := text[from:i]
				b.WriteString(text[done:from])
				if adjectiveEnding.MatchString(left) {
					b.WriteString(left + " " + w)
				} else {
					b.WriteString(left + strings.ToLower(w))
				}
				done = i + len(w)
				i, runStart = done, done
				continue
			}
		}
		if !unicode.IsLetter(r) {
			runStart = i + n
		}
		i += n
	}
	b.WriteString(text[done:])
	return b.String()
}

// gluedWordAt is the first street word at i that stands before no letter.
func gluedWordAt(text string, i int) string {
	for _, w := range streetWords {
		if !strings.HasPrefix(text[i:], w) {
			continue
		}
		if next, _ := utf8.DecodeRuneInString(text[i+len(w):]); i+len(w) == len(text) || !unicode.IsLetter(next) {
			return w
		}
	}
	return ""
}

// anchored is a core pattern of replaceAfterSpace: whole (^…$) and as the
// longest prefix it can match (^…, leftmost-longest), which bounds the ends
// worth trying.
type anchored struct{ whole, prefix *regexp.Regexp }

func anchoredOf(core string) anchored {
	prefix := regexp.MustCompile(`^(?:` + core + `)`)
	prefix.Longest()
	return anchored{whole: regexp.MustCompile(`^(?:` + core + `)$`), prefix: prefix}
}

// replaceAfterSpace is the platform's global replace of a pattern
// (^|\s)CORE followed by a look-ahead: each match starts at the text's
// start or at a white space, core is anchored (^…$) and its longest end
// that satisfies ahead (the rest after it) is taken; with keep the space
// stays, else the match is replaced by one space. The search goes on after
// the match. An end is tried only within the longest prefix core matches
// there, none where it matches none: a long text with many spaces costs
// one cheap prefix test per space, never a regexp per space and end (a
// text of a thousand times was quadratic, #105).
func replaceAfterSpace(text string, core anchored, ahead func(rest string) bool, keep bool) string {
	longest := func(from int) int {
		m := core.prefix.FindStringIndex(text[from:])
		if m == nil {
			return -1
		}
		for e := from + m[1]; e > from; e-- {
			if (e == len(text) || utf8.RuneStart(text[e])) && core.whole.MatchString(text[from:e]) && ahead(text[e:]) {
				return e
			}
		}
		return -1
	}
	var b strings.Builder
	done := 0
	for s := 0; s < len(text); {
		r, n := utf8.DecodeRuneInString(text[s:])
		from, end := 0, -1
		if s == 0 {
			end = longest(0)
		}
		if end < 0 && isJSSpace(r) {
			from = s + n
			end = longest(from)
		}
		if end < 0 {
			s += n
			continue
		}
		b.WriteString(text[done:s])
		if keep {
			b.WriteString(text[s:from])
		} else {
			b.WriteString(" ")
		}
		done, s = end, end
	}
	b.WriteString(text[done:])
	return b.String()
}

// aheadSpaceOrEnd is the look-ahead (?=\s|$).
func aheadSpaceOrEnd(rest string) bool {
	r, _ := utf8.DecodeRuneInString(rest)
	return rest == "" || isJSSpace(r)
}

// aheadDirectionEnd is the look-ahead (?=\s|$|[,;)]).
func aheadDirectionEnd(rest string) bool {
	return aheadSpaceOrEnd(rest) || strings.ContainsAny(rest[:1], ",;)")
}

// aheadNoPhaseTail is the negative look-ahead (?![\p{L}\p{N}.]|\s*:): no
// letter, digit or point follows, nor a colon after any white space.
func aheadNoPhaseTail(rest string) bool {
	r, _ := utf8.DecodeRuneInString(rest)
	if rest != "" && (unicode.IsLetter(r) || unicode.IsNumber(r) || r == '.') {
		return false
	}
	return !strings.HasPrefix(strings.TrimLeftFunc(rest, isJSSpace), ":")
}

// aheadNoLetterOrDigit is the negative look-ahead (?![\p{L}\p{N}]).
func aheadNoLetterOrDigit(rest string) bool {
	r, _ := utf8.DecodeRuneInString(rest)
	return rest == "" || !unicode.IsLetter(r) && !unicode.IsNumber(r)
}

// withoutPlanningCodes takes out the planning system's working-title codes
// (PLANNING_CODES, in their order): the draft marker "xx_", the internal
// marker before a bracketed road, a phase number ("BP 4.0", "Bauphase 1.0";
// a phase given its dates stays), a variant letter before a lane layout
// and a ramp's drawing letters.
func withoutPlanningCodes(segment string) string {
	out := planningDraft.ReplaceAllString(segment, "${1}")
	out = planningInternal.ReplaceAllString(out, "${1}(")
	out = replaceAfterSpace(out, planningPhaseCore, aheadNoPhaseTail, true)
	out = withoutVariantLetters(out)
	var b strings.Builder
	done := 0
	for _, m := range planningRampCore.FindAllStringIndex(out, -1) {
		if !aheadNoLetterOrDigit(out[m[1]:]) {
			continue
		}
		b.WriteString(out[done:m[0]] + "Rampe")
		done = m[1]
	}
	b.WriteString(out[done:])
	return b.String()
}

var variantLetter = regexp.MustCompile(js(`(^|\s)\([a-z]\)\s+\d\+\d`))

// withoutVariantLetters drops "(c) " before a lane layout ("2+2"), the
// layout kept: (^|\s)\([a-z]\)\s+(?=\d\+\d).
func withoutVariantLetters(text string) string {
	return variantLetter.ReplaceAllStringFunc(text, func(m string) string {
		lead := ""
		if r, n := utf8.DecodeRuneInString(m); isJSSpace(r) {
			lead = m[:n]
		}
		return lead + m[len(m)-3:]
	})
}

// withoutMarkers takes the road operator's markers out of one segment: a
// marker token with its number ("__TB 001"), an abbreviated direction
// ("FR D"); a segment that is a layer marker or a job number is nothing.
func withoutMarkers(segment string) string {
	out := replaceAfterSpace(segment, bastMarkerCore, aheadSpaceOrEnd, false)
	out = replaceAfterSpace(out, directionCodeCore, aheadDirectionEnd, false)
	out = jsTrim(collapse(out))
	if markerSegment.MatchString(out) {
		return ""
	}
	return out
}

// RoundRoadEntryLengths rounds every "<n>,<dd> km" to one decimal in the
// language's style (a point in English, a comma otherwise); one under
// 0.1 km is said in metres, to ten metres; one that rounds to 0 m is left
// as published. A number with a digit, point or comma before it is no
// length ((?<![\d.,])).
func RoundRoadEntryLengths(text, language string) string {
	mark := ","
	if language == "en" {
		mark = "."
	}
	var b strings.Builder
	done := 0
	for p := 0; p < len(text); {
		m := kmLength.FindStringSubmatchIndex(text[p:])
		if m == nil {
			break
		}
		s, e := p+m[0], p+m[1]
		if s > 0 && strings.ContainsRune("0123456789.,", rune(text[s-1])) {
			p = s + 1
			continue
		}
		km, _ := strconv.ParseFloat(text[p+m[2]:p+m[3]]+"."+text[p+m[4]:p+m[5]], 64)
		var with string
		if km < 0.1 {
			metres := jsRound(km*1000/10) * 10
			if metres == 0 {
				p = e
				continue
			}
			with = strconv.Itoa(metres) + " m"
		} else {
			with = strings.Replace(toFixed1(km), ".", mark, 1) + " km"
		}
		b.WriteString(text[done:s] + with)
		done, p = e, e
	}
	b.WriteString(text[done:])
	return b.String()
}

// jsRound is JavaScript's Math.round of a non-negative value.
func jsRound(v float64) int { return int(math.Floor(v + 0.5)) }

// toFixed1 is JavaScript's toFixed(1) of a non-negative value: the exact
// value rounded to one decimal, a tie to the larger.
func toFixed1(v float64) string {
	exact := strconv.FormatFloat(v, 'f', 80, 64)
	dot := strings.IndexByte(exact, '.')
	tenths, _ := strconv.ParseInt(exact[:dot]+exact[dot+1:dot+2], 10, 64)
	if exact[dot+2] >= '5' {
		tenths++
	}
	return strconv.FormatInt(tenths/10, 10) + "." + strconv.FormatInt(tenths%10, 10)
}

// contactClauseAt is the first contact clause that starts the text or
// follows a white space or one of .,;:(-–— ((?<=[\s.,;:(\-–—])); -1 when
// none.
func contactClauseAt(text string) int {
	for p := 0; p < len(text); {
		m := contactClauseCore.FindStringIndex(text[p:])
		if m == nil {
			return -1
		}
		s := p + m[0]
		prev, _ := utf8.DecodeLastRuneInString(text[:s])
		if s == 0 || isJSSpace(prev) || strings.ContainsRune(".,;:(-–—", prev) {
			return s
		}
		_, n := utf8.DecodeRuneInString(text[s:])
		p = s + n
	}
	return -1
}

// WithoutContactClauses is the words before the first contact clause
// (who builds and whom to call), without any e-mail or web address.
func WithoutContactClauses(text string) string {
	head := text
	if at := contactClauseAt(text); at >= 0 {
		head = text[:at]
	}
	head = collapse(contactAddress.ReplaceAllString(head, " "))
	return jsTrim(contactTrailing.ReplaceAllString(head, ""))
}

// WithoutRepeat says once a text whose segments are one block written two
// or more times over, with that block's own separators; any other text is
// unchanged.
func WithoutRepeat(text string) string {
	parts := splitKeep(text)
	var segs []string
	for i := 0; i < len(parts); i += 2 {
		segs = append(segs, jsTrim(collapse(parts[i])))
	}
	n := len(segs)
	for p := 1; p <= n/2; p++ {
		if n%p != 0 {
			continue
		}
		same := true
		for i, s := range segs {
			if s != segs[i%p] {
				same = false
				break
			}
		}
		if same {
			return jsTrim(strings.Join(parts[:2*p-1], ""))
		}
	}
	return text
}

// CleanRoadEntryText is the cleaned words of one entry, nil when nothing
// of it is content; language decides the decimal mark of a length. Codes
// that would leave no word leave the text as published. It changes no
// publisher's word: a raw exchange-format code stays as published here,
// for the families whose terms forbid any change to their words keep them
// word for word (the data terms are law); an answer takes its codes out
// family by family (features' withoutCodes), a note to be translated in
// noteText.
func CleanRoadEntryText(text *string, language string) *string {
	return entryText(text, language, false)
}

// noteText is an entry's words to be translated (NoteOf, a row's section
// and place): CleanRoadEntryText with each raw exchange-format code read
// as its glossary term's German word, or taken out when it has none
// (withoutRawCodes, #105 B3). Only the words of a family that may be
// translated are ever planned, so no other family's words are changed.
func noteText(text *string) *string { return entryText(text, "", true) }

func entryText(text *string, language string, scrub bool) *string {
	if out := cleanEntry(text, language, true, scrub); out != nil {
		return out
	}
	return cleanEntry(text, language, false, scrub)
}

func cleanEntry(text *string, language string, codes, scrub bool) *string {
	if text == nil {
		return nil
	}
	repaired, ok := repairReplacement(WithoutContactClauses(jsTrim(collapse(*text))))
	if !ok || repaired == "" {
		return nil
	}
	if codes {
		repaired = withoutPlanningCodes(repaired)
	}
	parts := splitKeep(repaired)
	var kept []string
	for i := 0; i < len(parts); i += 2 {
		seg := withoutMarkers(jsTrim(parts[i]))
		if words, id := internalID(seg); id {
			seg = words
		}
		if scrub {
			seg = jsTrim(collapse(withoutRawCodes(seg)))
		}
		if seg == "" || IsRoadEntryPlaceholder(seg) || IsRoadEntryRecordNumber(seg) {
			continue
		}
		if len(kept) > 0 {
			kept = append(kept, parts[i-1])
		}
		kept = append(kept, splitGlued(seg))
	}
	out := WithoutRepeat(jsTrim(collapse(strings.Join(kept, ""))))
	if out == "" {
		return nil
	}
	out = RoundRoadEntryLengths(out, language)
	return &out
}
