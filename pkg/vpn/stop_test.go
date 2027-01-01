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

package vpn

import (
	"context"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/ipfs/go-log"
	"github.com/mudler/edgevpn/pkg/blockchain"
	"github.com/mudler/edgevpn/pkg/logger"
	"github.com/mudler/edgevpn/pkg/node"
)

// idleInterface is a network interface without traffic: a read waits until
// the interface is closed.
type idleInterface struct {
	reading chan struct{}
	closed  chan struct{}

	mu            sync.Mutex
	reads, closes int
}

func newIdleInterface() *idleInterface {
	return &idleInterface{reading: make(chan struct{}), closed: make(chan struct{})}
}

func (i *idleInterface) Read([]byte) (int, error) {
	i.mu.Lock()
	i.reads++
	if i.reads == 1 {
		close(i.reading)
	}
	i.mu.Unlock()
	<-i.closed
	return 0, io.ErrClosedPipe
}

func (i *idleInterface) Write(p []byte) (int, error) { return len(p), nil }

func (i *idleInterface) Close() error {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.closes++
	if i.closes == 1 {
		close(i.closed)
	}
	return nil
}

// errorCounter is a logger that counts the errors it is given.
type errorCounter struct {
	log.StandardLogger
	mu     sync.Mutex
	errors int
}

func (l *errorCounter) Errorf(string, ...interface{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.errors++
}

func TestVPNStopsWhileTheInterfaceIsIdle(t *testing.T) {
	ifce := newIdleInterface()
	l := &errorCounter{StandardLogger: logger.New(log.LevelFatal)}
	opts, err := Register(
		WithInterface(ifce),
		WithInterfaceAddress("10.9.0.1/24"),
		WithPacketMTU(1420),
		Logger(l),
	)
	if err != nil {
		t.Fatal(err)
	}
	n, err := node.New(append(opts,
		node.FromBase64(false, false, node.GenerateNewConnectionData().Base64(), nil, nil),
		node.WithStore(&blockchain.MemoryStore{}),
		node.Logger(logger.New(log.LevelFatal)),
		node.ListenAddresses("/ip4/127.0.0.1/tcp/0"),
	)...)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- n.Start(ctx) }()
	select {
	case <-ifce.reading:
	case err := <-done:
		t.Fatalf("Start returned before the VPN ran: %v", err)
	case <-time.After(20 * time.Second):
		t.Fatal("the VPN did not read from the interface")
	}

	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Start returned an error after a stop: %v", err)
		}
	case <-time.After(10 * time.Second):
		ifce.Close()
		t.Fatal("Start did not return after the context was cancelled")
	}
	if ifce.closes != 1 {
		t.Errorf("the interface was closed %d times, want once", ifce.closes)
	}
	if l.errors != 0 {
		t.Errorf("the stop logged %d errors, want none", l.errors)
	}
}
