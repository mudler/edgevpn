package api

import (
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/network"
	ma "github.com/multiformats/go-multiaddr"
)

const (
	directAddr  = "/ip4/192.0.2.10/udp/4001/quic-v1"
	directAddr2 = "/ip4/192.0.2.11/tcp/4001"
	relayAddr   = "/ip4/198.51.100.7/tcp/4001/p2p/12D3KooWMvyvKxYcy9mjbFbXcogFSCvENzQ62ogRxHKZaksFCkAp/p2p-circuit"
	relayAddr2  = "/ip4/198.51.100.8/tcp/4001/p2p/12D3KooWMvyvKxYcy9mjbFbXcogFSCvENzQ62ogRxHKZaksFCkAp/p2p-circuit"
)

func TestDescribeConnection(t *testing.T) {
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	conn := func(addr string, limited bool, age time.Duration) connInfo {
		return connInfo{remote: ma.StringCast(addr), limited: limited, opened: start.Add(-age)}
	}

	for _, tt := range []struct {
		name       string
		conns      []connInfo
		kind, addr string
	}{
		{name: "no connections"},
		{
			name:  "direct",
			conns: []connInfo{conn(directAddr, false, 0)},
			kind:  "direct", addr: directAddr,
		},
		{
			name:  "relayed by address",
			conns: []connInfo{conn(relayAddr, false, 0)},
			kind:  "relayed", addr: relayAddr,
		},
		{
			name:  "relayed because limited",
			conns: []connInfo{conn(directAddr, true, 0)},
			kind:  "relayed", addr: directAddr,
		},
		{
			name:  "direct wins over an older relayed connection",
			conns: []connInfo{conn(relayAddr, true, time.Hour), conn(directAddr, false, 0)},
			kind:  "direct", addr: directAddr,
		},
		{
			name:  "direct wins when listed first",
			conns: []connInfo{conn(directAddr, false, 0), conn(relayAddr, true, time.Hour)},
			kind:  "direct", addr: directAddr,
		},
		{
			name:  "oldest direct",
			conns: []connInfo{conn(directAddr, false, time.Minute), conn(directAddr2, false, time.Hour)},
			kind:  "direct", addr: directAddr2,
		},
		{
			name:  "oldest relayed",
			conns: []connInfo{conn(relayAddr, true, time.Hour), conn(relayAddr2, true, time.Minute)},
			kind:  "relayed", addr: relayAddr,
		},
		{
			name:  "connection without an address",
			conns: []connInfo{{opened: start}},
			kind:  "direct",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			kind, addr := describeConnection(tt.conns)
			if kind != tt.kind || addr != tt.addr {
				t.Errorf("got (%q, %q), want (%q, %q)", kind, addr, tt.kind, tt.addr)
			}
		})
	}
}

// fakeConn is a connection with only the methods connInfos calls.
type fakeConn struct {
	network.Conn
	remote ma.Multiaddr
	stat   network.ConnStats
	closed bool
}

func (c fakeConn) RemoteMultiaddr() ma.Multiaddr { return c.remote }
func (c fakeConn) Stat() network.ConnStats       { return c.stat }
func (c fakeConn) IsClosed() bool                { return c.closed }

func TestConnInfosSkipsClosedConnections(t *testing.T) {
	opened := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	stats := network.ConnStats{Stats: network.Stats{Opened: opened, Limited: true}}

	got := connInfos([]network.Conn{
		fakeConn{remote: ma.StringCast(directAddr), closed: true},
		fakeConn{remote: ma.StringCast(relayAddr), stat: stats},
	})

	if len(got) != 1 {
		t.Fatalf("got %d connections, want only the open one", len(got))
	}
	if c := got[0]; c.remote.String() != relayAddr || !c.limited || !c.opened.Equal(opened) {
		t.Errorf("got %+v, want the open relayed connection", c)
	}
}
