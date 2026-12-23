// Package zeekend adapts Zeekend, a REST ad API for AI conversations, to
// Prebid Server (HOL-236). It is not an OpenRTB bidder: each native imp
// becomes one POST /v1/slot, and the placement that comes back becomes a
// native bid. Spec: https://zeekend.com/docs/rest-api.
//
// What differs from a normal bidder:
//
//   - The response has no bid price ("price" is the product's shop price), so
//     the bid carries a CPM from extra_info, chosen by the user's country.
//   - Only a share of conversations is sent (extra_info "share"). The choice
//     is made per conversation, because Zeekend paces ads per conversation.
//   - An impression counts only when it is reported to POST /v1/event with the
//     publisher key, after the ad was 50% visible for one second. The key must
//     not reach a browser, so the ad carries a viewable tracker (event 2) that
//     points at dsp-connector (extra_info "viewUrl"), which sends the report.
//     The tracker is signed with the publisher key, so the connector can tell
//     our trackers from made-up ones.
//
// The request carries the last question and its answer, a hashed conversation
// id, the turn, the country and the platform. It never carries a domain, page,
// app, user id, IP address or placement id of ours: only the Stored Imp's
// opaque placementId names the surface.
//
// The publisher key travels in the request body, which PBS would print in its
// debug output. static/bidder-info/zeekend.yaml turns debug off for that.
package zeekend

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/prebid/openrtb/v20/native1"
	nativeRequest "github.com/prebid/openrtb/v20/native1/request"
	nativeResponse "github.com/prebid/openrtb/v20/native1/response"
	"github.com/prebid/openrtb/v20/openrtb2"
	"golang.org/x/text/language"

	"github.com/prebid/prebid-server/v4/adapters"
	"github.com/prebid/prebid-server/v4/config"
	"github.com/prebid/prebid-server/v4/errortypes"
	"github.com/prebid/prebid-server/v4/openrtb_ext"
	"github.com/prebid/prebid-server/v4/util/jsonutil"
)

const (
	// clientVersion identifies this integration to Zeekend. A name first: a
	// bare number is read as their own SDK's version.
	clientVersion = "tpc-prebid-server/1"
	// sandboxKey is Zeekend's public test key. It bills nobody.
	sandboxKey = "pub_sandbox"
	// The most text Zeekend's own SDK sends, in characters (trimContext in
	// @zeekend/sdk 0.8.6). The REST docs give no limit.
	maxQuestion = 2000
	maxAnswer   = 4000
)

type extraInfo struct {
	PublisherKey string `json:"publisherKey"`
	// ServerKey is optional. Once it is sent, Zeekend can require it on every
	// call, including the connector's impression reports.
	ServerKey string `json:"serverKey"`
	// CPM is USD per thousand impressions by ISO 3166-1 alpha-2 country.
	CPM map[string]float64 `json:"cpm"`
	// DefaultCPM applies to every other country and to an unknown one.
	DefaultCPM float64 `json:"defaultCpm"`
	// Share is the part of conversations sent to Zeekend, above 0 up to 1.
	Share   float64 `json:"share"`
	ViewURL string  `json:"viewUrl"`
}

type adapter struct {
	endpoint string
	info     extraInfo
}

