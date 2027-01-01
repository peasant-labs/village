// TEMPORARY: replaced by village#516. Delete with it.
package collectiveaccess

import (
	_ "embed"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const refusalMessagesFile = "testdata/refusal-messages.yaml"

//go:embed testdata/refusal-messages.yaml
var refusalMessagesYAML []byte

// refusalMessageCase is one request of the fixture with its expected
// refusal, principal kind and whole text. An absent action is the zero
// request.
type refusalMessageCase struct {
	Name        string  `yaml:"name"`
	Action      string  `yaml:"action"`
	SignedIn    bool    `yaml:"signed_in"`
	Role        *string `yaml:"role"`
	ReadSetting string  `yaml:"read_setting"`
	Visibility  string  `yaml:"visibility"`
	Fact        string  `yaml:"fact"`
	Refusal     string  `yaml:"refusal"`
	Kind        string  `yaml:"kind"`
	Text        string  `yaml:"text"`
}

type refusalMessageFixture struct {
	Who []struct {
		Kind string `yaml:"kind"`
		Text string `yaml:"text"`
	} `yaml:"who"`
	Generic                       string               `yaml:"generic"`
	Required                      []string             `yaml:"required"`
	Cases                         []refusalMessageCase `yaml:"cases"`
	RefusalsOfAPrincipalWhoJoined []string             `yaml:"refusals_of_a_principal_who_joined"`
	WordsNoMessageUses            []string             `yaml:"words_no_message_uses"`
	StrayReadSetting              string               `yaml:"stray_read_setting"`
}

// loadRefusalMessages decodes the fixture strictly and requires that its
// case names equal its required list exactly.
func loadRefusalMessages(t *testing.T) refusalMessageFixture {
	t.Helper()
	var doc refusalMessageFixture
	if err := decodeStrict(refusalMessagesYAML, &doc); err != nil {
		t.Fatalf("%s does not decode (an unknown key fails on purpose); fix the YAML: %v", refusalMessagesFile, err)
	}
	var names []string
	for _, c := range doc.Cases {
		names = append(names, c.Name)
	}
	want := slices.Clone(doc.Required)
	slices.Sort(names)
	slices.Sort(want)
	if len(want) == 0 || !slices.Equal(names, want) {
		t.Fatalf("%s has cases %v, its required list names exactly %v; add, restore or remove a case in both places on purpose", refusalMessagesFile, names, want)
	}
	if len(doc.RefusalsOfAPrincipalWhoJoined) == 0 || len(doc.WordsNoMessageUses) == 0 || doc.StrayReadSetting == "" {
		t.Fatalf("%s has an empty closed set or no stray read setting; the tests would check nothing", refusalMessagesFile)
	}
	return doc
}

// request builds the request of the case with the constructor of its action.
func (c refusalMessageCase) request(t *testing.T) Request {
	t.Helper()
	s, col, tr := principalOf(c.SignedIn, c.Role), collectiveOf(c.ReadSetting), transcriptOf(c.Visibility)
	sh := Share{HasPublicReadingConsent: c.Fact == string(shareFactOpens)}
	switch c.Action {
	case "":
		return Request{}
	case ActionViewCollectivePage.String():
		return ViewCollectivePage(s, col)
	case ActionReadTranscript.String():
		return ReadTranscript(s, col, tr, sh)
	case ActionPullTranscript.String():
		return PullTranscript(s, col, tr, sh)
	case ActionListTranscriptGlobally.String():
		return ListTranscriptGlobally(s, col, tr, sh)
	case ActionReadRepositories.String():
		return ReadRepositories(s, col)
	case ActionSeeRetractedNotice.String():
		return SeeRetractedNotice(s, col)
	case ActionReadSharingLog.String():
		return ReadSharingLog(s, col)
	default:
		t.Fatalf("%s case %q names the action %q, which is not an action of the table", refusalMessagesFile, c.Name, c.Action)
		return Request{}
	}
}

// TestRefusalMessagesAgreeWithFixture holds each case of the fixture: the
// refusal, the principal kind and the whole text, byte for byte. It also
// holds the sentence of each kind and the fixed text of the other actions.
func TestRefusalMessagesAgreeWithFixture(t *testing.T) {
	doc := loadRefusalMessages(t)
	var kinds []string
	for _, w := range doc.Who {
		kinds = append(kinds, w.Kind)
		i := slices.IndexFunc(allPrincipalKinds, func(k principalKind) bool { return k.String() == w.Kind })
		if i < 0 {
			t.Errorf("%s who names the kind %q, which is not a principal kind", refusalMessagesFile, w.Kind)
			continue
		}
		if got := whoSentences[allPrincipalKinds[i]]; got != w.Text {
			t.Errorf("the sentence of the kind %q is %q, %s wants %q", w.Kind, got, refusalMessagesFile, w.Text)
		}
	}
	var wantKinds []string
	for _, k := range allPrincipalKinds {
		wantKinds = append(wantKinds, k.String())
	}
	if !slices.Equal(kinds, wantKinds) || len(whoSentences) != len(allPrincipalKinds) {
		t.Errorf("%s who lists the kinds %v; the package has the kinds %v, each with one sentence", refusalMessagesFile, kinds, wantKinds)
	}
	if genericRefusalMessage != doc.Generic {
		t.Errorf("the fixed text is %q, %s wants %q", genericRefusalMessage, refusalMessagesFile, doc.Generic)
	}
	for _, c := range doc.Cases {
		t.Run(c.Name, func(t *testing.T) {
			req := c.request(t)
			if got := Allows(req).Refusal.String(); got != c.Refusal {
				t.Errorf("case %q: refusal %q, %s wants %q", c.Name, got, refusalMessagesFile, c.Refusal)
			}
			kind := ""
			if c.Action != "" {
				kind = kindOf(heldFacts(req)).String()
			}
			if kind != c.Kind {
				t.Errorf("case %q: kind %q, %s wants %q", c.Name, kind, refusalMessagesFile, c.Kind)
			}
			if got := RefusalMessage(req); got != c.Text {
				t.Errorf("case %q: RefusalMessage gives\n  %q\n%s wants\n  %q", c.Name, got, refusalMessagesFile, c.Text)
			}
		})
	}
}

// TestAPrincipalWhoJoinedIsNeverAnsweredAsAnOutsider holds, over every
// request of the matrix: the set of refusals given to a request that holds
// principal_is_member is exactly the fixture set, and not_authorized is given
// only to a request that holds principal_is_member.
func TestAPrincipalWhoJoinedIsNeverAnsweredAsAnOutsider(t *testing.T) {
	doc := loadRefusalMessages(t)
	got := map[string]bool{}
	for _, req := range allMatrixRequests(loadReadMatrix(t)) {
		d := Allows(req)
		if d.Allowed {
			continue
		}
		joined := heldFacts(req).Has(FactPrincipalIsMember)
		if joined {
			got[d.Refusal.String()] = true
		} else if d.Refusal == RefusalNotAuthorized {
			t.Errorf("%s with held facts [%s]: not_authorized for a principal who did not join; it is only for one who joined",
				req.action, heldFacts(req).join(", "))
		}
	}
	var have []string
	for r := range got {
		have = append(have, r)
	}
	want := slices.Clone(doc.RefusalsOfAPrincipalWhoJoined)
	slices.Sort(have)
	slices.Sort(want)
	if !slices.Equal(have, want) {
		t.Errorf("a principal who joined gets the refusals %v over the matrix; %s wants exactly %v", have, refusalMessagesFile, want)
	}
}

// TestNoRefusalMessageNamesAStoredValue holds, over every request of the
// matrix, that no message has a word of the fixture list or the character
// "_", and that the message of a page request under the stray read setting
// does not repeat that setting.
func TestNoRefusalMessageNamesAStoredValue(t *testing.T) {
	doc := loadRefusalMessages(t)
	var words []string
	for _, w := range doc.WordsNoMessageUses {
		words = append(words, regexp.QuoteMeta(w))
	}
	banned := regexp.MustCompile(`(?i)\b(` + strings.Join(words, "|") + `)\b`)
	check := func(req Request, msg string) {
		t.Helper()
		if w := banned.FindString(msg); w != "" {
			t.Errorf("%s: the message %q has the word %q", req.action, msg, w)
		}
		if strings.Contains(msg, "_") {
			t.Errorf("%s: the message %q has the character _", req.action, msg)
		}
	}
	m := loadReadMatrix(t)
	for _, req := range allMatrixRequests(m) {
		check(req, RefusalMessage(req))
	}
	for _, c := range m.Cells {
		req := ViewCollectivePage(principalOf(c.SignedIn, c.Role), collectiveOf(doc.StrayReadSetting))
		msg := RefusalMessage(req)
		check(req, msg)
		if strings.Contains(msg, doc.StrayReadSetting) {
			t.Errorf("cell %q under the read setting %q: the message %q repeats the stored setting", c.Name, doc.StrayReadSetting, msg)
		}
	}
}
