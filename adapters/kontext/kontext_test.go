package kontext

import (
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/prebid/openrtb/v20/openrtb2"
	"github.com/prebid/prebid-server/v4/adapters"
	"github.com/prebid/prebid-server/v4/adapters/adapterstest"
	"github.com/prebid/prebid-server/v4/config"
	"github.com/prebid/prebid-server/v4/openrtb_ext"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testEndpoint = "http://any.url"

var testServer = config.Server{ExternalUrl: "http://hosturl.com", GvlID: 1, DataCenter: "2"}

func TestJsonSamples(t *testing.T) {
	bidder, err := Builder(openrtb_ext.BidderKontext, config.Adapter{
		Endpoint:         testEndpoint,
		ExtraAdapterInfo: `{"partnerId":"hola-test","token":"test-token"}`,
	}, testServer)
	require.NoError(t, err)
	adapterstest.RunJSONBidderTest(t, "kontexttest", bidder)
}

func TestEmptyConfig(t *testing.T) {
	_, err := Builder(openrtb_ext.BidderKontext, config.Adapter{Endpoint: testEndpoint}, testServer)
	assert.EqualError(t, err, "kontext: extra_info with partnerId and token is required")
}

func TestBadConfig(t *testing.T) {
	for name, extraInfo := range map[string]string{
		"not json":           `{foo:42}`,
		"token missing":      `{"partnerId":"hola-test"}`,
		"partner id missing": `{"token":"test-token"}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Builder(openrtb_ext.BidderKontext, config.Adapter{Endpoint: testEndpoint, ExtraAdapterInfo: extraInfo}, testServer)
			assert.Error(t, err)
		})
	}
}

func TestEndpointMissing(t *testing.T) {
	_, err := Builder(openrtb_ext.BidderKontext, config.Adapter{ExtraAdapterInfo: `{"partnerId":"hola-test","token":"test-token"}`}, testServer)
	assert.EqualError(t, err, "kontext: endpoint is not configured")
}

func TestSupplyChainDomainOverride(t *testing.T) {
	bidder, err := Builder(openrtb_ext.BidderKontext, config.Adapter{
		Endpoint:         testEndpoint + "/",
		ExtraAdapterInfo: `{"partnerId":"hola-test","token":"test-token","asi":"example.com"}`,
	}, testServer)
	require.NoError(t, err)
	a := bidder.(*adapter)
	assert.Equal(t, "example.com", a.info.ASI)
	assert.Equal(t, testEndpoint, a.endpoint)
}

// Prebid.js can reject bids without advertiser domains in the bid metadata.
func TestMakeBidsSetsAdvertiserDomains(t *testing.T) {
	bidder, err := Builder(openrtb_ext.BidderKontext, config.Adapter{
		Endpoint:         testEndpoint,
		ExtraAdapterInfo: `{"partnerId":"hola-test","token":"test-token"}`,
	}, testServer)
	require.NoError(t, err)

	request := &openrtb2.BidRequest{Imp: []openrtb2.Imp{{ID: "imp-1", Native: &openrtb2.Native{Request: "{}"}}}}
	body := `{"cur":"USD","seatbid":[{"seat":"1099","bid":[{"id":"bid-1","impid":"imp-1","price":1,"mtype":4,"adomain":["brand.example.com"],"adm":"{\"assets\":[]}"}]}]}`
	response, errs := bidder.MakeBids(request, nil, &adapters.ResponseData{StatusCode: 200, Body: []byte(body)})
	require.Empty(t, errs)
	require.Len(t, response.Bids, 1)
	require.NotNil(t, response.Bids[0].BidMeta)
	assert.Equal(t, []string{"brand.example.com"}, response.Bids[0].BidMeta.AdvertiserDomains)
}

// PBS shares the request between bidders, so appending our node must never
// touch the caller's source or its node slice.
func TestSupplyChainLeavesCallerSourceUnchanged(t *testing.T) {
	hp := int8(1)
	nodes := make([]openrtb2.SupplyChainNode, 1, 4) // spare capacity: a plain append would write into it
	nodes[0] = openrtb2.SupplyChainNode{ASI: "velocity.io", SID: "615cbf2d3872", HP: &hp}
	caller := &openrtb2.Source{TID: "t-1", SChain: &openrtb2.SupplyChain{Ver: "1.0", Complete: 1, Nodes: nodes}}

	out := sourceWithSupplyChain(caller, defaultASI, "52")

	require.Len(t, out.SChain.Nodes, 2)
	assert.Equal(t, "sayhola.ai", out.SChain.Nodes[1].ASI)
	assert.Equal(t, "52", out.SChain.Nodes[1].SID)
	assert.Equal(t, int8(1), out.SChain.Complete)
	assert.Len(t, caller.SChain.Nodes, 1)
	assert.Equal(t, openrtb2.SupplyChainNode{}, nodes[:2][1], "caller's backing array was written")
}

// The beacon is read by dsp-connector's /event/direct/billed, which drops a
// call it cannot validate without saying so. Every URL built here must pass
// that handler's checks; where one cannot, no beacon is added.
func TestBillingBeacon(t *testing.T) {
	const base = "https://dsp.tpcsrv.com/event/direct/billed?p=arcamax-fd65eaa0&b=kontext"
	long := strings.Repeat("x", 129)
	tests := []struct {
		name      string
		placement string
		auction   string
		bid       openrtb2.Bid
		want      string
	}{
		{
			name:      "plain ids",
			placement: "arcamax-fd65eaa0", auction: "req-1",
			bid:  openrtb2.Bid{ID: "bid-1", Price: 3.5, BURL: "https://rtb.kontext.ai/n/bill"},
			want: base + "&cpm=3.5&a=req-1&i=bid-1",
		},
		{
			name:      "small price is a plain decimal",
			placement: "arcamax-fd65eaa0", auction: "0d0f5a1e-7c1b-4d5e-9a57-0e3c2f1b6a11",
			bid:  openrtb2.Bid{ID: "01a1d73c:2", Price: 0.00002, BURL: "https://rtb.kontext.ai/n/bill"},
			want: base + "&cpm=0.00002&a=0d0f5a1e-7c1b-4d5e-9a57-0e3c2f1b6a11&i=01a1d73c:2",
		},
		{
			name:      "ids the receiver would refuse are replaced by their hash",
			placement: "arcamax-fd65eaa0", auction: "req 1/é", // space, slash, non-ASCII
			bid:  openrtb2.Bid{ID: long, Price: 1, BURL: "https://rtb.kontext.ai/n/bill"},
			want: base + "&cpm=1&a=h-" + sha256Hex("req 1/é")[:40] + "&i=h-" + sha256Hex(long)[:40],
		},
		{name: "no burl, nothing is billed", placement: "arcamax-fd65eaa0", auction: "req-1", bid: openrtb2.Bid{ID: "bid-1", Price: 3.5}},
		{name: "no placement id", auction: "req-1", bid: openrtb2.Bid{ID: "bid-1", Price: 3.5, BURL: "u"}},
		{name: "placement id the receiver would refuse", placement: "Arcamax_1", auction: "req-1", bid: openrtb2.Bid{ID: "bid-1", Price: 3.5, BURL: "u"}},
		{name: "no auction id", placement: "arcamax-fd65eaa0", bid: openrtb2.Bid{ID: "bid-1", Price: 3.5, BURL: "u"}},
		{name: "no bid id", placement: "arcamax-fd65eaa0", auction: "req-1", bid: openrtb2.Bid{Price: 3.5, BURL: "u"}},
		{name: "zero price", placement: "arcamax-fd65eaa0", auction: "req-1", bid: openrtb2.Bid{ID: "bid-1", BURL: "u"}},
		{name: "price above the receiver's cap", placement: "arcamax-fd65eaa0", auction: "req-1", bid: openrtb2.Bid{ID: "bid-1", Price: 200.01, BURL: "u"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := billingBeacon(&markupNotices{placement: tt.placement, auction: tt.auction}, &tt.bid)
			assert.Equal(t, tt.want, got)
			if got == "" {
				return
			}
			// dsp-connector internal/server/direct_billed.go, as of 71f43b2.
			q, err := url.ParseQuery(got[strings.Index(got, "?")+1:])
			require.NoError(t, err)
			assert.Regexp(t, `^[a-z0-9][a-z0-9-]{0,99}$`, q.Get("p"))
			assert.Regexp(t, `^[A-Za-z0-9._:-]{1,128}$`, q.Get("a"))
			assert.Regexp(t, `^[A-Za-z0-9._:-]{1,128}$`, q.Get("i"))
			assert.Equal(t, "kontext", q.Get("b"))
			cpm, err := strconv.ParseFloat(q.Get("cpm"), 64)
			require.NoError(t, err)
			assert.True(t, cpm > 0 && cpm <= 200)
		})
	}
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
