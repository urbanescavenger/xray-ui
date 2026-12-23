package singbox

import (
	"bytes"
	"xray-ui/util/json_util"
)

type Config struct {
	Log          json_util.RawMessage `json:"log,omitempty"`
	DNS          json_util.RawMessage `json:"dns,omitempty"`
	Inbounds     []InboundConfig      `json:"inbounds"`
	Outbounds    json_util.RawMessage `json:"outbounds,omitempty"`
	Route        json_util.RawMessage `json:"route,omitempty"`
	Experimental json_util.RawMessage `json:"experimental,omitempty"`
}

func (c *Config) Equals(other *Config) bool {
	if len(c.Inbounds) != len(other.Inbounds) {
		return false
	}
	for i := range c.Inbounds {
		if !c.Inbounds[i].Equals(&other.Inbounds[i]) {
			return false
		}
	}
	return bytes.Equal(c.DNS, other.DNS) &&
		bytes.Equal(c.Log, other.Log) &&
		bytes.Equal(c.Outbounds, other.Outbounds) &&
		bytes.Equal(c.Route, other.Route) &&
		bytes.Equal(c.Experimental, other.Experimental)
}
