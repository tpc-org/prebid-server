package zeekend

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/prebid/openrtb/v20/adcom1"
	"github.com/prebid/openrtb/v20/openrtb2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/prebid/prebid-server/v4/adapters"
	"github.com/prebid/prebid-server/v4/adapters/adapterstest"
	"github.com/prebid/prebid-server/v4/config"
	"github.com/prebid/prebid-server/v4/errortypes"
	"github.com/prebid/prebid-server/v4/openrtb_ext"
)

const (
	testEndpoint = "http://any.url/v1/slot"
	testNative   = `{"ver":"1.2","assets":[{"id":7,"required":1,"title":{"len":80}}]}`
)

var testServer = config.Server{ExternalUrl: "http://hosturl.com", GvlID: 1, DataCenter: "2"}

// testInfo is a valid extra_info with one field replaced (nil removes it).
func testInfo(field string, value any) string {
	info := map[string]any{
		"publisherKey": "test-key",
		"cpm":          map[string]any{"US": 4, "GB": 3, "CA": 2.5, "AU": 2},
		"defaultCpm":   1.5,
		"share":        1,
		"viewUrl":      "https://view.example/v",
	}
	if value == nil {
		delete(info, field)
	} else {
		info[field] = value
	}
	raw, _ := json.Marshal(info)
	return string(raw)
}

func newBidder(t *testing.T, extraInfo string) adapters.Bidder {
	t.Helper()
	bidder, err := Builder(openrtb_ext.BidderZeekend, config.Adapter{Endpoint: testEndpoint, ExtraAdapterInfo: extraInfo}, testServer)
	require.NoError(t, err)
	return bidder
}

func testRequest(country, session string) *openrtb2.BidRequest {
	return &openrtb2.BidRequest{
		ID: "req-1",
		Imp: []openrtb2.Imp{{
			ID:     "imp-1",
			Native: &openrtb2.Native{Request: testNative},
			Ext:    json.RawMessage(`{"bidder":{"messages":[{"role":"user","content":"tents"}],"sessionId":"` + session + `"}}`),
		}},
		Site:   &openrtb2.Site{},
		Device: &openrtb2.Device{Geo: &openrtb2.Geo{Country: country}},
	}
}

func TestJsonSamples(t *testing.T) {
	adapterstest.RunJSONBidderTest(t, "zeekendtest", newBidder(t, testInfo("", nil)))
}

func TestBuilderRefusesIncompleteConfig(t *testing.T) {
	build := func(endpoint, extraInfo string) error {
		_, err := Builder(openrtb_ext.BidderZeekend, config.Adapter{Endpoint: endpoint, ExtraAdapterInfo: extraInfo}, testServer)
		return err
	}
	assert.EqualError(t, build("", testInfo("", nil)), "zeekend: endpoint is not configured")
	assert.EqualError(t, build(testEndpoint, ""), "zeekend: extra_info is required")

	for name, info := range map[string]string{
		"no key":              testInfo("publisherKey", nil),
		"blank key":           testInfo("publisherKey", "  "),
		"no default price":    testInfo("defaultCpm", nil),
		"zero default price":  testInfo("defaultCpm", 0),
		"zero country price":  testInfo("cpm", map[string]any{"US": 0}),
		"UK is not a code":    testInfo("cpm", map[string]any{"UK": 3}),
		"alpha-3 country":     testInfo("cpm", map[string]any{"USA": 3}),
		"lower-case country":  testInfo("cpm", map[string]any{"us": 3}),
		"no share":            testInfo("share", nil),
		"share above 1":       testInfo("share", 25),
		"no view url":         testInfo("viewUrl", nil),
		"view url not https":  testInfo("viewUrl", "http://view.example/v"),
		"view url with query": testInfo("viewUrl", "https://view.example/v?a=1"),
	} {
		t.Run(name, func(t *testing.T) { assert.Error(t, build(testEndpoint, info)) })
	}
}

// PBS logs a Builder error, so it must never quote the settings.
func TestBuilderErrorsHideTheKey(t *testing.T) {
	for _, info := range []string{
		`{"publisherKey":"secret-value","share":"x"}`,
		`{"publisherKey":"secret-value"`,
		`{"publisherKey":["secret-value"]}`,
		testInfo("publisherKey", "secret-value")[:60],
	} {
		_, err := Builder(openrtb_ext.BidderZeekend, config.Adapter{Endpoint: testEndpoint, ExtraAdapterInfo: info}, testServer)
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "secret")
	}
}

