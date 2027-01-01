package api

import (
	"time"

	"github.com/libp2p/go-libp2p/core/network"
	apiTypes "github.com/mudler/edgevpn/api/types"
	"github.com/mudler/edgevpn/pkg/blockchain"
	ma "github.com/multiformats/go-multiaddr"
)

// connInfo is the part of a libp2p connection that describeConnection needs.
type connInfo struct {
	remote  ma.Multiaddr
	limited bool
	opened  time.Time
}

// connInfos describes the open connections among conns. libp2p can still list
// a connection for a moment after it has closed.
func connInfos(conns []network.Conn) []connInfo {
	infos := make([]connInfo, 0, len(conns))
	for _, c := range conns {
		if c.IsClosed() {
			continue
		}
		stat := c.Stat()
		infos = append(infos, connInfo{remote: c.RemoteMultiaddr(), limited: stat.Limited, opened: stat.Opened})
	}
	return infos
}

// relayed reports whether the connection goes through a relay. libp2p marks
// a connection as limited only when the relay sets limits, so the address is
// checked for a relay hop as well.
func (c connInfo) relayed() bool {
	if c.limited {
		return true
	}
	if c.remote == nil {
		return false
	}
	for _, p := range c.remote.Protocols() {
		if p.Code == ma.P_CIRCUIT {
			return true
		}
	}
	return false
}

// describeConnection returns the kind and the remote address of the
// connection that represents a peer: the oldest direct one, or the oldest
// relayed one when none is direct. Both are empty when conns is empty.
func describeConnection(conns []connInfo) (kind, remoteAddress string) {
	var best *connInfo
	for i := range conns {
		c := &conns[i]
		if best == nil ||
			(best.relayed() && !c.relayed()) ||
			(best.relayed() == c.relayed() && c.opened.Before(best.opened)) {
			best = c
		}
	}
	if best == nil {
		return "", ""
	}

	kind = apiTypes.ConnectionDirect
	if best.relayed() {
		kind = apiTypes.ConnectionRelayed
	}
	if best.remote != nil {
		remoteAddress = best.remote.String()
	}
	return kind, remoteAddress
}

// lastSeen returns the time of a peer's healthcheck in the ledger, or nil
// when there is none or it is not a valid time.
func lastSeen(healthchecks map[string]blockchain.Data, peerID string) *time.Time {
	healthcheck, ok := healthchecks[peerID]
	if !ok {
		return nil
	}
	var s string
	if err := healthcheck.Unmarshal(&s); err != nil {
		return nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil || t.IsZero() {
		return nil
	}
	// time.Parse accepts some times that cannot be encoded as JSON, such as
	// one with a 24 hour offset. One of those would fail the whole response.
	if _, err := t.MarshalJSON(); err != nil {
		return nil
	}
	return &t
}
