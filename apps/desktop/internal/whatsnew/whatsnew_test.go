package whatsnew

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"os"
	"slices"
	"strings"
	"testing"
)

// good is two releases that keep every rule, for a test to break one of.
func good() []Version {
	return []Version{
		{
			Version: "0.3.0", Date: "2027-01-15",
			En: Lines{New: []string{"A knocking sound."}, Better: []string{}, Fixed: []string{"It stops ringing."}},
			Sw: Lines{New: []string{"Sauti ya kubisha hodi."}, Better: []string{}, Fixed: []string{"Inaacha kuita."}},
		},
		{
			Version: "0.2.0", Date: "2026-12-23",
			En: Lines{New: []string{"A new name."}},
			Sw: Lines{New: []string{"Jina jipya."}},
		},
	}
}

func encoded(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// refused fails unless err says why, in the words expected: a rule that is
// refused for some other reason is a rule nobody checks.
func refused(t *testing.T, err error, why string) {
	t.Helper()
	if err == nil {
		t.Fatalf("it was accepted, want a refusal saying %q", why)
	}
	if !strings.Contains(err.Error(), why) {
		t.Fatalf("refused with %q, want it to say %q", err, why)
	}
}

func TestEachRuleIsRefusedByName(t *testing.T) {
	// Both languages, so that only the rule being tested is broken.
	both := func(v *Version, lines ...string) { v.En.New, v.Sw.New = lines, lines }

	for _, c := range []struct {
		name  string
		spoil func(all []Version)
		why   string
	}{
		{"a leading v", func(a []Version) { a[0].Version = "v0.3.0" }, "not a plain version"},
		{"two numbers", func(a []Version) { a[0].Version = "0.3" }, "not a plain version"},
		{"a test version", func(a []Version) { a[0].Version = "0.3.0-dev" }, "not a plain version"},
		{"a leading zero", func(a []Version) { a[0].Version = "0.03.0" }, "not a plain version"},
		{"a line break after it", func(a []Version) { a[0].Version = "0.3.0\n" }, "not a plain version"},
		{"the same version twice", func(a []Version) { a[1].Version = "0.3.0" }, "there twice"},
		{"oldest first", func(a []Version) { a[0].Version = "0.1.0" }, "newest first"},
		{"falling as text but not as numbers", func(a []Version) { a[0].Version, a[1].Version = "0.9.0", "0.10.0" }, "newest first"},
		{"no date", func(a []Version) { a[0].Date = "" }, "not a date"},
		{"a day that never was", func(a []Version) { a[0].Date = "2027-02-30" }, "not a date"},
		{"a new line in one language only", func(a []Version) { a[0].Sw.New = nil }, `"new" has 1 lines in English and 0 in Swahili`},
		{"a better line in one language only", func(a []Version) { a[0].Sw.Better = []string{"x"} }, `"better" has 0 lines in English and 1 in Swahili`},
		{"a fixed line in one language only", func(a []Version) { a[0].En.Fixed = nil }, `"fixed" has 0 lines in English and 1 in Swahili`},
		{"no lines at all", func(a []Version) { a[1].En, a[1].Sw = Lines{}, Lines{} }, "0.2.0 has no lines"},
		{"an empty line", func(a []Version) { both(&a[0], "") }, "a line is empty"},
		{"only spaces", func(a []Version) { both(&a[0], "  ") }, "a line is empty"},
		{"a line too long", func(a []Version) { both(&a[0], strings.Repeat("é", 201)) }, "longer than 200"},
		{"a line break", func(a []Version) { both(&a[0], "one\ntwo") }, "line break"},
		{"a carriage return", func(a []Version) { both(&a[0], "one\rtwo") }, "line break"},
		{"a line separator", func(a []Version) { both(&a[0], "one\u2028two") }, "line break"},
		{"a tag", func(a []Version) { both(&a[0], "a <b>bold</b> claim") }, `may not have "<"`},
		{"a bad line in Swahili only", func(a []Version) { a[0].Sw.Fixed = []string{"<i>"} }, `may not have "<"`},
		{"too many lines", func(a []Version) { both(&a[0], slices.Repeat([]string{"x"}, 13)...) }, "more than 12"},
	} {
		t.Run(c.name, func(t *testing.T) {
			all := good()
			c.spoil(all)
			_, err := Parse(encoded(t, all))
			refused(t, err, c.why)
		})
	}

	t.Run("nothing in it", func(t *testing.T) {
		_, err := Parse([]byte("[]"))
		refused(t, err, "no versions")
	})
	t.Run("not a list", func(t *testing.T) {
		_, err := Parse([]byte("<html>"))
		refused(t, err, "cannot be read")
	})
	// A misspelt group would otherwise be dropped, in both languages alike, and
	// the release would go out without its lines.
	t.Run("a misspelt group", func(t *testing.T) {
		_, err := Parse(bytes.ReplaceAll(encoded(t, good()), []byte(`"fixed"`), []byte(`"fixd"`)))
		refused(t, err, `unknown object member name "fixd"`)
	})
	// Go reads this one all the same, and nothing else that reads the file does.
	t.Run("a group with a capital", func(t *testing.T) {
		words := bytes.ReplaceAll(encoded(t, good()), []byte(`"fixed"`), []byte(`"Fixed"`))
		_, err := Parse(words)
		refused(t, err, `unknown object member name "Fixed"`)
		key, public := newKey(t)
		_, err = Sign(words, key)
		refused(t, err, `unknown object member name "Fixed"`)
		if _, err := Open(signedByHand(t, string(words), "baraza whats-new v1\n"+string(words), key), public); err != nil {
			t.Errorf("one already published does not open: %v", err)
		}
	})
	t.Run("a misspelt field", func(t *testing.T) {
		_, err := Parse(bytes.Replace(encoded(t, good()), []byte(`"sw"`), []byte(`"sv"`), 1))
		refused(t, err, `unknown object member name "sv"`)
	})
	t.Run("more after the list", func(t *testing.T) {
		_, err := Parse(append(encoded(t, good()), "[]"...))
		refused(t, err, "after top-level value")
	})
	t.Run("not text", func(t *testing.T) {
		_, err := Parse(bytes.Replace(encoded(t, good()), []byte("name"), []byte("n\xffme"), 1))
		refused(t, err, "not UTF-8")
	})
}

func TestTheLongestAndMostThatIsAllowed(t *testing.T) {
	all := good()
	// Characters, not bytes: these are two bytes each.
	lines := slices.Repeat([]string{strings.Repeat("é", 200)}, 12)
	all[0].En.New, all[0].Sw.New = lines, lines
	got, err := Parse(encoded(t, all))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !slices.Equal(got[0].Sw.New, lines) || got[1].En.New[0] != "A new name." {
		t.Errorf("what was read is not what was written: %+v", got)
	}
}

func newKey(t *testing.T) (ed25519.PrivateKey, []byte) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	return private, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
}

