package thrad

import (
	_ "embed"
	"strings"
	"sync"

	"github.com/prebid/openrtb/v20/adcom1"
	"github.com/prebid/openrtb/v20/openrtb2"
)

// ── context.keywords ─────────────────────────────────────────────────────────
//
// Thrad's v2 bid request takes context.keywords: 1 to 8 topics, each 1 to 50
// characters and not blank. An empty list or one bad entry is refused, and a
// refused field is a 400 for the whole request, so an entry that might not
// pass is left out and an empty list is never sent.
//
// The topics come from the OpenRTB request: the names of its IAB content
// categories (site.cat or app.cat) and its keywords (keywords, then
// content.keywords). The 8 slots are split 4 and 4; slots one side leaves
// unused go to the other.

const (
	maxKeywords       = 8
	maxKeywordsPerSet = maxKeywords / 2
	// Counted in bytes, the strictest reading of "50 characters": an entry
	// that passes here passes however Thrad counts.
	maxKeywordLen = 50

	// AdCOM "Category Taxonomies" value for IAB Content Taxonomy 3.1, the one
	// the embedded table holds. The openrtb library stops at 3.0 (7).
	catTaxIABContent31 adcom1.CategoryTaxonomy = 9
)

//go:embed iab_content_taxonomy_3_1.tsv
var contentTaxonomyTSV string

// contentTaxonomyNames maps an IAB Content Taxonomy 3.1 unique id to its name.
var contentTaxonomyNames = sync.OnceValue(func() map[string]string {
	names := make(map[string]string, 720)
	for _, line := range strings.Split(contentTaxonomyTSV, "\n") {
		if strings.HasPrefix(line, "#") {
			continue
		}
		if id, name, ok := strings.Cut(strings.TrimRight(line, "\r"), "\t"); ok && id != "" && name != "" {
			names[id] = name
		}
	}
	return names
})

// addKeywords fills context.keywords on a request that already describes a
// conversation (a summary or messages). A request without one is left exactly
// as it is: Thrad treats keywords alone as conversation content, which would
// turn a pre-conversation (opener) request into a contextual one.
func addKeywords(ctx *v2Context, request *openrtb2.BidRequest) {
	if ctx == nil || (ctx.Summary == "" && ctx.Chat == nil) {
		return
	}
	ctx.Keywords = contextKeywords(request)
}

// contextKeywords returns up to 8 topics, category names first, or nil.
func contextKeywords(request *openrtb2.BidRequest) []string {
	var cat []string
	var catTax adcom1.CategoryTaxonomy
	var keywords, contentKeywords string
	switch {
	case request.Site != nil:
		cat, catTax, keywords = request.Site.Cat, request.Site.CatTax, request.Site.Keywords
		if request.Site.Content != nil {
			contentKeywords = request.Site.Content.Keywords
		}
	case request.App != nil:
		cat, catTax, keywords = request.App.Cat, request.App.CatTax, request.App.Keywords
		if request.App.Content != nil {
			contentKeywords = request.App.Content.Keywords
		}
	default:
		return nil
	}

	// Only ids of the taxonomy the table holds are named. Any other taxonomy
	// (an absent cattax means IAB's 1.0 list) uses ids the table would misread.
	var names []string
	if catTax == catTaxIABContent31 {
		table := contentTaxonomyNames()
		for _, id := range cat {
			names = append(names, table[id])
		}
	}
	names = usableTopics(names)
	words := usableTopics(append(strings.Split(keywords, ","), strings.Split(contentKeywords, ",")...))

	// Take 4 names, then give them the slots the keywords cannot fill. A
	// keyword that repeats a name already taken is dropped, which can free
	// another slot, so repeat until the number of names settles.
	nNames := min(len(names), maxKeywordsPerSet)
	var rest []string
	for {
		rest = without(words, names[:nNames])
		want := min(len(names), max(maxKeywordsPerSet, maxKeywords-len(rest)))
		if want == nNames {
			break
		}
		nNames = want
	}
	out := append(names[:nNames:nNames], rest[:min(len(rest), maxKeywords-nNames)]...)
	if len(out) == 0 {
		return nil
	}
	return out
}

// usableTopics trims each entry and keeps, in order, the ones Thrad accepts:
// not blank, at most 50 bytes, and not a repeat (case ignored).
func usableTopics(entries []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		key := strings.ToLower(entry)
		if entry == "" || len(entry) > maxKeywordLen || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, entry)
	}
	return out
}

// without returns the entries that are not in taken, case ignored.
func without(entries, taken []string) []string {
	skip := map[string]bool{}
	for _, t := range taken {
		skip[strings.ToLower(t)] = true
	}
	var out []string
	for _, entry := range entries {
		if !skip[strings.ToLower(entry)] {
			out = append(out, entry)
		}
	}
	return out
}
