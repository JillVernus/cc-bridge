package database

import (
	"strings"
	"testing"

	"github.com/lib/pq"
)

// TestMaskConnStringHidesWhatPQUnderstandsAsPassword checks the mask against the
// parser that actually consumes these strings.
//
// Hand-written cases only cover the separators and quoting rules that the person
// writing them thought of, and this mask has now been wrong twice for exactly
// that reason: once for a backslash-escaped space, once for a separator that
// unicode.IsSpace accepts but the regexp \s class does not. Asking lib/pq what
// the password is, and failing whenever the masked output still contains it,
// turns the invariant into something the next edit cannot quietly break.
//
// Known gaps, checked by one-off fuzzing during review rather than by this
// matrix: the suffix is always joined with a plain space, the password field's
// own "=" is never surrounded by separators, and no separator ever falls inside a
// prefix's key/value pair. Extend the generator if any of those starts to matter;
// do not read this test as exhaustive over lib/pq's grammar.
func TestMaskConnStringHidesWhatPQUnderstandsAsPassword(t *testing.T) {
	// Every separator lib/pq treats as a field boundary, plus the ASCII ones the
	// regexp class happened to cover.
	separators := []string{" ", "\t", "\n", "\r\n", "\v", "\f", "\u00a0", "\u0085", "\u2003", "  ", "\u2028"}

	// Prefixes exercise a field after a plain field, after a quoted field with no
	// separator, and after a value that itself contains "password=". The bare
	// form (a field that starts the string) is generated separately, so there is
	// deliberately no "" entry here: an empty prefix would generate the same
	// strings as the bare form while making the derived count disagree with the
	// loop.
	prefixes := []string{
		"host=127.0.0.1",
		"user=u",
		"application_name='password='",
		"application_name='x'",
		"user='u'",
		"dbname=cc",
	}

	// Unquoted, single-quoted, and the backslash escapes lib/pq honours.
	passwords := []string{
		"S3cr3t",
		"'S3cr3t'",
		`S3\ cr3t`,
		`'S3\'cr3t'`,
		`S3\\cr3t`,
	}

	suffixes := []string{"", " user=u", " host=h", " sslmode=require"}

	generated := 0
	checked := 0
	var firstSkip string
	var firstSkipErr error
	haveSkip := false
	// check masks dsn and fails if the password lib/pq reads from it survives.
	check := func(dsn string) {
		generated++

		// Skip strings lib/pq rejects: the mask only promises to hide what a
		// real connection would have used.
		cfg, err := pq.NewConfig(dsn)
		if err != nil || cfg.Password == "" {
			if !haveSkip {
				haveSkip = true
				firstSkip, firstSkipErr = dsn, err
			}
			return
		}
		checked++

		if masked := maskConnString(dsn); strings.Contains(masked, cfg.Password) {
			t.Fatalf("masked connection string still contains the password lib/pq parsed\n"+
				"input:  %q\nmasked: %q\npassword: %q", dsn, masked, cfg.Password)
		}
	}

	for _, password := range passwords {
		for _, suffix := range suffixes {
			dsn := "password=" + password + suffix

			// The field can start the string, or follow a separator. The bare
			// form has no join to vary, so it is checked once and the
			// leading-whitespace form once per separator; the prefixes below each
			// supply the separator of a real join instead.
			check(dsn)
			for _, sep := range separators {
				check(sep + dsn)
			}
			for _, prefix := range prefixes {
				for _, sep := range separators {
					check(prefix + sep + dsn)
				}
			}
		}
	}

	// Every generated string should reach the assertion. The skip exists so the
	// test does not demand anything of a string lib/pq would refuse, but a string
	// lib/pq no longer accepts is worth seeing rather than silently shrinking the
	// matrix. Checked before the size assertion so a rejected string reports
	// itself instead of surfacing as an unexpected count.
	if checked != generated {
		t.Fatalf("only %d of %d generated connection strings reached the assertion; "+
			"lib/pq rejected the rest or read an empty password from them. "+
			"First skipped input: %q (err: %v)",
			checked, generated, firstSkip, firstSkipErr)
	}

	// The matrix is built from the slices above, so the expected size can be
	// derived instead of hard-coded: one bare form, one leading-separator form per
	// separator, and one joined form per prefix and separator. Comparing against
	// this catches a generator that loses a group, which `checked == generated`
	// alone cannot — both sides shrink together when a whole group stops being
	// emitted. Adding a prefix or a separator keeps the two in step; changing the
	// shape of the loop means re-deriving this.
	wantGenerated := len(passwords) * len(suffixes) *
		(1 + len(separators) + len(prefixes)*len(separators))
	if generated != wantGenerated {
		t.Fatalf("generated %d connection strings, want %d from the slices above; "+
			"the generator and the derived count disagree, so either a group was "+
			"added or removed, or the derivation no longer matches the loop",
			generated, wantGenerated)
	}
	t.Logf("checked %d connection strings against pq.NewConfig", checked)
}