// Builder builds the Zeekend adapter. It only runs when the bidder is enabled,
// and every setting is mandatory except serverKey and cpm: a missing one would
// cost money silently (no price, no reported impression, too many calls).
func Builder(_ openrtb_ext.BidderName, cfg config.Adapter, _ config.Server) (adapters.Bidder, error) {
	if strings.TrimSpace(cfg.Endpoint) == "" {
		return nil, errors.New("zeekend: endpoint is not configured")
	}
	if cfg.ExtraAdapterInfo == "" {
		return nil, errors.New("zeekend: extra_info is required")
	}
	var info extraInfo
	if err := jsonutil.Unmarshal([]byte(cfg.ExtraAdapterInfo), &info); err != nil {
		// The decoder's message can quote the input, which holds the key.
		return nil, errors.New("zeekend: extra_info is not valid JSON for this bidder")
	}
	info.PublisherKey = strings.TrimSpace(info.PublisherKey)
	info.ServerKey = strings.TrimSpace(info.ServerKey)
	if info.PublisherKey == "" {
		return nil, errors.New("zeekend: extra_info must set publisherKey")
	}
	if info.DefaultCPM <= 0 {
		return nil, errors.New("zeekend: extra_info must set defaultCpm above 0")
	}
	for country, cpm := range info.CPM {
		if country == "" || alpha2Country(country) != country {
			return nil, fmt.Errorf("zeekend: extra_info cpm has %q, want an ISO 3166-1 alpha-2 country such as GB", country)
		}
		if cpm <= 0 {
			return nil, fmt.Errorf("zeekend: extra_info cpm for %s must be above 0", country)
		}
	}
	if info.Share <= 0 || info.Share > 1 {
		return nil, errors.New("zeekend: extra_info must set share above 0 and up to 1")
	}
	if !isHTTPS(info.ViewURL) || strings.ContainsAny(info.ViewURL, "?#") {
		return nil, errors.New("zeekend: extra_info must set viewUrl to an https URL without a query")
	}
	return &adapter{endpoint: cfg.Endpoint, info: info}, nil
}

// slotRequest is the body of POST /v1/slot.
type slotRequest struct {
	PublisherKey string      `json:"publisherKey"`
	PlacementID  string      `json:"placementId,omitempty"`
	SessionID    string      `json:"sessionId,omitempty"`
	Turn         int         `json:"turn,omitempty"`
	Country      string      `json:"country,omitempty"`
	Platform     string      `json:"platform"`
	Version      string      `json:"v"`
	Context      slotContext `json:"context"`
}

type slotContext struct {
	Type           string `json:"type"`
	Question       string `json:"question"`
	Answer         string `json:"answer,omitempty"`
	ConversationID string `json:"conversationId,omitempty"`
}

// siteExt is the bidder-scoped first-party data our bundles send.
type siteExt struct {
	Data struct {
		Messages  []openrtb_ext.ZeekendMessage `json:"messages"`
		SessionID string                       `json:"sessionId"`
		Turn      int                          `json:"turn"`
	} `json:"data"`
}

func (a *adapter) MakeRequests(request *openrtb2.BidRequest, _ *adapters.ExtraRequestInfo) ([]*adapters.RequestData, []error) {
	if request.Regs != nil && request.Regs.COPPA == 1 {
		return nil, []error{&errortypes.BadInput{Message: "zeekend: child-directed requests are not sent"}}
	}

	var fpd siteExt
	if request.Site != nil && len(request.Site.Ext) > 0 {
		// Unreadable first-party data is not fatal: params may still carry
		// the conversation.
		_ = jsonutil.Unmarshal(request.Site.Ext, &fpd)
	}

	headers := http.Header{}
	headers.Set("Content-Type", "application/json")
	headers.Set("Accept", "application/json")
	if a.info.ServerKey != "" && request.Test != 1 {
		headers.Set("x-zeekend-server-key", a.info.ServerKey)
	}

	var errs []error
	var out []*adapters.RequestData
	for i := range request.Imp {
		imp := &request.Imp[i]
		body, err := a.buildBody(request, imp, fpd)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		raw, err := marshalPlain(body)
		if err != nil {
			errs = append(errs, fmt.Errorf("zeekend: failed to marshal request for imp %s: %w", imp.ID, err))
			continue
		}
		out = append(out, &adapters.RequestData{
			Method:  http.MethodPost,
			Uri:     a.endpoint,
			Body:    raw,
			Headers: headers.Clone(),
			ImpIDs:  []string{imp.ID},
		})
	}
	return out, errs
}

