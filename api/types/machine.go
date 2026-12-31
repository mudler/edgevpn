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

package types

import (
	"time"

	"github.com/mudler/edgevpn/pkg/types"
)

// Values of Machine.Connection for a machine with an open connection.
const (
	ConnectionDirect  = "direct"
	ConnectionRelayed = "relayed"
)

type Machine struct {
	types.Machine
	Connected bool
	OnChain   bool
	Online    bool

	// Connection is ConnectionDirect or ConnectionRelayed, and empty when
	// there is no open connection to the machine.
	Connection string
	// RemoteAddress is the multiaddress of the connection that Connection
	// describes, and empty when there is none.
	RemoteAddress string
	// LastSeen is the time of the machine's last healthcheck in the ledger,
	// by the machine's own clock. It is nil when unknown.
	LastSeen *time.Time `json:",omitempty"`
}
