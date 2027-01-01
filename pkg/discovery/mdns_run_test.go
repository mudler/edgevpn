//go:build !android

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

package discovery_test

import (
	"context"
	"time"

	"github.com/ipfs/go-log"
	"github.com/libp2p/go-libp2p"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	. "github.com/mudler/edgevpn/pkg/discovery"
	"github.com/mudler/edgevpn/pkg/logger"
)

// The Android implementation of MDNS.Run does not start discovery for a host
// that listens on loopback only, which is what this spec uses.
var _ = Describe("Stopping mDNS", func() {
	l := logger.New(log.LevelFatal)

	It("ends mDNS with the context", func() {
		h, err := libp2p.New(libp2p.ListenAddrStrings("/ip4/127.0.0.1/tcp/0"))
		Expect(err).ToNot(HaveOccurred())
		DeferCleanup(h.Close)
		ctx, cancel := context.WithCancel(context.Background())
		DeferCleanup(cancel)

		Expect((&MDNS{DiscoveryServiceTag: "stop-test"}).Run(l, ctx, h)).To(Succeed())
		running := func() int { return goroutinesIn("libp2p/zeroconf") }
		Eventually(running, 5*time.Second).Should(BeNumerically(">", 0))

		cancel()

		Eventually(running, 10*time.Second, 100*time.Millisecond).Should(BeZero())
	})
})
