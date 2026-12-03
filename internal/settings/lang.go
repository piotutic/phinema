package settings

import (
	"fmt"
	"regexp"
	"strings"

	"golang.org/x/text/language"
)

// languageRules says which language tags a language setting takes: a
// language, optionally a script, optionally a region, each one known to the
// language database. Nothing else (variants, extensions) is taken.
type languageRules struct {
	// format says what a value looks like, for messages.
	format string
	// optional allows an empty value.
	optional bool
	// m49 also allows a UN M.49 region of three digits (es-419).
	m49 bool
	// shape, when set, must match the canonical tag in full.
	shape *regexp.Regexp
}

// trackLanguage is the rule for audio and subtitle languages.
func trackLanguage(format string) languageRules {
	return languageRules{format: format, optional: true, m49: true}
}

// tmdbLanguage is what TMDB takes: an ISO 639-1 language with an optional
// ISO 3166-1 country.
var tmdbLanguage = languageRules{
	format: "a language tag such as en-US or pt-BR",
	shape:  regexp.MustCompile(`^[a-z]{2}(-[A-Z]{2})?$`),
}

// notAssigned lists the two-letter codes the language database counts as
// countries that are not officially assigned in ISO 3166-1 today: reserved
// (AC, EZ, UK, UN…) and withdrawn (SU, YU, ZR…). Every other code it reports
// as a country is one of the 249 assigned ones, or XK: user-assigned, but
// in wide use for Kosovo (TMDB among others), so it is taken.
var notAssigned = map[string]bool{
	"AC": true, "AN": true, "BU": true, "CP": true, "CQ": true, "CS": true,
	"CT": true, "DD": true, "DG": true, "DY": true, "EA": true, "EZ": true,
	"FQ": true, "FX": true, "HV": true, "IC": true, "JT": true, "MI": true,
	"NH": true, "NQ": true, "NT": true, "PC": true, "PU": true, "PZ": true,
	"RH": true, "SU": true, "TA": true, "TP": true, "UK": true, "UN": true,
	"VD": true, "WK": true, "YD": true, "YU": true, "ZR": true,
}

// parse returns the canonical form of a tag (pt-br becomes pt-BR, deu de),
// or a message saying what is wrong with it.
func (r languageRules) parse(s string) (string, string) {
	s = strings.TrimSpace(s)
	if s == "" {
		if r.optional {
			return "", ""
		}
		return "", "must be " + r.format
	}
	bad := "must be " + r.format
	parts := strings.Split(s, "-")
	base, err := language.ParseBase(parts[0])
	if err != nil || len(parts[0]) > 3 || base.String() == "und" {
		return "", bad
	}
	tagParts := []any{base}
	rest := parts[1:]
	if len(rest) > 0 && len(rest[0]) == 4 {
		script, err := language.ParseScript(rest[0])
		if err != nil {
			return "", bad
		}
		tagParts = append(tagParts, script)
		rest = rest[1:]
	}
	if len(rest) > 0 {
		sub := rest[0]
		numeric := len(sub) == 3 && strings.Trim(sub, "0123456789") == ""
		if len(sub) != 2 && !numeric {
			return "", bad
		}
		region, err := language.ParseRegion(sub)
		// A two-letter region is an ISO 3166-1 country; three digits a
		// UN M.49 area, where the setting takes them.
		country := region.IsCountry() && !notAssigned[region.String()]
		known := err == nil && (country || numeric && r.m49 && region.IsGroup())
		if !known {
			if numeric && !r.m49 {
				return "", bad
			}
			return "", fmt.Sprintf("%q is not a country or region code", sub)
		}
		tagParts = append(tagParts, region)
		rest = rest[1:]
	}
	if len(rest) > 0 {
		return "", bad
	}
	tag, err := language.Compose(tagParts...)
	if err != nil {
		return "", bad
	}
	canonical := tag.String()
	if r.shape != nil && !r.shape.MatchString(canonical) {
		return "", bad
	}
	return canonical, ""
}

// repair keeps the language of a saved tag that is no longer accepted
// (pt-EN becomes pt), so the preference survives a stricter check.
func (r languageRules) repair(s string) (string, bool) {
	base, _, _ := strings.Cut(strings.TrimSpace(s), "-")
	v, msg := r.parse(base)
	return v, msg == "" && v != ""
}
