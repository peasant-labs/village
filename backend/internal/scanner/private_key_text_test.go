package scanner

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

//go:embed testdata/private_key_text.yaml
var privateKeyTextYAML []byte

type keyTextCase struct {
	Name string `yaml:"name"`
	Text string `yaml:"text"`
}

type privateKeyTextFixtures struct {
	RequiredKeys []string `yaml:"required_keys"`
	Keys         []struct {
		Name    string   `yaml:"name"`
		Headers bool     `yaml:"headers"`
		Lines   []string `yaml:"lines"`
	} `yaml:"keys"`
	RequiredLayouts []string `yaml:"required_layouts"`
	Layouts         []struct {
		Name     string `yaml:"name"`
		First    string `yaml:"first"`
		Prefix   string `yaml:"prefix"`
		Suffix   string `yaml:"suffix"`
		Join     string `yaml:"join"`
		BodyOnly bool   `yaml:"body_only"`
	} `yaml:"layouts"`
	RequiredCuts []string `yaml:"required_cuts"`
	Cuts         []struct {
		Name      string `yaml:"name"`
		DropFirst int    `yaml:"drop_first"`
		DropLast  int    `yaml:"drop_last"`
		KeepFirst int    `yaml:"keep_first"`
		KeepLast  int    `yaml:"keep_last"`
		BodyOnly  bool   `yaml:"body_only"`
	} `yaml:"cuts"`
	RequiredFound    []string      `yaml:"required_found"`
	Found            []keyTextCase `yaml:"found"`
	RequiredNotFound []string      `yaml:"required_not_found"`
	NotFound         []keyTextCase `yaml:"not_found"`
}

func loadPrivateKeyTextFixtures(t *testing.T) privateKeyTextFixtures {
	t.Helper()
	var f privateKeyTextFixtures
	decoder := yaml.NewDecoder(bytes.NewReader(privateKeyTextYAML))
	decoder.KnownFields(true)
	if err := decoder.Decode(&f); err != nil {
		t.Fatal(err)
	}
	require := func(kind string, want []string, got []string) {
		if !slices.Equal(want, got) {
			t.Fatalf("%s = %v, want %v", kind, got, want)
		}
	}
	var keys, layouts, cuts, found, notFound []string
	for _, key := range f.Keys {
		keys = append(keys, key.Name)
	}
	for _, layout := range f.Layouts {
		layouts = append(layouts, layout.Name)
	}
	for _, cut := range f.Cuts {
		cuts = append(cuts, cut.Name)
	}
	for _, c := range f.Found {
		found = append(found, c.Name)
	}
	for _, c := range f.NotFound {
		notFound = append(notFound, c.Name)
	}
	require("keys", f.RequiredKeys, keys)
	require("layouts", f.RequiredLayouts, layouts)
	require("cuts", f.RequiredCuts, cuts)
	require("found", f.RequiredFound, found)
	require("not_found", f.RequiredNotFound, notFound)
	return f
}

var keyTemplate = regexp.MustCompile(`\{(begin|end|key|hex)(?: ([A-Z0-9 ]+))?\}`)

// fillKeyTemplate makes up the text a template stands for.
func fillKeyTemplate(random *rand.Rand, template string) string {
	characters := func(alphabet, count string) string {
		n, _ := strconv.Atoi(count)
		out := make([]byte, n)
		for i := range out {
			out[i] = alphabet[random.IntN(len(alphabet))]
		}
		return string(out)
	}
	return keyTemplate.ReplaceAllStringFunc(template, func(found string) string {
		parts := keyTemplate.FindStringSubmatch(found)
		const letters = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
		switch parts[1] {
		case "key":
			return characters(letters+"+/", parts[2])
		case "hex":
			return characters("0123456789abcdef", parts[2])
		}
		label := "PRIVATE KEY"
		if kind, block := strings.CutSuffix(parts[2], " BLOCK"); block {
			label = kind + " PRIVATE KEY BLOCK"
		} else if kind != "" {
			label = kind + " PRIVATE KEY"
		}
		return "-----" + strings.ToUpper(parts[1]) + " " + label + "-----"
	})
}

