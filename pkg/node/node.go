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

package node

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/ipfs/go-log"
	"github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/p2p/net/conngater"
	multiaddr "github.com/multiformats/go-multiaddr"

	"github.com/mudler/edgevpn/pkg/crypto"
	protocol "github.com/mudler/edgevpn/pkg/protocol"

	"github.com/mudler/edgevpn/pkg/blockchain"
	hub "github.com/mudler/edgevpn/pkg/hub"
	"github.com/mudler/edgevpn/pkg/logger"
)

type Node struct {
	config     Config
	MessageHub *hub.MessageHub

	//HubRoom *hub.Room
	inputCh      chan *hub.Message
	genericHubCh chan *hub.Message

	seed   int64
	host   host.Host
	cg     *conngater.BasicConnectionGater
	ledger *blockchain.Ledger
	// hostClosed is closed once host is, and nil while there is no host.
	hostClosed <-chan struct{}
	sync.Mutex
}

const defaultChanSize = 3000

// ownershipTTLHeartbeats is how many nominal heartbeat intervals of silence
// mark an owner inactive.
//
// The alive service announces heartbeats from utils.NewBackoffTicker, whose
// steady-state interval is jittered by up to utils.MaxIntervalJitterFactor
// (1.5x), so a perfectly healthy node can go 1.5 nominal intervals between
// heartbeats. Surviving one entirely lost heartbeat therefore needs to cover
// 2 * 1.5 = 3 nominal intervals of silence.
//
// The factor is 4 rather than 3 because that bound has to be cleared strictly,
// not met. IsLive tests parsed.Add(ttl).After(now), so an entry whose heartbeat
// is exactly ttl old is already expired: a factor of 3 would put the worst case
// precisely on the expiry boundary and expire the node the moment jitter is
// maximal twice in a row. Four leaves a full nominal interval of headroom.
//
// This margin matters because "inactive" is not advisory: packets stop being
// routed to the owner (Ledger.IsOwnerLive), its keys become claimable by other
// peers, and a leader scrub landing in the gap tombstones its entries.
const ownershipTTLHeartbeats = 4

// OwnershipTTLFor returns the liveness window to use for a network whose alive
// service heartbeats every heartbeat. Callers that let the operator tune the
// heartbeat interval must derive the TTL through this function rather than
// using DefaultOwnershipTTL, or raising the heartbeat alone will start expiring
// healthy nodes.
func OwnershipTTLFor(heartbeat time.Duration) time.Duration {
	return ownershipTTLHeartbeats * heartbeat
}

// DefaultOwnershipTTL is the liveness window used when ownership is enabled
// without an explicit TTL. It is OwnershipTTLFor(services.DefaultHealthcheckInterval)
// — four 120s heartbeats, so 8 minutes — spelled out as a constant because
// pkg/services imports this package and cannot be imported back.
//
// This was 2 minutes, which was exactly the nominal heartbeat interval and so
// below the 180s a healthy node can actually take: live nodes were routinely
// treated as inactive on stock settings.
const DefaultOwnershipTTL = ownershipTTLHeartbeats * 120 * time.Second

var defaultLibp2pOptions = []libp2p.Option{
	libp2p.EnableNATService(),
	libp2p.NATPortMap(),
	libp2p.EnableAutoNATv2(),
}

func New(p ...Option) (*Node, error) {
	c := &Config{
		DiscoveryInterval:        5 * time.Minute,
		StreamHandlers:           make(map[protocol.Protocol]StreamHandler),
		LedgerAnnounceTime:       5 * time.Second,
		LedgerSyncronizationTime: 5 * time.Second,
		SealKeyLength:            defaultKeyLength,
		Options:                  defaultLibp2pOptions,
		Logger:                   logger.New(log.LevelDebug),
		Sealer:                   &crypto.AESSealer{},
		Store:                    &blockchain.MemoryStore{},
	}

	if err := c.Apply(p...); err != nil {
		return nil, err
	}

	return &Node{
		config:       *c,
		inputCh:      make(chan *hub.Message, defaultChanSize),
		genericHubCh: make(chan *hub.Message, defaultChanSize),
		seed:         0,
	}, nil
}

// Ledger return the ledger which uses the node
// connection to broadcast messages
func (e *Node) Ledger() (*blockchain.Ledger, error) {
	e.Lock()
	defer e.Unlock()
	if e.ledger != nil {
		return e.ledger, nil
	}

	mw, err := e.messageWriter()
	if err != nil {
		return nil, err
	}

	e.ledger = blockchain.New(mw, e.config.Store, blockchain.WithViolationLogger(e.config.Logger.Warnf))
	return e.ledger, nil
}

// PeerGater returns the node peergater
func (e *Node) PeerGater() Gater {
	return e.config.PeerGater
}

// Start joins the node over the p2p network and starts its network services.
//
// The node runs until ctx is cancelled, which ends its background work and
// closes its libp2p host. When Start returns an error, or returns after ctx
// was cancelled, the host is closed already. When ctx is cancelled later, the
// host is closed in the background.
func (e *Node) Start(ctx context.Context) (err error) {
	ctx, stop := context.WithCancel(ctx)
	defer func() {
		if err == nil && ctx.Err() == nil {
			return
		}
		stop()
		if e.hostClosed != nil {
			<-e.hostClosed
		}
	}()

	ledger, err := e.Ledger()
	if err != nil {
		return err
	}

	// Set the handler when we receive messages
	// The ledger needs to read them and update the internal blockchain
	e.config.Handlers = append(e.config.Handlers, ledger.Update)

	e.config.Logger.Info("Starting EdgeVPN network")

	// Startup libp2p network
	err = e.startNetwork(ctx)
	if err != nil {
		return err
	}

	// Send periodically messages to the channel with our blockchain content
	ledger.Syncronizer(ctx, e.config.LedgerSyncronizationTime)

	// Start eventual declared NetworkServices
	for _, s := range e.config.NetworkServices {
		err := s(ctx, e.config, e, ledger)
		if err != nil {
			return fmt.Errorf("error while starting network service: '%w'", err)
		}
	}

	return nil
}