func (a *adapter) buildBody(request *openrtb2.BidRequest, imp *openrtb2.Imp, fpd siteExt) (*slotRequest, error) {
	if imp.Native == nil {
		return nil, &errortypes.BadInput{Message: fmt.Sprintf("zeekend: imp %s has no native object", imp.ID)}
	}
	params, err := readParams(imp)
	if err != nil {
		return nil, err
	}

	messages := params.Messages
	if len(messages) == 0 {
		messages = fpd.Data.Messages
	}
	question, answer, userTurns := lastExchange(messages)
	if question == "" {
		return nil, skip("zeekend: imp %s has no question to match an ad to", imp.ID)
	}

	session := firstNonBlank(params.SessionID, fpd.Data.SessionID)
	sampleBy := session
	if sampleBy == "" {
		sampleBy = request.ID
	}
	if request.Test != 1 && !inShare(sampleBy, a.info.Share) {
		return nil, skip("zeekend: imp %s is in a conversation outside the configured share", imp.ID)
	}

	turn := params.Turn
	if turn <= 0 {
		turn = fpd.Data.Turn
	}
	if turn <= 0 {
		turn = userTurns
	}

	key := a.info.PublisherKey
	if request.Test == 1 {
		key = sandboxKey
	}
	conversation := conversationID(session)
	return &slotRequest{
		PublisherKey: key,
		PlacementID:  strings.TrimSpace(params.PlacementID),
		SessionID:    conversation,
		Turn:         turn,
		Country:      userCountry(request),
		Platform:     platform(request),
		Version:      clientVersion,
		Context: slotContext{
			Type:           "conversation",
			Question:       truncate(question, maxQuestion),
			Answer:         truncate(answer, maxAnswer),
			ConversationID: conversation,
		},
	}, nil
}

func readParams(imp *openrtb2.Imp) (openrtb_ext.ImpExtZeekend, error) {
	var params openrtb_ext.ImpExtZeekend
	var ext adapters.ExtImpBidder
	if err := jsonutil.Unmarshal(imp.Ext, &ext); err != nil {
		return params, &errortypes.BadInput{Message: fmt.Sprintf("zeekend: invalid imp.ext for imp %s: %s", imp.ID, err)}
	}
	if err := jsonutil.Unmarshal(ext.Bidder, &params); err != nil {
		return params, &errortypes.BadInput{Message: fmt.Sprintf("zeekend: invalid imp.ext.bidder for imp %s: %s", imp.ID, err)}
	}
	return params, nil
}

// skip is a deliberate no-call. It is a warning, not an error: PBS wants a
// reason when an adapter makes no request, but nothing is wrong.
func skip(format string, args ...any) error {
	return &errortypes.Warning{Message: fmt.Sprintf(format, args...), WarningCode: errortypes.UnknownWarningCode}
}

// lastExchange returns the last user message, the assistant's reply to it if
// there is one, and how many user messages the list holds.
func lastExchange(messages []openrtb_ext.ZeekendMessage) (question, answer string, userTurns int) {
	for _, m := range messages {
		text := strings.TrimSpace(m.Content)
		if text == "" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(m.Role)) {
		case "user":
			question, answer = text, ""
			userTurns++
		case "assistant":
			if question != "" {
				answer = text
			}
		}
	}
	return question, answer, userTurns
}

// inShare reports whether the conversation is one of those we send. The same
// id always gets the same answer, on every host.
func inShare(id string, share float64) bool {
	if share >= 1 {
		return true
	}
	sum := sha256.Sum256([]byte("zeekend-share:" + id))
	return float64(binary.BigEndian.Uint32(sum[:4]))/(1<<32) < share
}

// conversationID hides the publisher's own session id, whose format could name
// the site, behind a stable hash. Empty stays empty.
func conversationID(session string) string {
	if session == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("zeekend-session:" + session))
	return "ses-" + hex.EncodeToString(sum[:12])
}

func userCountry(request *openrtb2.BidRequest) string {
	if request.Device == nil || request.Device.Geo == nil {
		return ""
	}
	return alpha2Country(request.Device.Geo.Country)
}

// alpha2Country converts an ISO-3166-1 country code (alpha-3 as OpenRTB
// specifies, or alpha-2) to alpha-2, or "" when it is not a real country.
func alpha2Country(code string) string {
	code = strings.TrimSpace(code)
	if code == "" {
		return ""
	}
	region, err := language.ParseRegion(code)
	if err != nil || !region.IsCountry() {
		return ""
	}
	return region.Canonicalize().String() // "UK" parses, but as itself, not GB
}

// platform is "web" for any browser, or the system of an installed app.
func platform(request *openrtb2.BidRequest) string {
	if request.App == nil {
		return "web"
	}
	if request.Device != nil {
		switch strings.ToLower(strings.TrimSpace(request.Device.OS)) {
		case "ios", "ipados":
			return "ios"
		case "android":
			return "android"
		}
	}
	return "web"
}

