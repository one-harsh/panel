package adapter

import (
	"cmp"
	"os"
	"slices"
	"strings"
	"unicode"
)

const masked = "[masked]"

// The values of the variables an adapter is given may be its credential, so
// wherever one could surface in what Panel logs or prints, it is masked.
type masker struct{ values []string }

func newMasker(names []string) masker {
	var values []string
	for _, name := range names {
		value, _ := os.LookupEnv(name)
		// What an adapter prints is masked line by line, so a key of several
		// lines is masked by each of them.
		for _, form := range append(strings.Split(value, "\n"), value) {
			if form = strings.TrimSpace(form); form != "" {
				values = append(values, form)
			}
		}
	}
	// The longest first, so a value that holds another is masked whole.
	slices.SortFunc(values, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	return masker{values: slices.Compact(values)}
}

func (m masker) text(text string) string {
	for _, value := range m.values {
		text = strings.ReplaceAll(text, value, masked)
	}
	return text
}

func (m masker) err(err error) error {
	if err == nil {
		return nil
	}
	return maskedError{err: err, mask: m}
}

type maskedError struct {
	err  error
	mask masker
}

func (e maskedError) Error() string { return untrusted(e.mask.text(e.err.Error())) }
func (e maskedError) Unwrap() error { return e.err }

// What an adapter writes is untrusted text: nothing in it reaches a log or a
// terminal able to drive one, starts a line of its own, or reads other than it
// is.
func untrusted(text string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\r':
			return ' '
		case r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)):
			return unicode.ReplacementChar
		}
		return r
	}, strings.ToValidUTF8(text, string(unicode.ReplacementChar)))
}
