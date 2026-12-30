// Package contact holds the one rule for contact details in an answer: the
// number of a place, never one of a person's mobile and never an e-mail
// address, whatever field of a source they stand in.
package contact

import (
	"regexp"
	"strings"
)

var (
	digits = regexp.MustCompile(`\d`)
	trunk  = regexp.MustCompile(`^(?:\+|00)49`)
	other  = regexp.MustCompile(`[^\d+]`)
	// numbers are what may be a telephone number in a text.
	numbers = regexp.MustCompile(`(?:\+|\b0)[\d\s()/.\-]{6,}\d`)
	email   = regexp.MustCompile(`(?i)[^\s@]+(?:@|\s*[(\[]at[)\]]\s*)[^\s@]+\.[a-z]{2,}`)
)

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

// Phone is the published number as written; nil when there is none, when it is
// a mobile's, or when its own prefix does not say that it is not.
func Phone(number *string) *string {
	if number == nil {
		return nil
	}
	if code, ok := national(*number); !ok || mobile(code) {
		return nil
	}
	return number
}

// Text is a published text as written; nil when there is none, or when it
// holds a mobile number or an e-mail address.
func Text(text *string) *string {
	if text == nil || strings.TrimSpace(*text) == "" || email.MatchString(*text) {
		return nil
	}
	for _, n := range numbers.FindAllString(*text, -1) {
		// a mobile number has nine digits at least; a date has fewer
		if code, ok := national(n); ok && mobile(code) && len(digits.FindAllString(code, -1)) >= 9 {
			return nil
		}
	}
	return text
}
