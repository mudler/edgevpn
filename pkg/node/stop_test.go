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

package node_test

import (
	"context"
	"errors"
	"time"

	"github.com/ipfs/go-log"
	"github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/peer"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/mudler/edgevpn/pkg/blockchain"
	"github.com/mudler/edgevpn/pkg/logger"
	. "github.com/mudler/edgevpn/pkg/node"
)

// dialNode tries to open a connection to a node from a new host.
func dialNode(addrs peer.AddrInfo) error {
	GinkgoHelper()
	h, err := libp2p.New(libp2p.NoListenAddrs)
	Expect(err).ToNot(HaveOccurred())
	defer h.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return h.Connect(ctx, addrs)
}

var _ = Describe("Stopping a node", func() {
	var ctx context.Context
	var cancel context.CancelFunc

	newNode := func(services ...NetworkService) *Node {
		GinkgoHelper()
		n, err := New(
			FromBase64(false, false, GenerateNewConnectionData().Base64(), nil, nil),
			WithStore(&blockchain.MemoryStore{}),
			Logger(logger.New(log.LevelFatal)),
			ListenAddresses("/ip4/127.0.0.1/tcp/0"),
			WithNetworkService(services...),
		)
		Expect(err).ToNot(HaveOccurred())
		return n
	}
	addrs := func(n *Node) peer.AddrInfo {
		return peer.AddrInfo{ID: n.Host().ID(), Addrs: n.Host().Addrs()}
	}

	BeforeEach(func() {
		ctx, cancel = context.WithCancel(context.Background())
		DeferCleanup(cancel)
	})

	It("closes the host when the context is cancelled after Start returned", func() {
		n := newNode()
		Expect(n.Start(ctx)).To(Succeed())
		info := addrs(n)
		Expect(dialNode(info)).To(Succeed())

		cancel()

		Eventually(func() error { return dialNode(info) }, 10*time.Second, 100*time.Millisecond).ShouldNot(Succeed())
	})

	It("has closed the host when Start returns because of the context", func() {
		running := make(chan peer.AddrInfo, 1)
		n := newNode(func(ctx context.Context, _ Config, n *Node, _ *blockchain.Ledger) error {
			running <- addrs(n)
			<-ctx.Done()
			return nil
		})
		done := make(chan error, 1)
		go func() { done <- n.Start(ctx) }()
		var info peer.AddrInfo
		Eventually(running, 10*time.Second).Should(Receive(&info))
		Expect(dialNode(info)).To(Succeed())

		cancel()

		Eventually(done, 10*time.Second).Should(Receive(BeNil()))
		Expect(dialNode(info)).ToNot(Succeed())
	})

	It("has closed the host when Start returns the error of a service", func() {
		failure := errors.New("no interface")
		var info peer.AddrInfo
		n := newNode(func(_ context.Context, _ Config, n *Node, _ *blockchain.Ledger) error {
			info = addrs(n)
			return failure
		})

		Expect(n.Start(ctx)).To(MatchError(failure))

		Expect(info.Addrs).ToNot(BeEmpty())
		Expect(dialNode(info)).ToNot(Succeed())
	})
})