func TestPriceByCountry(t *testing.T) {
	bidder := newBidder(t, testInfo("", nil))
	body := []byte(`{"slotId":"s1","headline":"H","clickUrl":"https://c.example"}`)
	for country, want := range map[string]float64{
		"USA": 4, "US": 4, "GBR": 3, "UK": 3, "CAN": 2.5, "AUS": 2, "DEU": 1.5, "IND": 1.5, "": 1.5, "XXX": 1.5,
	} {
		out, errs := bidder.MakeBids(testRequest(country, "s"), nil, &adapters.ResponseData{StatusCode: 200, Body: body})
		require.Empty(t, errs, country)
		assert.Equal(t, want, out.Bids[0].Bid.Price, country)
	}
}

func TestShareIsPerConversation(t *testing.T) {
	bidder := newBidder(t, testInfo("share", 0.25))
	const conversations = 20000
	sent := 0
	for i := 0; i < conversations; i++ {
		request := testRequest("USA", fmt.Sprintf("chat-%d", i))
		first, errs := bidder.MakeRequests(request, nil)
		if len(first) == 0 {
			require.Len(t, errs, 1)
			assert.Equal(t, errortypes.SeverityWarning, errs[0].(errortypes.Coder).(interface{ Severity() errortypes.Severity }).Severity())
		}
		request.ID = "a later auction in the same conversation"
		again, _ := bidder.MakeRequests(request, nil)
		require.Equal(t, len(first), len(again), "a conversation is always in or always out")
		sent += len(first)
	}
	assert.InDelta(t, 0.25, float64(sent)/conversations, 0.015)
}

func TestShareWithoutSessionUsesTheAuction(t *testing.T) {
	bidder := newBidder(t, testInfo("share", 0.5))
	sent := 0
	for i := 0; i < 4000; i++ {
		request := testRequest("USA", "")
		request.ID = fmt.Sprintf("auction-%d", i)
		out, _ := bidder.MakeRequests(request, nil)
		sent += len(out)
	}
	assert.InDelta(t, 0.5, float64(sent)/4000, 0.04)
}

// A test auction must always reach the sandbox, never our key or server key.
func TestTestAuctionsNeverUseOurKeys(t *testing.T) {
	info := map[string]any{}
	require.NoError(t, json.Unmarshal([]byte(testInfo("share", 0.000001)), &info))
	info["serverKey"] = "server-key"
	raw, _ := json.Marshal(info)
	bidder := newBidder(t, string(raw))

	request := testRequest("USA", "s")
	request.Test = 1
	out, errs := bidder.MakeRequests(request, nil)
	require.Empty(t, errs)
	require.Len(t, out, 1)
	assert.Contains(t, string(out[0].Body), `"publisherKey":"pub_sandbox"`)
	assert.NotContains(t, string(out[0].Body), "test-key")
	assert.Empty(t, out[0].Headers.Get("x-zeekend-server-key"))
}

func TestServerKeyHeader(t *testing.T) {
	out, _ := newBidder(t, testInfo("serverKey", "server-key")).MakeRequests(testRequest("USA", "s"), nil)
	require.Len(t, out, 1)
	assert.Equal(t, "server-key", out[0].Headers.Get("x-zeekend-server-key"))

	out, _ = newBidder(t, testInfo("", nil)).MakeRequests(testRequest("USA", "s"), nil)
	require.Len(t, out, 1)
	assert.NotContains(t, out[0].Headers, http.CanonicalHeaderKey("x-zeekend-server-key"))
}

// Everything that could name a site, an app or a person is marked "LEAK" here.
// None of it may reach Zeekend.
func TestRequestNamesNoSiteOrPerson(t *testing.T) {
	lat, lon := 11.1111, 22.2222
	request := &openrtb2.BidRequest{
		ID: "LEAK-request",
		Imp: []openrtb2.Imp{{
			ID: "LEAK-imp", TagID: "LEAK-tag",
			Native: &openrtb2.Native{Request: testNative},
			Ext:    json.RawMessage(`{"bidder":{"placementId":"p-7f3a","placement":"LEAK-placement"},"gpid":"LEAK-gpid"}`),
		}},
		Site: &openrtb2.Site{
			ID: "LEAK-site", Name: "LEAK-site-name", Domain: "LEAK.example", Page: "https://LEAK.example/c", Ref: "https://LEAK.example",
			Keywords: "LEAK-keywords", Publisher: &openrtb2.Publisher{ID: "LEAK-pub", Name: "LEAK-pub-name", Domain: "LEAK.example"},
			Ext: json.RawMessage(`{"data":{"messages":[{"role":"system","content":"LEAK-system"},{"role":"user","content":"tents"}],"sessionId":"LEAK-session"}}`),
		},
		App: &openrtb2.App{ID: "LEAK-app", Name: "LEAK-app-name", Bundle: "LEAK.bundle", StoreURL: "https://LEAK.example/app"},
		User: &openrtb2.User{ID: "LEAK-user", BuyerUID: "LEAK-buyer", Keywords: "LEAK-user-keywords",
			EIDs: []openrtb2.EID{{Source: "LEAK-source", UIDs: []openrtb2.UID{{ID: "LEAK-eid"}}}}},
		Device: &openrtb2.Device{UA: "LEAK-ua", IP: "LEAK-ip", IPv6: "LEAK-ipv6", IFA: "LEAK-ifa", OS: "android",
			Geo: &openrtb2.Geo{Country: "USA", Region: "LEAK-region", City: "LEAK-city", ZIP: "LEAK-zip", Lat: &lat, Lon: &lon, Type: adcom1.LocationGPS}},
	}
	out, errs := newBidder(t, testInfo("", nil)).MakeRequests(request, nil)
	require.Empty(t, errs)
	require.Len(t, out, 1)

	sent := out[0].Uri + string(out[0].Body) + fmt.Sprint(out[0].Headers)
	assert.NotContains(t, sent, "LEAK")
	assert.NotContains(t, sent, "11.1111")

	var body map[string]any
	require.NoError(t, json.Unmarshal(out[0].Body, &body))
	fields := make([]string, 0, len(body))
	for field := range body {
		fields = append(fields, field)
	}
	assert.ElementsMatch(t, []string{"publisherKey", "placementId", "sessionId", "turn", "country", "platform", "v", "context"}, fields)
}

