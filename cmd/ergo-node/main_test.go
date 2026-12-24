// Copyright 2026 Blink Labs Software
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/blinklabs-io/ergo-node/internal/version"
	"github.com/blinklabs-io/ergo-node/params"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVersionOutput(t *testing.T) {
	t.Parallel()
	for _, arg := range []string{"version", "--version"} {
		t.Run(arg, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			cmd := rootCommand()
			cmd.SetOut(&out)
			cmd.SetArgs([]string{arg})
			require.NoError(t, cmd.Execute())
			assert.Equal(t, "ergo-node "+version.String()+"\n", out.String())
		})
	}
}

func TestUnknownCommandFails(t *testing.T) {
	t.Parallel()
	cmd := rootCommand()
	cmd.SetArgs([]string{"no-such-command"})
	require.Error(t, cmd.Execute())
}

func TestFlagsOverrideConfigFile(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(
		path,
		[]byte("network: testnet\ndataDir: from-file\n"),
		0o600,
	))
	var out bytes.Buffer
	cmd := rootCommand()
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"--config", path, "--network", "devnet"})
	require.ErrorIs(t, cmd.Execute(), errNoServices)

	var line map[string]any
	require.NoError(t, json.Unmarshal(out.Bytes(), &line))
	assert.Equal(t, "devnet", line["network"])
	assert.Equal(t, "from-file", line["dataDir"])
}

func TestInvalidConfigurationStopsStartup(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	cmd := rootCommand()
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"--network", "nope"})
	require.ErrorIs(t, cmd.Execute(), params.ErrUnknownNetwork)
	assert.Empty(t, out.String())
}
