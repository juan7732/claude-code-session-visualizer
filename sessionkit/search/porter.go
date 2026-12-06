package search

// porterStem stems a lowercased ASCII word with Martin Porter's 1980 algorithm,
// matching SQLite FTS5's "porter" tokenizer (`fts5_tokenize.c`) so coverage
// agrees with FTS5 on inflections ("failing migrations" ↔ "migration failed").
// Words shorter than three bytes or holding digits or non-ASCII bytes are
// returned unchanged, leaving ids, versions and hex prefixes exact.
func porterStem(w string) string {
	if len(w) <= 2 || len(w) > 40 {
		return w
	}
	for i := 0; i < len(w); i++ {
		if w[i] < 'a' || w[i] > 'z' {
			return w
		}
	}
	b := []byte(w)
	b = porterStep1a(b)
	b = porterStep1b(b)
	b = porterStep1c(b)
	b = porterStep2(b)
	b = porterStep3(b)
	b = porterStep4(b)
	b = porterStep5(b)
	return string(b)
}

func isPorterVowel(b []byte, i int) bool {
	switch b[i] {
	case 'a', 'e', 'i', 'o', 'u':
		return true
	case 'y':
		return i > 0 && !isPorterVowel(b, i-1)
	}
	return false
}

// porterMeasure counts VC sequences in stem ([C](VC){m}[V]).
func porterMeasure(b []byte) int {
	n := len(b)
	i := 0
	for i < n && !isPorterVowel(b, i) {
		i++
	}
	m := 0
	for i < n {
		for i < n && isPorterVowel(b, i) {
			i++
		}
		if i >= n {
			break
		}
		m++
		for i < n && !isPorterVowel(b, i) {
			i++
		}
	}
	return m
}

func porterHasVowel(b []byte) bool {
	for i := range b {
		if isPorterVowel(b, i) {
			return true
		}
	}
	return false
}

func porterDoubleConsonant(b []byte) bool {
	n := len(b)
	return n >= 2 && b[n-1] == b[n-2] && !isPorterVowel(b, n-1)
}

func porterCVC(b []byte) bool {
	n := len(b)
	if n < 3 || isPorterVowel(b, n-1) || !isPorterVowel(b, n-2) || isPorterVowel(b, n-3) {
		return false
	}
	switch b[n-1] {
	case 'w', 'x', 'y':
		return false
	}
	return true
}

func hasSuffixBytes(b []byte, suf string) bool {
	if len(b) < len(suf) {
		return false
	}
	start := len(b) - len(suf)
	for i := 0; i < len(suf); i++ {
		if b[start+i] != suf[i] {
			return false
		}
	}
	return true
}

func porterStep1a(b []byte) []byte {
	switch {
	case hasSuffixBytes(b, "sses"):
		return b[:len(b)-2]
	case hasSuffixBytes(b, "ies"):
		return b[:len(b)-2]
	case hasSuffixBytes(b, "ss"):
		return b
	case hasSuffixBytes(b, "s"):
		return b[:len(b)-1]
	}
	return b
}

func porterStep1b(b []byte) []byte {
	if hasSuffixBytes(b, "eed") {
		stem := b[:len(b)-3]
		if porterMeasure(stem) > 0 {
			return b[:len(b)-1]
		}
		return b
	}
	trimmed := false
	switch {
	case hasSuffixBytes(b, "ed"):
		if stem := b[:len(b)-2]; porterHasVowel(stem) {
			b = stem
			trimmed = true
		}
	case hasSuffixBytes(b, "ing"):
		if stem := b[:len(b)-3]; porterHasVowel(stem) {
			b = stem
			trimmed = true
		}
	}
	if !trimmed {
		return b
	}
	switch {
	case hasSuffixBytes(b, "at"), hasSuffixBytes(b, "bl"), hasSuffixBytes(b, "iz"):
		return append(b, 'e')
	case porterDoubleConsonant(b):
		switch b[len(b)-1] {
		case 'l', 's', 'z':
			return b
		}
		return b[:len(b)-1]
	case porterMeasure(b) == 1 && porterCVC(b):
		return append(b, 'e')
	}
	return b
}

func porterStep1c(b []byte) []byte {
	if hasSuffixBytes(b, "y") {
		if stem := b[:len(b)-1]; porterHasVowel(stem) {
			b[len(b)-1] = 'i'
		}
	}
	return b
}

var porterStep2Rules = [][2]string{
	{"ational", "ate"},
	{"tional", "tion"},
	{"enci", "ence"},
	{"anci", "ance"},
	{"izer", "ize"},
	{"abli", "able"},
	{"bli", "ble"},
	{"alli", "al"},
	{"entli", "ent"},
	{"eli", "e"},
	{"ousli", "ous"},
	{"ization", "ize"},
	{"ation", "ate"},
	{"ator", "ate"},
	{"alism", "al"},
	{"iveness", "ive"},
	{"fulness", "ful"},
	{"ousness", "ous"},
	{"aliti", "al"},
	{"iviti", "ive"},
	{"biliti", "ble"},
	{"logi", "log"},
}

func porterStep2(b []byte) []byte {
	for _, r := range porterStep2Rules {
		if hasSuffixBytes(b, r[0]) {
			stem := b[:len(b)-len(r[0])]
			if porterMeasure(stem) > 0 {
				return append(stem, r[1]...)
			}
			return b
		}
	}
	return b
}

var porterStep3Rules = [][2]string{
	{"icate", "ic"},
	{"ative", ""},
	{"alize", "al"},
	{"iciti", "ic"},
	{"ical", "ic"},
	{"ful", ""},
	{"ness", ""},
}

func porterStep3(b []byte) []byte {
	for _, r := range porterStep3Rules {
		if hasSuffixBytes(b, r[0]) {
			stem := b[:len(b)-len(r[0])]
			if porterMeasure(stem) > 0 {
				return append(stem, r[1]...)
			}
			return b
		}
	}
	return b
}

var porterStep4Suffixes = []string{
	"al", "ance", "ence", "er", "ic", "able", "ible", "ant",
	"ement", "ment", "ent", "ion", "ou", "ism", "ate", "iti",
	"ous", "ive", "ize",
}

func porterStep4(b []byte) []byte {
	for _, suf := range porterStep4Suffixes {
		if hasSuffixBytes(b, suf) {
			stem := b[:len(b)-len(suf)]
			if suf == "ion" {
				if len(stem) == 0 || (stem[len(stem)-1] != 's' && stem[len(stem)-1] != 't') {
					return b
				}
			}
			if porterMeasure(stem) > 1 {
				return stem
			}
			return b
		}
	}
	return b
}

func porterStep5(b []byte) []byte {
	if hasSuffixBytes(b, "e") {
		stem := b[:len(b)-1]
		m := porterMeasure(stem)
		if m > 1 || (m == 1 && !porterCVC(stem)) {
			b = stem
		}
	}
	if len(b) >= 2 && b[len(b)-1] == 'l' && porterDoubleConsonant(b) && porterMeasure(b) > 1 {
		b = b[:len(b)-1]
	}
	return b
}