// messageWriter returns a new MessageWriter bound to the edgevpn instance
// with the given options
func (e *Node) messageWriter(opts ...hub.MessageOption) (*messageWriter, error) {
	mess := &hub.Message{}
	mess.Apply(opts...)

	return &messageWriter{
		c:     e.config,
		input: e.inputCh,
		mess:  mess,
	}, nil
}

func (e *Node) startNetwork(ctx context.Context) error {
	e.config.Logger.Debug("Generating host data")

	host, err := e.genHost(ctx)
	if err != nil {
		e.config.Logger.Error(err.Error())
		return err
	}
	e.host = host

	closed := make(chan struct{})
	e.hostClosed = closed
	go func() {
		defer close(closed)
		<-ctx.Done()
		if err := host.Close(); err != nil {
			e.config.Logger.Warnf("could not close the libp2p host: %s", err)
		}
	}()

	ledger, err := e.Ledger()
	if err != nil {
		return err
	}

	// Once the host identity exists, install the signer and enable ledger
	// ownership enforcement if configured. Signing is only switched on for
	// observe/enforce modes so the default network keeps the legacy wire format.
	if e.config.OwnershipMode != blockchain.OwnershipOff {
		if priv := host.Peerstore().PrivKey(host.ID()); priv != nil {
			signer, serr := blockchain.NewSigner(priv)
			if serr != nil {
				return fmt.Errorf("could not build ledger signer: %w", serr)
			}
			ttl := e.config.OwnershipTTL
			if ttl == 0 {
				ttl = DefaultOwnershipTTL
			}
			ledger.SetSigner(signer)
			ledger.SetOwnership(e.config.OwnershipMode, blockchain.DefaultRegistry(ttl), ttl)
			e.config.Logger.Infof("ledger ownership enforcement: mode=%s ttl=%s", e.config.OwnershipMode, ttl)
		} else {
			e.config.Logger.Warn("ownership enforcement requested but host private key is unavailable; running unsigned")
		}
	}

	// The watcher lives as long as the node runs. It is installed after the
	// last step that can return an error, so a failed start leaves no
	// watcher behind, and before the streams, pubsub and discovery start
	// opening connections.
	if !e.config.DisableStaleConnsWatcher {
		watcher := WatchStaleDirectConns(host, WithStaleConnsLogger(e.config.Logger))
		go func() {
			<-ctx.Done()
			watcher.Close()
		}()
	}

	for pid, strh := range e.config.StreamHandlers {
		host.SetStreamHandler(pid.ID(), network.StreamHandler(strh(e, ledger)))
	}

	e.config.Logger.Info("Node ID:", host.ID())
	e.config.Logger.Info("Node Addresses:", host.Addrs())

	// Hub rotates within sealkey interval.
	// this time length should be enough to make room for few block exchanges. This is ideally on minutes (10, 20, etc. )
	// it makes sure that if a bruteforce is attempted over the encrypted messages, the real key is not exposed.
	//
	// Bootstrap peers double as gossipsub direct peers so pubsub delivery to
	// them is guaranteed regardless of mesh state.
	hubOpts := []hub.Option{}
	if directPeers := bootstrapAddrInfos(e.config.DiscoveryBootstrapPeers); len(directPeers) > 0 {
		hubOpts = append(hubOpts, hub.WithDirectPeers(directPeers))
	}
	e.MessageHub = hub.NewHub(e.config.RoomName, e.config.MaxMessageSize, e.config.SealKeyLength, e.config.SealKeyInterval, e.config.GenericHub, hubOpts...)

	for _, sd := range e.config.ServiceDiscovery {
		if err := sd.Run(e.config.Logger, ctx, host); err != nil {
			e.config.Logger.Fatal(fmt.Errorf("while starting service discovery %+v: '%w", sd, err))
		}
	}

	go e.handleEvents(ctx, e.inputCh, e.MessageHub.Messages, e.MessageHub.PublishMessage, e.config.Handlers, true)
	go e.MessageHub.Start(ctx, host)

	// If generic hub is enabled one is created separately with a set of generic channel handlers associated with.
	// note peergating is disabled in order to freely exchange messages that can be used for authentication or for other public means.
	if e.config.GenericHub {
		go e.handleEvents(ctx, e.genericHubCh, e.MessageHub.PublicMessages, e.MessageHub.PublishPublicMessage, e.config.GenericChannelHandler, false)
	}

	e.config.Logger.Debug("Network started")
	return nil
}

// bootstrapAddrInfos resolves a bootstrap address list into peer.AddrInfo
// values. Entries without an embedded /p2p/<id> component (and therefore not
// useful as gossipsub direct peers) are skipped.
func bootstrapAddrInfos(addrs []multiaddr.Multiaddr) []peer.AddrInfo {
	infos := make([]peer.AddrInfo, 0, len(addrs))
	for _, a := range addrs {
		pi, err := peer.AddrInfoFromP2pAddr(a)
		if err != nil {
			continue
		}
		infos = append(infos, *pi)
	}
	return infos
}

// PublishMessage publishes a message to the generic channel (if enabled)
// See GenericChannelHandlers(..) to attach handlers to receive messages from this channel.
func (e *Node) PublishMessage(m *hub.Message) error {
	if !e.config.GenericHub {
		return fmt.Errorf("generic hub disabled")
	}

	e.genericHubCh <- m

	return nil
}
