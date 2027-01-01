/*
Copyright © 2021-2022 Ettore Di Giacinto <mudler@mocaccino.org>
Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at
    http://www.apache.org/licenses/LICENSE-2.0
Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/ioutil"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/ipfs/go-log"
	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/metrics"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	p2pprotocol "github.com/libp2p/go-libp2p/core/protocol"
	. "github.com/mudler/edgevpn/api"
	client "github.com/mudler/edgevpn/api/client"
	apiTypes "github.com/mudler/edgevpn/api/types"
	"github.com/mudler/edgevpn/pkg/blockchain"
	"github.com/mudler/edgevpn/pkg/logger"
	"github.com/mudler/edgevpn/pkg/node"
	"github.com/mudler/edgevpn/pkg/protocol"
	"github.com/mudler/edgevpn/pkg/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// startLocalNode starts a node that listens on loopback only and discovers
// nobody, so a test decides which nodes are connected.
func startLocalNode(ctx context.Context, token string) *node.Node {
	GinkgoHelper()
	n, err := node.New(
		node.FromBase64(false, false, token, nil, nil),
		node.WithStore(&blockchain.MemoryStore{}),
		node.Logger(logger.New(log.LevelFatal)),
		node.ListenAddresses("/ip4/127.0.0.1/tcp/0"),
	)
	Expect(err).ToNot(HaveOccurred())
	// Cancelling ctx does not close the host.
	DeferCleanup(func() {
		if n.Host() != nil {
			Expect(n.Host().Close()).To(Succeed())
		}
	})
	Expect(n.Start(ctx)).To(Succeed())
	return n
}

// addToLedger writes one entry to the ledger of n.
func addToLedger(n *node.Node, bucket, key string, value interface{}) {
	GinkgoHelper()
	ledger, err := n.Ledger()
	Expect(err).ToNot(HaveOccurred())
	ledger.Add(bucket, map[string]interface{}{key: value})
}

// serveAPI serves the API of n on a unix socket until the test ends. The
// returned function requests a path and gives the status code and the body.
func serveAPI(ctx context.Context, n *node.Node, bwc metrics.Reporter) func(path string) (int, []byte) {
	GinkgoHelper()
	socket := filepath.Join(GinkgoT().TempDir(), "socket")
	go func() {
		defer GinkgoRecover()
		Expect(API(ctx, "unix://"+socket, 10*time.Second, 20*time.Second, n, bwc, false)).To(Succeed())
	}()

	httpc := &http.Client{Transport: &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		},
	}}
	get := func(path string) (int, []byte, error) {
		resp, err := httpc.Get("http://unix" + path)
		if err != nil {
			return 0, nil, err
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		return resp.StatusCode, body, err
	}
	// The API answers with an error until the node has joined its message room.
	Eventually(func() (int, error) {
		code, _, err := get("/api/summary")
		return code, err
	}, 10*time.Second, 100*time.Millisecond).Should(Equal(http.StatusOK))

	return func(path string) (int, []byte) {
		GinkgoHelper()
		code, body, err := get(path)
		Expect(err).ToNot(HaveOccurred())
		return code, body
	}
}

var _ = Describe("API", func() {

	Context("Binds on socket", func() {
		It("sets data to the API", func() {
			d, _ := ioutil.TempDir("", "xxx")
			defer os.RemoveAll(d)
			os.MkdirAll(d, os.ModePerm)
			socket := filepath.Join(d, "socket")

			c := client.NewClient(client.WithHost("unix://" + socket))

			token := node.GenerateNewConnectionData().Base64()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			l := node.Logger(logger.New(log.LevelFatal))

			e, _ := node.New(node.FromBase64(true, true, token, nil, nil), node.WithStore(&blockchain.MemoryStore{}), l)
			e.Start(ctx)

			e2, _ := node.New(node.FromBase64(true, true, token, nil, nil), node.WithStore(&blockchain.MemoryStore{}), l)
			e2.Start(ctx)

			go func() {
				err := API(ctx, fmt.Sprintf("unix://%s", socket), 10*time.Second, 20*time.Second, e, nil, false)
				Expect(err).ToNot(HaveOccurred())
			}()

			Eventually(func() error {
				return c.Put("b", "f", "bar")
			}, 10*time.Second, 1*time.Second).ShouldNot(HaveOccurred())

			Eventually(c.GetBuckets, 100*time.Second, 1*time.Second).Should(ContainElement("b"))

			Eventually(func() string {
				d, err := c.GetBucketKey("b", "f")
				if err != nil {
					fmt.Println(err)
				}
				var s string

				d.Unmarshal(&s)
				return s
			}, 10*time.Second, 1*time.Second).Should(Equal("bar"))
		})

		It("applies hardened permissions to the socket file", func() {
			d, _ := ioutil.TempDir("", "xxx-perm")
			defer os.RemoveAll(d)
			socket := filepath.Join(d, "socket")

			token := node.GenerateNewConnectionData().Base64()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			l := node.Logger(logger.New(log.LevelFatal))
			e, _ := node.New(node.FromBase64(true, true, token, nil, nil), node.WithStore(&blockchain.MemoryStore{}), l)
			e.Start(ctx)

			go func() {
				_ = API(ctx, "unix://"+socket, 10*time.Second, 20*time.Second, e, nil, false)
			}()

			// Wait for the socket to actually appear before asserting on perms.
			Eventually(func() error {
				_, err := os.Stat(socket)
				return err
			}, 5*time.Second, 100*time.Millisecond).ShouldNot(HaveOccurred())

			fi, err := os.Stat(socket)
			Expect(err).ToNot(HaveOccurred())
			// We must NOT be world-writable; that's the entire point of moving
			// off 127.0.0.1. Owner+group RW (0660) is the documented default.
			Expect(fi.Mode().Perm() & 0o002).To(Equal(os.FileMode(0)),
				"socket must not be world-writable, got mode %o", fi.Mode().Perm())
			Expect(fi.Mode()&os.ModeSocket).ToNot(Equal(os.FileMode(0)),
				"file must be a unix socket")
		})

		It("reaps a stale socket file from a previous run", func() {
			d, _ := ioutil.TempDir("", "xxx-stale")
			defer os.RemoveAll(d)
			socket := filepath.Join(d, "socket")

			// Simulate a crashed previous instance by binding+closing
			// a socket at the target path. net.Listen would otherwise
			// fail with "address already in use" on the second bind.
			pre, err := net.Listen("unix", socket)
			Expect(err).ToNot(HaveOccurred())
			pre.Close() // leaves the file on disk

			token := node.GenerateNewConnectionData().Base64()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			l := node.Logger(logger.New(log.LevelFatal))
			e, _ := node.New(node.FromBase64(true, true, token, nil, nil), node.WithStore(&blockchain.MemoryStore{}), l)
			e.Start(ctx)

			started := make(chan error, 1)
			go func() {
				started <- API(ctx, "unix://"+socket, 10*time.Second, 20*time.Second, e, nil, false)
			}()

			c := client.NewClient(client.WithHost("unix://" + socket))
			// Successful Put proves the listener is up on the reused
			// path; checking err==nil is the cleanest signal because
			// GetBuckets returns an empty slice (not an error) when
			// the ledger has no entries yet.
			Eventually(func() error {
				return c.Put("stale", "key", "v")
			}, 5*time.Second, 100*time.Millisecond).ShouldNot(HaveOccurred())
			_ = started
		})
	})

	Context("Bandwidth metrics", func() {
		It("keys per-peer bandwidth by a base58 peer ID", func() {
			d, _ := ioutil.TempDir("", "xxx-metrics")
			defer os.RemoveAll(d)
			socket := filepath.Join(d, "socket")

			token := node.GenerateNewConnectionData().Base64()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			l := node.Logger(logger.New(log.LevelFatal))
			e, _ := node.New(node.FromBase64(true, true, token, nil, nil), node.WithStore(&blockchain.MemoryStore{}), l)
			e.Start(ctx)

			// Record traffic for one known peer on one known protocol, so both
			// metrics maps have a key we can predict exactly.
			priv, _, err := crypto.GenerateKeyPair(crypto.Ed25519, -1)
			Expect(err).ToNot(HaveOccurred())
			pid, err := peer.IDFromPrivateKey(priv)
			Expect(err).ToNot(HaveOccurred())

			bwc := metrics.NewBandwidthCounter()
			bwc.LogSentMessageStream(1024, p2pprotocol.ID("/edgevpn/0.1"), pid)
			bwc.LogRecvMessageStream(2048, p2pprotocol.ID("/edgevpn/0.1"), pid)

			go func() {
				_ = API(ctx, "unix://"+socket, 10*time.Second, 20*time.Second, e, bwc, false)
			}()

			httpc := &http.Client{Transport: &http.Transport{
				DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					return (&net.Dialer{}).DialContext(ctx, "unix", socket)
				},
			}}
			get := func(path string) (map[string]json.RawMessage, error) {
				resp, err := httpc.Get("http://unix" + path)
				if err != nil {
					return nil, err
				}
				defer resp.Body.Close()
				out := map[string]json.RawMessage{}
				return out, json.NewDecoder(resp.Body).Decode(&out)
			}

			peers := map[string]json.RawMessage{}
			Eventually(func() error {
				var err error
				peers, err = get("/api/metrics/peer")
				return err
			}, 10*time.Second, 200*time.Millisecond).ShouldNot(HaveOccurred())

			// peer.ID is a string type holding raw multihash bytes, so a map
			// keyed by it marshals to unreadable, lossy keys unless the handler
			// converts them. Every key must be a peer ID the rest of the API
			// (and the UI) can match against.
			Expect(peers).To(HaveKey(pid.String()))
			for k := range peers {
				decoded, decodeErr := peer.Decode(k)
				Expect(decodeErr).ToNot(HaveOccurred(), "key %q is not a peer ID", k)
				Expect(decoded).To(Equal(pid))
			}

			// protocol.ID is a string type too, but its value already *is* the
			// readable protocol path, so those keys need no conversion.
			protos, err := get("/api/metrics/protocol")
			Expect(err).ToNot(HaveOccurred())
			Expect(protos).To(HaveKey("/edgevpn/0.1"))
		})

		It("reports the bandwidth of a single peer by its base58 peer ID", func() {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			priv, _, err := crypto.GenerateKeyPair(crypto.Ed25519, -1)
			Expect(err).ToNot(HaveOccurred())
			pid, err := peer.IDFromPrivateKey(priv)
			Expect(err).ToNot(HaveOccurred())

			bwc := metrics.NewBandwidthCounter()
			// The counter's totals are updated by a background sweep that runs
			// once a second, so keep sending until they show up.
			get := serveAPI(ctx, startLocalNode(ctx, node.GenerateNewConnectionData().Base64()), bwc)
			Eventually(func(g Gomega) {
				bwc.LogSentMessageStream(1024, p2pprotocol.ID("/edgevpn/0.1"), pid)
				code, body := get("/api/metrics/peer/" + pid.String())
				g.Expect(code).To(Equal(http.StatusOK))
				stats := metrics.Stats{}
				g.Expect(json.Unmarshal(body, &stats)).To(Succeed())
				g.Expect(stats.TotalOut).To(BeNumerically(">=", 1024))
			}, 10*time.Second, 200*time.Millisecond).Should(Succeed())
		})

		It("rejects an invalid peer ID", func() {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			get := serveAPI(ctx, startLocalNode(ctx, node.GenerateNewConnectionData().Base64()), metrics.NewBandwidthCounter())
			code, _ := get("/api/metrics/peer/not-a-peer-id")
			Expect(code).To(Equal(http.StatusBadRequest))
		})
	})

	Context("Machines", func() {
		var (
			ctx    context.Context
			e, e2  *node.Node
			get    func(path string) (int, []byte)
			remote types.Machine
		)

		BeforeEach(func() {
			var cancel context.CancelFunc
			ctx, cancel = context.WithCancel(context.Background())
			DeferCleanup(cancel)

			token := node.GenerateNewConnectionData().Base64()
			e, e2 = startLocalNode(ctx, token), startLocalNode(ctx, token)
			get = serveAPI(ctx, e, nil)

			remote = types.Machine{PeerID: e2.Host().ID().String(), Hostname: "second", Address: "10.1.0.2"}
			addToLedger(e, protocol.MachinesLedgerKey, remote.Address, remote)
		})

		connect := func() {
			GinkgoHelper()
			Expect(e.Host().Connect(ctx, peer.AddrInfo{ID: e2.Host().ID(), Addrs: e2.Host().Addrs()})).To(Succeed())
			Expect(e.Host().Network().Connectedness(e2.Host().ID())).To(Equal(network.Connected))
		}

		machines := func() []apiTypes.Machine {
			GinkgoHelper()
			code, body := get("/api/machines")
			Expect(code).To(Equal(http.StatusOK))
			list := []apiTypes.Machine{}
			Expect(json.Unmarshal(body, &list)).To(Succeed())
			return list
		}

		It("reports a machine with an open connection as connected", func() {
			connect()

			list := machines()
			Expect(list).To(HaveLen(1))
			Expect(list[0].Machine).To(Equal(remote))
			Expect(list[0].Connected).To(BeTrue())
			Expect(list[0].Connection).To(Equal("direct"))
			remoteAddrs := []string{}
			for _, c := range e.Host().Network().ConnsToPeer(e2.Host().ID()) {
				remoteAddrs = append(remoteAddrs, c.RemoteMultiaddr().String())
			}
			Expect(remoteAddrs).To(ContainElement(list[0].RemoteAddress))
		})

		It("reports a machine without a connection as not connected", func() {
			list := machines()
			Expect(list).To(HaveLen(1))
			Expect(list[0].Connected).To(BeFalse())
			Expect(list[0].Connection).To(BeEmpty())
			Expect(list[0].RemoteAddress).To(BeEmpty())
		})

		It("reports when a machine last checked in", func() {
			seen := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
			addToLedger(e, protocol.HealthCheckKey, remote.PeerID, seen.Format(time.RFC3339))

			list := machines()
			Expect(list).To(HaveLen(1))
			Expect(list[0].LastSeen).To(HaveValue(BeTemporally("==", seen)))
		})

		DescribeTable("leaves LastSeen out when it is unknown", func(healthcheck interface{}) {
			if healthcheck != nil {
				addToLedger(e, protocol.HealthCheckKey, remote.PeerID, healthcheck)
			}

			_, body := get("/api/machines")
			list := []map[string]interface{}{}
			Expect(json.Unmarshal(body, &list)).To(Succeed())
			Expect(list).To(HaveLen(1))
			Expect(list[0]).To(HaveKey("Connection"))
			Expect(list[0]).ToNot(HaveKey("LastSeen"))
		},
			Entry("without a healthcheck", nil),
			Entry("with a healthcheck that is not a time", "yesterday"),
			Entry("with a healthcheck that is not a string", 42),
			Entry("with a healthcheck in a timezone that JSON cannot carry", "2026-01-01T12:00:00+24:00"),
		)

		It("still lists a machine whose peer ID is invalid", func() {
			addToLedger(e, protocol.MachinesLedgerKey, remote.Address, types.Machine{PeerID: "not-a-peer-id", Address: remote.Address})

			list := machines()
			Expect(list).To(HaveLen(1))
			Expect(list[0].PeerID).To(Equal("not-a-peer-id"))
			Expect(list[0].Connected).To(BeFalse())
		})
	})
})
