package config

// FORK-ONLY (TPC): never include in an upstream PR. Guards the `rt` alias of
// Magnite's rubicon adapter (static/bidder-info/rt.yaml, HOL-175): it must
// keep its own XAPI credentials, separate from any TPC-owned Magnite
// connection configured as `rubicon`.

import (
	"testing"

	"github.com/prebid/prebid-server/v4/openrtb_ext"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTPCRTAliasLoadsFromDisk(t *testing.T) {
	infos, err := LoadBidderInfoFromDisk("../static/bidder-info")
	require.NoError(t, err)

	rt, ok := infos["rt"]
	require.True(t, ok, "rt bidder-info missing")
	assert.Equal(t, "rubicon", rt.AliasOf, "rt must stay an alias of rubicon so it tracks upstream")
	assert.True(t, rt.Disabled, "rt ships disabled; pbs-settings enables it")
	assert.Equal(t, AdapterXAPI{Username: "SET_IN_PBS_YAML", Password: "SET_IN_PBS_YAML", Tracker: "SET_IN_PBS_YAML"}, rt.XAPI,
		"rt must define its own xapi placeholders, never inherit rubicon's")
	assert.NotEqual(t, infos["rubicon"].XAPI, rt.XAPI)
}

func TestTPCRTAliasCredentialsStaySeparate(t *testing.T) {
	infos, err := LoadBidderInfoFromDisk("../static/bidder-info")
	require.NoError(t, err)
	fs := BidderInfos{"rubicon": infos["rubicon"], "rt": infos["rt"]}

	ours := AdapterXAPI{Username: "tpc-user", Password: "tpc-pass", Tracker: "tpc-user"}
	theirs := AdapterXAPI{Username: "rt-user", Password: "rt-pass", Tracker: "rt-user"}

	// Both connections configured: each keeps its own credentials.
	merged, err := applyBidderInfoConfigOverrides(nillableFieldBidderInfos{
		"rubicon": {bidderInfo: BidderInfo{XAPI: ours}},
		"rt":      {bidderInfo: BidderInfo{XAPI: theirs}},
	}, fs, openrtb_ext.NormalizeBidderName)
	require.NoError(t, err)
	assert.Equal(t, ours, merged["rubicon"].XAPI)
	assert.Equal(t, theirs, merged["rt"].XAPI)

	// Only TPC's own Magnite credentials set: rt must not pick them up.
	merged, err = applyBidderInfoConfigOverrides(nillableFieldBidderInfos{
		"rubicon": {bidderInfo: BidderInfo{XAPI: ours}},
	}, fs, openrtb_ext.NormalizeBidderName)
	require.NoError(t, err)
	assert.Equal(t, ours, merged["rubicon"].XAPI)
	assert.Equal(t, "SET_IN_PBS_YAML", merged["rt"].XAPI.Username)
}
