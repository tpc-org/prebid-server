package thrad

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/prebid/openrtb/v20/openrtb2"
	"github.com/prebid/prebid-server/v4/config"
	"github.com/prebid/prebid-server/v4/openrtb_ext"
)

// TestContentTaxonomyTable: the embedded table is IAB's Content Taxonomy 3.1,
// and the ids dsp-connector sets for its default site contexts
// (internal/server/site_context.go) carry the names it documents.
func TestContentTaxonomyTable(t *testing.T) {
	names := contentTaxonomyNames()
	if len(names) != 704 {
		t.Errorf("want 704 categories, got %d", len(names))
	}
	for id, want := range map[string]string{
		"596": "Technology & Computing", "483": "Sports", "491": "Cricket", "JLBCU7": "Entertainment", "324": "Movies",
		"386": "Politics", "52": "Business and Finance", "1": "Automotive", "635": "Smartphones",
	} {
		if names[id] != want {
			t.Errorf("category %s: want %q, got %q", id, want, names[id])
		}
	}
	for id, name := range names {
		if strings.TrimSpace(id) != id || strings.TrimSpace(name) != name || name == "" {
			t.Errorf("category %q has an unusable name %q", id, name)
		}
	}
}

func TestContextKeywords(t *testing.T) {
	long50 := strings.Repeat("a", 50)
	long51 := strings.Repeat("a", 51)
	site := func(keywords, contentKeywords string, cattax int, cat ...string) *openrtb2.BidRequest {
		s := &openrtb2.Site{Keywords: keywords, Cat: cat}
		if cattax != 0 {
			s.CatTax = catTaxIABContent31
			if cattax != 9 {
				s.CatTax = 1
			}
		}
		if contentKeywords != "" {
			s.Content = &openrtb2.Content{Keywords: contentKeywords}
		}
		return &openrtb2.BidRequest{Site: s}
	}
	for _, tc := range []struct {
		name    string
		request *openrtb2.BidRequest
		want    []string
	}{
		{"no site and no app", &openrtb2.BidRequest{}, nil},
		{"nothing to send", site("", "", 0), nil},
		{"only blank entries", site(" , ,\t,", " ", 0), nil},
		{"site keywords, trimmed, in order", site(" shoes ,running,  trail running ", "", 0), []string{"shoes", "running", "trail running"}},
		{"content keywords follow site keywords", site("a,b", "c, d", 0), []string{"a", "b", "c", "d"}},
		{"repeats differing by case are sent once", site("Cricket, cricket ,CRICKET, tennis", "Tennis", 0), []string{"Cricket", "tennis"}},
		{"more than 8 keywords: the first 8", site("k1,k2,k3,k4,k5,k6,k7,k8,k9,k10", "", 0), []string{"k1", "k2", "k3", "k4", "k5", "k6", "k7", "k8"}},
		{"an entry of 51 bytes is left out, 50 is kept", site(long51+","+long50+",ok", "", 0), []string{long50, "ok"}},
		{"multi-byte entry over 50 bytes is left out", site(strings.Repeat("é", 26)+",ok", "", 0), []string{"ok"}},
		{"only entries that are too long", site(long51, long51+"b", 0), nil},
		{"4 names and 4 keywords", site("k1,k2,k3,k4,k5", "", 9, "483", "491", "533", "539", "509"),
			[]string{"Sports", "Cricket", "Soccer", "Tennis", "k1", "k2", "k3", "k4"}},
		{"names take the slots keywords leave", site("k1", "", 9, "483", "491", "533", "539", "509", "547", "484", "512", "534"),
			[]string{"Sports", "Cricket", "Soccer", "Tennis", "Field Hockey", "Basketball", "American Football", "k1"}},
		{"keywords take the slots names leave", site("k1,k2,k3,k4,k5,k6,k7,k8", "", 9, "483", "491"),
			[]string{"Sports", "Cricket", "k1", "k2", "k3", "k4", "k5", "k6"}},
		{"categories only", site("", "", 9, "596", "597"), []string{"Technology & Computing", "Artificial Intelligence"}},
		{"a keyword that repeats a sent name is dropped", site("sports news, cricket, live scores, football, Tennis, hockey", "", 9, "483", "491", "533", "539", "509"),
			[]string{"Sports", "Cricket", "Soccer", "Tennis", "sports news", "live scores", "football", "hockey"}},
		{"a keyword that repeats a name that is not sent stays", site("k1,k2,k3,field hockey", "", 9, "483", "491", "533", "539", "509"),
			[]string{"Sports", "Cricket", "Soccer", "Tennis", "k1", "k2", "k3", "field hockey"}},
		{"dropping a repeat frees a slot for the next name", site("cricket,k1,k2", "", 9, "483", "491", "533", "539", "509", "547", "484"),
			[]string{"Sports", "Cricket", "Soccer", "Tennis", "Field Hockey", "Basketball", "k1", "k2"}},
		{"unknown category id is skipped", site("k1", "", 9, "no-such-id", "483", ""), []string{"Sports", "k1"}},
		{"the same category twice is sent once", site("", "", 9, "483", "483"), []string{"Sports"}},
		{"a name over 50 bytes is left out", site("", "", 9, "XtODT3", "483"), []string{"Sports"}},
		{"cattax 1 (IAB 1.0 ids): no names", site("k1", "", 1, "483", "IAB17"), []string{"k1"}},
		{"no cattax: no names", site("k1", "", 0, "483"), []string{"k1"}},
		{"app keywords and content keywords", &openrtb2.BidRequest{App: &openrtb2.App{Keywords: "a, b", Content: &openrtb2.Content{Keywords: "b, c"}}},
			[]string{"a", "b", "c"}},
		{"app categories", &openrtb2.BidRequest{App: &openrtb2.App{Cat: []string{"597"}, CatTax: catTaxIABContent31, Keywords: "chat"}},
			[]string{"Artificial Intelligence", "chat"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := contextKeywords(tc.request)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("want %q, got %q", tc.want, got)
			}
			if len(got) > maxKeywords {
				t.Errorf("more than %d entries: %q", maxKeywords, got)
			}
			for _, k := range got {
				if strings.TrimSpace(k) == "" || len(k) > maxKeywordLen {
					t.Errorf("entry Thrad would refuse: %q", k)
				}
			}
		})
	}
}

