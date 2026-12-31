// Package contact holds the one rule for contact details in an answer: the
// number of a place, never one of a person's mobile and never an e-mail
// address, whatever field of a source they stand in.
package contact

import (
	"regexp"
	"strings"
	"unicode"
)

var (
	trunk = regexp.MustCompile(`^(?:\+|00)49`)
	other = regexp.MustCompile(`[^\d+]`)
	// one is a text that is a number and nothing else.
	one = regexp.MustCompile(`^\s*(?:\+|\(?0)[\d\s()/.\-]*\d\s*$`)
	// mobiles is a mobile number anywhere in a text, whatever stands before
	// it: the trunk 0 or the country's code, with or without its + or 00, then
	// 15, 16 or 17 and seven digits more. No dot parts the 1 from the digit
	// after it, so a date ("01.7.2026") is none.
	mobiles = regexp.MustCompile(`(?:^|\D)(?:(?:\+|00)?[\s(]*49[\s()/.\-]*(?:0[\s()/.\-]*)?|0[\s()/.\-]*)1[\s\-]?[567](?:[\s()/.\-]*\d){7}`)
	web     = regexp.MustCompile(`^https?://\S+$`)
	email   = regexp.MustCompile(`(?i)[^\s@]+(?:@|\s*[(\[]at[)\]]\s*)[^\s@]+\.[a-z]{2,}`)
)

// plain is a text as the checks read it: every space of Unicode is a plain one,
// every dash and further sign of mathematics (the minus) a plain hyphen, and
// what is not seen (a soft hyphen, a space of no width) is left out.
func plain(text string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r) || unicode.Is(unicode.Z, r):
			return ' '
		case unicode.Is(unicode.Pd, r) || r > unicode.MaxASCII && unicode.Is(unicode.Sm, r):
			return '-'
		case unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, text)
}

// national is a German number from its area code on, without the 0 in front;
// ok is false for a number that names no area code or another country's.
func national(number string) (code string, ok bool) {
	n := trunk.ReplaceAllString(other.ReplaceAllString(strings.ReplaceAll(number, "(0)", ""), ""), "0")
	if len(n) < 5 || n[0] != '0' || n[1] == '0' {
		return "", false
	}
	return n[1:], true
}

// mobile is whether a national number is a mobile's: the ranges 015, 016 and
// 017 of the numbering plan.
func mobile(code string) bool {
	return code[0] == '1' && code[1] >= '5' && code[1] <= '7'
}

// nationalDigits is the most a German number has from its area code on; two
// numbers in one text have more.
const nationalDigits = 12

// Phone is the published number as written; nil when there is none, when the
// text is not exactly one number, when it is a mobile's, or when its own prefix
// does not say that it is not.
func Phone(number *string) *string {
	if number == nil {
		return nil
	}
	n := plain(*number)
	if !one.MatchString(n) || mobiles.MatchString(n) {
		return nil
	}
	if code, ok := national(n); !ok || mobile(code) || len(code) > nationalDigits {
		return nil
	}
	return number
}

// Text is a published text as written; nil when there is none, or when it
// holds a mobile number or an e-mail address.
func Text(text *string) *string {
	if text == nil {
		return nil
	}
	if t := plain(*text); strings.TrimSpace(t) == "" || email.MatchString(t) || mobiles.MatchString(t) {
		return nil
	}
	return text
}

// Web is a published web address as written; nil when there is none, when it is
// anything else than a page's (mailto:, tel:, a bare name), or when it holds a
// mobile number or an e-mail address.
func Web(address *string) *string {
	if address == nil || !web.MatchString(*address) {
		return nil
	}
	return Text(address)
}