// requireKeyText checks text as it is, as a JSON string and as JSON inside JSON,
// as a transcript holds the output of a tool.
func requireKeyText(t *testing.T, name, text string, want bool) {
	t.Helper()
	stored := text
	for depth := range 3 {
		if got := HasPrivateKeyText([]byte(stored)); got != want {
			t.Errorf("%s, %d times in JSON: key text = %v, want %v:\n%s", name, depth, got, want, stored)
		}
		encoded, err := json.Marshal(map[string]string{"content": stored})
		if err != nil {
			t.Fatal(err)
		}
		stored = string(encoded)
	}
}

func TestHasPrivateKeyTextInEveryLayout(t *testing.T) {
	f := loadPrivateKeyTextFixtures(t)
	random := rand.New(rand.NewPCG(1, 2))
	for _, key := range f.Keys {
		for _, layout := range f.Layouts {
			for _, cut := range f.Cuts {
				if key.Headers && (layout.BodyOnly || cut.BodyOnly) {
					continue
				}
				for _, placeholder := range []bool{false, true} {
					var lines []string
					for i, line := range key.Lines {
						if placeholder && i == 0 {
							line = "<PRIVATE_KEY>"
						}
						prefix := layout.Prefix
						if i == 0 && layout.First != "" {
							prefix = layout.First
						}
						number := strings.NewReplacer("{n}", strconv.Itoa(i+1), "{n6}", fmt.Sprintf("%6d", i+1))
						lines = append(lines, number.Replace(prefix)+fillKeyTemplate(random, line)+layout.Suffix)
					}
					lines = lines[cut.DropFirst : len(lines)-cut.DropLast]
					if cut.KeepFirst > 0 {
						lines = lines[:cut.KeepFirst]
					}
					if cut.KeepLast > 0 {
						lines = lines[max(0, len(lines)-cut.KeepLast):]
					}
					name := fmt.Sprintf("%s, %s, %s, placeholder %v", key.Name, layout.Name, cut.Name, placeholder)
					requireKeyText(t, name, strings.Join(lines, layout.Join), true)
				}
			}
		}
	}
}

func TestHasPrivateKeyTextCases(t *testing.T) {
	f := loadPrivateKeyTextFixtures(t)
	random := rand.New(rand.NewPCG(3, 4))
	for range 50 { // the made-up text differs each time
		for _, c := range f.Found {
			requireKeyText(t, c.Name, fillKeyTemplate(random, c.Text), true)
		}
		for _, c := range f.NotFound {
			requireKeyText(t, c.Name, fillKeyTemplate(random, c.Text), false)
		}
		if t.Failed() {
			return
		}
	}
}

// TestHasPrivateKeyTextReadsLargeTextOnce repeats text that a reader could walk
// over again and again. Eight times the size may take no more than about eight
// times as long.
func TestHasPrivateKeyTextReadsLargeTextOnce(t *testing.T) {
	for _, unit := range []string{
		"-----BEGIN PRIVATE KEY-----", "-----END PRIVATE KEY-----", "<PRIVATE_KEY>", "PRIVATE", "-----BEGIN ", `\`, `\n`,
		"-----BEGIN PRIVATE KEY-----\nabc\n-----END PRIVATE KEY-----\n", "<PRIVATE_KEY>\nVersion: 1\n",
	} {
		elapsed := func(size int) time.Duration {
			content := []byte(strings.Repeat(unit, size/len(unit)))
			start := time.Now()
			if HasPrivateKeyText(content) {
				t.Errorf("%q repeated counts as key text", unit)
			}
			return time.Since(start)
		}
		small, large := elapsed(1<<20), elapsed(8<<20)
		if large > 40*small+200*time.Millisecond {
			t.Errorf("%q: 1 MiB took %s and 8 MiB %s", unit, small, large)
		}
		t.Logf("%q: 8 MiB in %s", unit, large)
	}
}