// TestKeywordsOnlyWithAConversation: keywords go out with a summary or with
// messages. A request with neither (an opener, with or without a chat id)
// keeps the body it has today, whatever keywords and categories it carries.
func TestKeywordsOnlyWithAConversation(t *testing.T) {
	bidder, err := Builder(openrtb_ext.BidderThrad, config.Adapter{
		Endpoint: "https://ssp.thrad.ai/api/v2/bid-request", ExtraAdapterInfo: `{"productionKey":"pk_test"}`,
	}, config.Server{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, params string
		want         []string
	}{
		{"summary", `{"publisherId":"p","summary":"cricket scores"}`, []string{"Sports", "cricket"}},
		{"messages", `{"publisherId":"p","messages":[{"role":"user","content":"who won?"}]}`, []string{"Sports", "cricket"}},
		{"opener", `{"publisherId":"p","requestType":"opener"}`, nil},
		{"opener with a chat id", `{"publisherId":"p","chatId":"c-1"}`, nil},
		{"blank summary, assistant message only", `{"publisherId":"p","summary":"  ","messages":[{"role":"assistant","content":"hello"}]}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := &openrtb2.BidRequest{
				ID:   "auc",
				Site: &openrtb2.Site{Domain: "example.com", Keywords: "cricket", Cat: []string{"483"}, CatTax: catTaxIABContent31},
				Imp: []openrtb2.Imp{{ID: "1", Native: &openrtb2.Native{Request: `{"assets":[]}`},
					Ext: json.RawMessage(`{"bidder":` + tc.params + `}`)}},
			}
			calls, errs := bidder.MakeRequests(request, nil)
			if len(errs) != 0 || len(calls) != 1 {
				t.Fatalf("want one call, got %d, errs %v", len(calls), errs)
			}
			var body struct {
				Context map[string]json.RawMessage `json:"context"`
			}
			if err := json.Unmarshal(calls[0].Body, &body); err != nil {
				t.Fatal(err)
			}
			raw, has := body.Context["keywords"]
			if tc.want == nil {
				if has {
					t.Fatalf("keywords must be left out, got %s", raw)
				}
				return
			}
			var got []string
			if err := json.Unmarshal(raw, &got); err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("want %q, got %s (%v)", tc.want, raw, err)
			}
		})
	}
}