func (a *adapter) price(country string) float64 {
	if cpm, ok := a.info.CPM[country]; ok {
		return cpm
	}
	return a.info.DefaultCPM
}

// slotResponse is the 200 body of POST /v1/slot. "price" is the product's shop
// price and is left out on purpose.
type slotResponse struct {
	SlotID     string `json:"slotId"`
	Advertiser string `json:"advertiser"`
	Headline   string `json:"headline"`
	Body       string `json:"body"`
	Image      string `json:"image"`
	CTA        string `json:"cta"`
	URL        string `json:"url"`
	ClickURL   string `json:"clickUrl"`
}

func (a *adapter) MakeBids(request *openrtb2.BidRequest, requestData *adapters.RequestData, response *adapters.ResponseData) (*adapters.BidderResponse, []error) {
	if adapters.IsResponseStatusCodeNoContent(response) {
		return nil, nil
	}
	if err := adapters.CheckResponseStatusCodeForErrors(response); err != nil {
		return nil, []error{err}
	}

	var slot slotResponse
	if err := jsonutil.Unmarshal(response.Body, &slot); err != nil {
		return nil, []error{&errortypes.BadServerResponse{Message: fmt.Sprintf("zeekend: failed to parse response: %s", err)}}
	}

	imp, err := impOf(request, requestData)
	if err != nil {
		return nil, []error{err}
	}
	bid, err := a.buildBid(request, imp, slot)
	if err != nil {
		return nil, []error{err}
	}

	bidderResponse := adapters.NewBidderResponseWithBidsCapacity(1)
	bidderResponse.Currency = "USD"
	typed := &adapters.TypedBid{Bid: bid, BidType: openrtb_ext.BidTypeNative}
	if len(bid.ADomain) > 0 {
		typed.BidMeta = &openrtb_ext.ExtBidPrebidMeta{AdvertiserDomains: bid.ADomain}
	}
	bidderResponse.Bids = append(bidderResponse.Bids, typed)
	return bidderResponse, nil
}

// impOf finds the imp a response answers. Each call carries exactly one imp
// (MakeRequests sets ImpIDs); without ImpIDs only a single-imp request maps.
func impOf(request *openrtb2.BidRequest, requestData *adapters.RequestData) (*openrtb2.Imp, error) {
	var id string
	switch {
	case requestData != nil && len(requestData.ImpIDs) == 1:
		id = requestData.ImpIDs[0]
	case len(request.Imp) == 1:
		id = request.Imp[0].ID
	default:
		return nil, &errortypes.BadServerResponse{Message: "zeekend: response does not map to one imp"}
	}
	for i := range request.Imp {
		if request.Imp[i].ID == id && request.Imp[i].Native != nil {
			return &request.Imp[i], nil
		}
	}
	return nil, &errortypes.BadServerResponse{Message: fmt.Sprintf("zeekend: response for unknown imp %q", id)}
}

func (a *adapter) buildBid(request *openrtb2.BidRequest, imp *openrtb2.Imp, slot slotResponse) (*openrtb2.Bid, error) {
	if slot.SlotID == "" {
		return nil, &errortypes.BadServerResponse{Message: "zeekend: placement has no slotId"}
	}
	if slot.Headline == "" {
		return nil, &errortypes.BadServerResponse{Message: fmt.Sprintf("zeekend: placement %s has no headline", slot.SlotID)}
	}
	if !isHTTPS(slot.ClickURL) {
		return nil, &errortypes.BadServerResponse{Message: fmt.Sprintf("zeekend: placement %s has no https clickUrl", slot.SlotID)}
	}
	params, err := readParams(imp)
	if err != nil {
		return nil, err
	}

	price := a.price(userCountry(request))
	viewURL := ""
	if request.Test != 1 {
		viewURL = a.viewURL(slot.SlotID, strings.TrimSpace(params.Placement), price)
	}
	adm, err := buildNativeAdm(imp.Native.Request, slot, viewURL)
	if err != nil {
		return nil, &errortypes.BadServerResponse{Message: fmt.Sprintf("zeekend: placement %s: %s", slot.SlotID, err)}
	}
	return &openrtb2.Bid{
		ID:      slot.SlotID,
		ImpID:   imp.ID,
		Price:   price,
		AdM:     adm,
		ADomain: advertiserDomain(slot.URL),
		CrID:    slot.SlotID,
		MType:   openrtb2.MarkupNative,
	}, nil
}

