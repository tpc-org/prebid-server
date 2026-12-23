package openrtb_ext

// ImpExtZeekend defines the Zeekend imp params (HOL-236).
//
// Static, from the Stored Imp (or dsp-connector's params for resold traffic):
//   - PlacementID is the label Zeekend sees. It must be opaque: never a site,
//     app or partner name.
//   - Placement is our own placement id, used only in our view tracker. It is
//     never sent to Zeekend, and stays empty for resold traffic.
//
// Dynamic: Messages, SessionID and Turn. Our bundles send them as
// bidder-scoped first-party data (site.ext.data) instead; dsp-connector sends
// them here. Params win when both exist.
//
// Nothing is "required" in static/bidder-params/zeekend.json, and nothing may
// be: PBS validates params before the adapter runs, and an absent required
// field rejects the whole imp, every other bidder on it included.
type ImpExtZeekend struct {
	PlacementID string           `json:"placementId,omitempty"`
	Placement   string           `json:"placement,omitempty"`
	Messages    []ZeekendMessage `json:"messages,omitempty"`
	SessionID   string           `json:"sessionId,omitempty"`
	Turn        int              `json:"turn,omitempty"`
}

// ZeekendMessage is one conversation turn. Only the user and assistant roles
// are used.
type ZeekendMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}
