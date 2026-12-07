package openrtb_ext

// ImpExtKontext defines the Kontext imp params. Both are static and live in
// the Stored Imp. Neither is required by the schema: PBS validates params
// before the adapter runs, and a required field that is absent rejects the
// whole imp, other bidders included.
type ImpExtKontext struct {
	// SellerID is the publisher's seller_id in sayhola.ai/sellers.json. It
	// becomes the sid of our supply-chain node.
	SellerID string `json:"sellerid,omitempty"`
	// PlacementID is sent as imp.tagid. The adapter cannot see the Stored Imp
	// id itself, so the Stored Imp repeats it here.
	PlacementID string `json:"placementid,omitempty"`
	// RenderNotices is for publishers that call PBS from their own server
	// and render the native markup without firing the bid's nurl and burl
	// (Inline). When set, and the request carries no ext.prebid.channel, the
	// adapter moves nurl and burl into the markup's impression trackers, so
	// whatever renders the ad fires them, followed by our own billing beacon
	// for PlacementID (HOL-207). Never set it on a placement served by a
	// Prebid.js bundle: those fire the notices and the beacon themselves.
	RenderNotices bool `json:"rendernotices,omitempty"`
}
