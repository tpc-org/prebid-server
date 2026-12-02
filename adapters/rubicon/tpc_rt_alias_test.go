package rubicon

// FORK-ONLY (TPC): never include in an upstream PR. Magnite's adapter built
// as the `rt` alias (RichTraffic, HOL-175, static/bidder-info/rt.yaml) must
// authenticate with the credentials configured for `rt`, not `rubicon`.

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/prebid/openrtb/v20/openrtb2"
	"github.com/prebid/prebid-server/v4/adapters"
	"github.com/prebid/prebid-server/v4/config"
	"github.com/prebid/prebid-server/v4/openrtb_ext"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTPCRTAliasUsesItsOwnXAPICredentials(t *testing.T) {
	build := func(name, user, pass string) adapters.Bidder {
		b, err := Builder(openrtb_ext.BidderName(name), config.Adapter{
			Endpoint: "https://exapi-us-east.rubiconproject.com/a/api/exchange",
			XAPI:     config.AdapterXAPI{Username: user, Password: pass, Tracker: user},
		}, config.Server{})
		require.NoError(t, err)
		return b
	}
	request := &openrtb2.BidRequest{
		ID:   "rt-req",
		Site: &openrtb2.Site{Page: "https://chat.sayhola.ai/"},
		Imp: []openrtb2.Imp{{
			ID:     "1",
			Banner: &openrtb2.Banner{Format: []openrtb2.Format{{W: 320, H: 50}}},
			Ext:    json.RawMessage(`{"bidder":{"accountId":1001,"siteId":2002,"zoneId":3003}}`),
		}},
	}

	for _, c := range []struct{ name, user, pass string }{
		{"rt", "rt-user", "rt-pass"},
		{"rubicon", "tpc-user", "tpc-pass"},
	} {
		reqs, errs := build(c.name, c.user, c.pass).MakeRequests(request, &adapters.ExtraRequestInfo{})
		require.Empty(t, errs, c.name)
		require.Len(t, reqs, 1, c.name)
		want := "Basic " + base64.StdEncoding.EncodeToString([]byte(c.user+":"+c.pass))
		assert.Equal(t, want, reqs[0].Headers.Get("Authorization"), "%s: basic auth", c.name)
		assert.True(t, strings.Contains(reqs[0].Uri, "tk_xint="+c.user), "%s: tracker in %s", c.name, reqs[0].Uri)
	}
}