// signedByHand is what Sign writes, without its checks: over exactly the bytes
// given, so a test can sign the wrong ones.
func signedByHand(t *testing.T, words string, signed string, key ed25519.PrivateKey) []byte {
	t.Helper()
	return encoded(t, map[string]string{
		"words":     words,
		"signature": base64.StdEncoding.EncodeToString(ed25519.Sign(key, []byte(signed))),
	})
}

func TestASignedFileOpens(t *testing.T) {
	key, public := newKey(t)
	words := encoded(t, good())
	published, err := Sign(words, key)
	if err != nil {
		t.Fatal(err)
	}
	all, err := Open(published, public)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || all[0].Version != "0.3.0" || all[0].Sw.New[0] != "Sauti ya kubisha hodi." {
		t.Errorf("opened as %+v", all)
	}

	// The format itself, spelled out: a client already installed holds the
	// release to it, whatever Sign and Open later agree on between them.
	if want := signedByHand(t, string(words), "baraza whats-new v1\n"+string(words), key); !sameJSON(t, published, want) {
		t.Errorf("published %s\nwant %s", published, want)
	}
}

func sameJSON(t *testing.T, a, b []byte) bool {
	t.Helper()
	var x, y map[string]string
	if err := json.Unmarshal(a, &x); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &y); err != nil {
		t.Fatal(err)
	}
	return len(x) == 2 && x["words"] == y["words"] && x["signature"] == y["signature"]
}

