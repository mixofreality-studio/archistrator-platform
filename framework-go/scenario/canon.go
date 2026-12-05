package scenario

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Normalize folds a component id to the comparison key shared by contract
// keys (camelCase) and slot-5 ids (kebab-case): lower-case, non-alphanumerics removed.
func Normalize(id string) string {
	if s, ok := normalizeASCII(id); ok {
		return s
	}
	var b strings.Builder
	for _, r := range strings.ToLower(id) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// normalizeASCII is Normalize of an all-ASCII id, byte by byte: for ASCII, ToLower lowers exactly A-Z
// and IsLetter/IsDigit keep exactly [a-z0-9]. An id already in that form is returned as is. False for an
// id with a non-ASCII byte, which Normalize folds rune by rune.
func normalizeASCII(id string) (string, bool) {
	clean := true
	for i := 0; i < len(id); i++ {
		if id[i] >= utf8.RuneSelf {
			return "", false
		}
		clean = clean && isLowerAlnum(id[i])
	}
	if clean {
		return id, true
	}
	b := make([]byte, 0, len(id))
	for i := 0; i < len(id); i++ {
		if c := id[i]; isLowerAlnum(c) {
			b = append(b, c)
		} else if 'A' <= c && c <= 'Z' {
			b = append(b, c+('a'-'A'))
		}
	}
	return string(b), true
}

// isLowerAlnum: c is an ASCII lower-case letter or digit, a byte Normalize keeps as is.
func isLowerAlnum(c byte) bool { return 'a' <= c && c <= 'z' || '0' <= c && c <= '9' }

// CanonicalJSON encodes scenarios deterministically (sorted by ID, no HTML escaping, "\n"-terminated).
func CanonicalJSON(s []Scenario) ([]byte, error) {
	cp := make([]Scenario, len(s))
	copy(cp, s)
	sort.SliceStable(cp, func(i, j int) bool { return cp[i].ID < cp[j].ID })
	for i := range cp {
		cp[i] = withNonNilSlices(cp[i])
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(cp); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Fingerprint is sha256 of CanonicalJSON, hex.
func Fingerprint(s []Scenario) (string, error) {
	b, err := CanonicalJSON(s)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// withNonNilSlices makes nil and empty slices encode identically ("[]").
// It never writes through to the caller's scenario: the stimuli slice is
// copied before its replies are normalized.
func withNonNilSlices(s Scenario) Scenario {
	if s.Path == nil {
		s.Path = []string{}
	}
	if s.Guards == nil {
		s.Guards = []Guard{}
	}
	stimuli := make([]Stimulus, len(s.Stimuli))
	copy(stimuli, s.Stimuli)
	for i := range stimuli {
		if stimuli[i].Replies == nil {
			stimuli[i].Replies = []Reply{}
		}
	}
	s.Stimuli = stimuli
	return s
}