// Zeekend's own SDK sends at most this much text, counted in characters.
func TestLongTextIsCut(t *testing.T) {
	request := testRequest("USA", "s")
	raw, err := json.Marshal(map[string]any{"bidder": map[string]any{"messages": []map[string]string{
		{"role": "user", "content": strings.Repeat("é", 2001)},
		{"role": "assistant", "content": strings.Repeat("ü", 4001)},
	}}})
	require.NoError(t, err)
	request.Imp[0].Ext = raw
	out, errs := newBidder(t, testInfo("", nil)).MakeRequests(request, nil)
	require.Empty(t, errs)
	require.Len(t, out, 1)

	var body slotRequest
	require.NoError(t, json.Unmarshal(out[0].Body, &body))
	assert.Equal(t, strings.Repeat("é", 2000), body.Context.Question)
	assert.Equal(t, strings.Repeat("ü", 4000), body.Context.Answer)
}

// With several imps, each response is mapped to its call's imp by ImpIDs (the
// JSON harness never passes ImpIDs to MakeBids, so this is tested here).
func TestMakeBidsMapsByImpIDs(t *testing.T) {
	bidder := newBidder(t, testInfo("", nil))
	request := testRequest("USA", "s")
	second := request.Imp[0]
	second.ID = "imp-2"
	request.Imp = append(request.Imp, second)
	resp := &adapters.ResponseData{StatusCode: 200, Body: []byte(`{"slotId":"s1","headline":"H","clickUrl":"https://c.example"}`)}

	out, errs := bidder.MakeBids(request, &adapters.RequestData{ImpIDs: []string{"imp-2"}}, resp)
	require.Empty(t, errs)
	assert.Equal(t, "imp-2", out.Bids[0].Bid.ImpID)

	_, errs = bidder.MakeBids(request, &adapters.RequestData{}, resp)
	assert.Len(t, errs, 1)
	_, errs = bidder.MakeBids(request, &adapters.RequestData{ImpIDs: []string{"imp-9"}}, resp)
	assert.Len(t, errs, 1)
}

// dsp-connector checks this signature, so its test holds the same vector.
func TestSignViewVector(t *testing.T) {
	assert.Equal(t, "d6dadfc0c09dae092ff59f271d3b28be", signView("test-key", "slot_k29fj2mx1p", "example-1a2b3c4d", "4"))
}

// The publisher key is in the request body, and PBS returns request bodies in
// debug output unless the bidder forbids it.
func TestShipsDisabledWithDebugOff(t *testing.T) {
	raw, err := os.ReadFile("../../static/bidder-info/zeekend.yaml")
	require.NoError(t, err)
	var info config.BidderInfo
	require.NoError(t, yaml.Unmarshal(raw, &info))
	assert.True(t, info.Disabled)
	require.NotNil(t, info.Debug)
	assert.False(t, info.Debug.Allow)
}

func TestPlatform(t *testing.T) {
	for os, want := range map[string]string{"iOS": "ios", "iPadOS": "ios", "Android": "android", "": "web", "other": "web"} {
		assert.Equal(t, want, platform(&openrtb2.BidRequest{App: &openrtb2.App{}, Device: &openrtb2.Device{OS: os}}), os)
	}
	assert.Equal(t, "web", platform(&openrtb2.BidRequest{Site: &openrtb2.Site{}, Device: &openrtb2.Device{OS: "iOS"}}))
}
