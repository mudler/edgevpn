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

package main

import (
	"fmt"
	"os"

	"github.com/mudler/edgevpn/api"
	reactui "github.com/mudler/edgevpn/api/react-ui"
	"github.com/mudler/edgevpn/cmd"
	internal "github.com/mudler/edgevpn/internal"
)

func main() {
	ui, err := reactui.FS()
	if err != nil {
		fmt.Fprintln(os.Stderr, "web UI not available:", err)
	} else {
		api.UseUI(ui)
	}

	app := cmd.NewApp(internal.Version)

	if err := app.Run(os.Args); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
}
