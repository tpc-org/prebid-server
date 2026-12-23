package zeekend

import (
	"encoding/json"
	"testing"

	"github.com/prebid/prebid-server/v4/openrtb_ext"
)

// The schema must accept an empty object: PBS validates params before the
// adapter runs, and a rejected param set drops the whole imp for every bidder.
func TestValidParams(t *testing.T) {
	validator, err := openrtb_ext.NewBidderParamsValidator("../../static/bidder-params")
	if err != nil {
		t.Fatalf("Failed to fetch the json-schemas. %v", err)
	}
	for _, p := range []string{
		`{}`,
		`{"placementId":"p-7f3a","placement":"example-1a2b3c4d"}`,
		`{"placementId":"p-7f3a","messages":[{"role":"user","content":"hi"}],"sessionId":"chat-1","turn":2}`,
		`{"messages":[]}`,
	} {
		if err := validator.Validate(openrtb_ext.BidderZeekend, json.RawMessage(p)); err != nil {
			t.Errorf("Schema rejected zeekend params: %s\n%v", p, err)
		}
	}
}

func TestInvalidParams(t *testing.T) {
	validator, err := openrtb_ext.NewBidderParamsValidator("../../static/bidder-params")
	if err != nil {
		t.Fatalf("Failed to fetch the json-schemas. %v", err)
	}
	for _, p := range []string{
		`null`,
		`"s"`,
		`{"placementId":1}`,
		`{"placement":7}`,
		`{"messages":"hi"}`,
		`{"turn":"three"}`,
	} {
		if err := validator.Validate(openrtb_ext.BidderZeekend, json.RawMessage(p)); err == nil {
			t.Errorf("Schema allowed unexpected params: %s", p)
		}
	}
}
