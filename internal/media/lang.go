package media

import "strings"

// languages maps the ways files name a language (ISO 639-1 and 639-2 codes,
// English names, a few native names) to its ISO 639-1 code.
var languages = map[string]string{}

func init() {
	for _, l := range [][]string{
		{"en", "eng", "english"},
		{"fr", "fre", "fra", "french", "français", "francais"},
		{"de", "ger", "deu", "german", "deutsch"},
		{"es", "spa", "spanish", "español", "espanol", "castellano"},
		{"it", "ita", "italian", "italiano"},
		{"pt", "por", "portuguese", "português", "portugues"},
		{"ru", "rus", "russian"},
		{"ja", "jpn", "japanese"},
		{"zh", "chi", "zho", "chinese"},
		{"ko", "kor", "korean"},
		{"ar", "ara", "arabic"},
		{"nl", "dut", "nld", "dutch", "nederlands"},
		{"sv", "swe", "swedish", "svenska"},
		{"no", "nor", "nob", "nno", "norwegian", "norsk"},
		{"da", "dan", "danish", "dansk"},
		{"fi", "fin", "finnish", "suomi"},
		{"pl", "pol", "polish", "polski"},
		{"cs", "cze", "ces", "czech"},
		{"sk", "slo", "slk", "slovak"},
		{"hu", "hun", "hungarian", "magyar"},
		{"ro", "rum", "ron", "romanian"},
		{"bg", "bul", "bulgarian"},
		{"el", "gre", "ell", "greek"},
		{"tr", "tur", "turkish"},
		{"he", "heb", "hebrew"},
		{"hi", "hin", "hindi"},
		{"th", "tha", "thai"},
		{"vi", "vie", "vietnamese"},
		{"id", "ind", "indonesian"},
		{"ms", "may", "msa", "malay"},
		{"uk", "ukr", "ukrainian"},
		{"hr", "hrv", "croatian", "hrvatski"},
		{"sr", "srp", "serbian"},
		{"sl", "slv", "slovenian", "slovene"},
		{"et", "est", "estonian"},
		{"lv", "lav", "latvian"},
		{"lt", "lit", "lithuanian"},
		{"fa", "per", "fas", "persian", "farsi"},
		{"is", "ice", "isl", "icelandic"},
		{"ca", "cat", "catalan"},
		{"eu", "baq", "eus", "basque"},
		{"gl", "glg", "galician"},
	} {
		for _, name := range l {
			languages[name] = l[0]
		}
	}
	// Common regional forms.
	languages["pob"] = "pt-BR"
	languages["brazilian"] = "pt-BR"
}

// Language turns a stream's language tag ("eng", "en", "pt-BR") into a BCP
// 47 tag ("en", "pt-BR"). Codes it does not know are kept as they are, since
// ISO 639 codes are valid BCP 47; it returns "" for tags meaning "unknown"
// and for anything that is not a code.
func Language(tag string) string {
	if code := knownLanguage(tag); code != "" {
		return code
	}
	t := strings.ToLower(strings.TrimSpace(tag))
	switch t {
	case "und", "unk", "mis", "mul", "zxx", "":
		return ""
	}
	if len(t) < 2 || len(t) > 3 {
		return ""
	}
	for _, c := range t {
		if c < 'a' || c > 'z' {
			return ""
		}
	}
	return t
}

// knownLanguage recognises a word from a file name as a language ("eng",
// "en", "pt-BR", "English") and returns its BCP 47 tag, or "".
func knownLanguage(word string) string {
	t := strings.ToLower(strings.TrimSpace(word))
	if code, ok := languages[t]; ok {
		return code
	}
	// A region: "pt-br", "pt_BR", "en-us".
	if base, region, ok := strings.Cut(strings.ReplaceAll(t, "_", "-"), "-"); ok && len(region) == 2 {
		if code, ok := languages[base]; ok && !strings.Contains(code, "-") {
			return code + "-" + strings.ToUpper(region)
		}
	}
	return ""
}