func TestWhatWasNotSignedDoesNotOpen(t *testing.T) {
	key, public := newKey(t)
	other, _ := newKey(t)
	words := string(encoded(t, good()))
	const first = "baraza whats-new v1\n"

	broken := good()
	broken[0].En.New = []string{"<b>"}
	rules := string(encoded(t, broken))
	padded := words + strings.Repeat(" ", 256<<10)

	for _, c := range []struct {
		name      string
		published []byte
		why       string
	}{
		{"a changed byte", bytes.Replace(signedByHand(t, words, first+words, key), []byte("knocking"), []byte("knacking"), 1), "signature does not hold"},
		{"another key", signedByHand(t, words, first+words, other), "signature does not hold"},
		{"a missing first line", signedByHand(t, words, words, key), "signature does not hold"},
		{"no signature", encoded(t, map[string]string{"words": words}), "signature does not hold"},
		{"a signature that is not base64", encoded(t, map[string]string{"words": words, "signature": "!"}), "signature cannot be read"},
		{"rubbish, unsigned", signedByHand(t, "rubbish", "", key), "signature does not hold"},
		{"signed, but breaking a rule", signedByHand(t, rules, first+rules, key), `may not have "<"`},
		{"too large", signedByHand(t, padded, first+padded, key), "larger than 256 KB"},
		{"too large to be worth reading", bytes.Repeat([]byte("x"), 256<<10+1), "larger than 256 KB"},
		{"a page instead of the file", []byte("<html>"), "cannot be read"},
	} {
		t.Run(c.name, func(t *testing.T) {
			all, err := Open(c.published, public)
			refused(t, err, c.why)
			if all != nil {
				t.Errorf("words came with the refusal: %+v", all)
			}
		})
	}

	t.Run("a public key that is not one", func(t *testing.T) {
		_, err := Open(signedByHand(t, words, first+words, key), []byte("nonsense"))
		refused(t, err, "public key")
	})
}

func TestTheLargestFileAllowedOpens(t *testing.T) {
	key, public := newKey(t)
	words := encoded(t, good())
	small, err := Sign(words, key)
	if err != nil {
		t.Fatal(err)
	}
	words = append(words, bytes.Repeat([]byte(" "), 256<<10-len(small))...)
	largest, err := Sign(words, key)
	if err != nil {
		t.Fatal(err)
	}
	if len(largest) != 256<<10 {
		t.Fatalf("the test made %d bytes", len(largest))
	}
	if _, err := Open(largest, public); err != nil {
		t.Errorf("exactly 256 KB was refused: %v", err)
	}
	_, err = Sign(append(words, ' '), key)
	refused(t, err, "larger than 256 KB")
}

func TestWhatWouldNotOpenIsNotSigned(t *testing.T) {
	key, _ := newKey(t)
	all := good()
	all[0].Date = "soon"
	_, err := Sign(encoded(t, all), key)
	refused(t, err, "not a date")

	_, err = Sign(bytes.ReplaceAll(encoded(t, good()), []byte(`"fixed"`), []byte(`"fixd"`)), key)
	refused(t, err, `unknown object member name "fixd"`)
}

// A copy installed today must still read the words of a release that says more
// than this one knows of.
func TestAFieldAddedLaterStillOpens(t *testing.T) {
	key, public := newKey(t)
	words := strings.Replace(string(encoded(t, good())), `"date"`, `"picture":"a.png","date"`, 1)
	file := signedByHand(t, words, "baraza whats-new v1\n"+words, key)
	file = bytes.Replace(file, []byte("{"), []byte(`{"format":2,`), 1)
	all, err := Open(file, public)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || all[0].Version != "0.3.0" || all[0].En.Fixed[0] != "It stops ringing." {
		t.Errorf("opened as %+v", all)
	}
}

func TestBetweenIsWhatSomebodyMissed(t *testing.T) {
	var all []Version
	for _, v := range []string{"0.10.0", "0.9.0", "0.4.0", "0.3.0", "0.2.0"} {
		all = append(all, Version{Version: v})
	}
	for _, c := range []struct {
		after, upTo string
		want        []string
	}{
		{"0.2.0", "0.4.0", []string{"0.4.0", "0.3.0"}},
		{"0.9.0", "0.10.0", []string{"0.10.0"}},
		{"0.4.0", "0.9.0", []string{"0.9.0"}},
		{"0.4.0", "0.4.0", nil},
		{"0.4.0", "0.3.0", nil},
		// Nobody missed anything here, but an old file served again to somebody
		// further behind does give what it has, without the version offered:
		// whoever shows the words has to look for that one.
		{"0.10.0", "0.11.0", nil},
		{"0.9.0", "0.11.0", []string{"0.10.0"}},
	} {
		var got []string
		for _, v := range Between(all, c.after, c.upTo) {
			got = append(got, v.Version)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("Between(%s, %s) = %v, want %v", c.after, c.upTo, got, c.want)
		}
	}
}

// The words as they are now, so a mistake in them is found before a release
// is cut rather than by it.
func TestTheProjectsOwnWordsAreGood(t *testing.T) {
	words, err := os.ReadFile("../../../../whats-new.json")
	if err != nil {
		t.Fatal(err)
	}
	all, err := Parse(words)
	if err != nil {
		t.Fatal(err)
	}
	version, err := os.ReadFile("../../../../VERSION")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.TrimSpace(string(version))
	if !slices.ContainsFunc(all, func(v Version) bool { return v.Version == want }) {
		t.Errorf("whats-new.json has no words for %s", want)
	}
}