// viewURL is the connector address the ad's viewable tracker calls:
//
//	<viewUrl>?s=<slot id>&p=<our placement id>&cpm=<price>&k=<signature>
//
// The placement is ours, for our own reporting, and never goes to Zeekend. It
// is empty for resold traffic, which the connector counts from the reseller's
// own notice.
func (a *adapter) viewURL(slotID, placement string, price float64) string {
	cpm := strconv.FormatFloat(price, 'f', -1, 64)
	return a.info.ViewURL + "?s=" + url.QueryEscape(slotID) + "&p=" + url.QueryEscape(placement) +
		"&cpm=" + cpm + "&k=" + signView(a.info.PublisherKey, slotID, placement, cpm)
}

// signView must match dsp-connector's check of the same name.
func signView(key, slotID, placement, cpm string) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte("zeekend-view\n" + slotID + "\n" + placement + "\n" + cpm))
	return hex.EncodeToString(mac.Sum(nil)[:16])
}

func advertiserDomain(productURL string) []string {
	u, err := url.Parse(productURL)
	if err != nil || u.Hostname() == "" {
		return nil
	}
	return []string{strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")}
}

// buildNativeAdm answers the imp's own native request asset by asset, so the
// markup carries the caller's asset ids.
func buildNativeAdm(rawRequest string, slot slotResponse, viewURL string) (string, error) {
	var req nativeRequest.Request
	if err := jsonutil.Unmarshal([]byte(rawRequest), &req); err != nil {
		return "", fmt.Errorf("imp native request is not valid JSON: %s", err)
	}
	if len(req.Assets) == 0 {
		// Prebid.js 1.1-style wrapper {"native":{...}}.
		var wrapped struct {
			Native nativeRequest.Request `json:"native"`
		}
		if err := jsonutil.Unmarshal([]byte(rawRequest), &wrapped); err == nil {
			req = wrapped.Native
		}
	}

	resp := nativeResponse.Response{Ver: "1.2", Link: nativeResponse.Link{URL: slot.ClickURL}}
	if viewURL != "" {
		resp.EventTrackers = []nativeResponse.EventTracker{{
			Event:  native1.EventTypeViewableMRC50,
			Method: native1.EventTrackingMethodImage,
			URL:    viewURL,
		}}
	}
	for _, want := range req.Assets {
		id := want.ID
		var asset *nativeResponse.Asset
		switch {
		case want.Title != nil:
			asset = &nativeResponse.Asset{ID: &id, Title: &nativeResponse.Title{Text: truncate(slot.Headline, want.Title.Len)}}
		case want.Img != nil && want.Img.Type == native1.ImageAssetTypeMain && isHTTPS(slot.Image):
			asset = &nativeResponse.Asset{ID: &id, Img: &nativeResponse.Image{Type: native1.ImageAssetTypeMain, URL: slot.Image}}
		case want.Data != nil:
			var value string
			switch want.Data.Type {
			case native1.DataAssetTypeDesc:
				value = slot.Body
			case native1.DataAssetTypeSponsored:
				value = slot.Advertiser
			case native1.DataAssetTypeCTAText:
				value = slot.CTA
			}
			if value != "" {
				asset = &nativeResponse.Asset{ID: &id, Data: &nativeResponse.Data{Value: truncate(value, want.Data.Len)}}
			}
		}
		if asset != nil {
			resp.Assets = append(resp.Assets, *asset)
		} else if want.Required == 1 {
			return "", fmt.Errorf("required asset %d cannot be filled", id)
		}
	}
	if len(resp.Assets) == 0 {
		return "", errors.New("no requested asset could be filled")
	}

	out, err := marshalPlain(resp)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func firstNonBlank(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

func isHTTPS(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Host != ""
}

// truncate cuts s to at most n runes; n <= 0 means no limit. A Native
// request's len is a maximum character count.
func truncate(s string, n int64) string {
	if n <= 0 || int64(utf8.RuneCountInString(s)) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// marshalPlain encodes without HTML escaping, so "&" in a tracking URL stays
// "&".
func marshalPlain(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}
