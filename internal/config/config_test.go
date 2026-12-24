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

package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	return path
}

func TestDefaultsAreValid(t *testing.T) {
	cfg, err := Load("", nil)
	require.NoError(t, err)
	assert.Equal(t, Default(), cfg)
}

// Not t.Parallel: the test sets environment variables.
func TestPrecedence(t *testing.T) {
	path := writeConfig(t, "network: testnet\ndataDir: from-file\nlogging:\n  level: warn\n")
	t.Setenv("ERGO_NODE_DATA_DIR", "from-env")
	t.Setenv("ERGO_NODE_LOG_LEVEL", "error")

	cfg, err := Load(path, func(c *Config) { c.Logging.Level = "debug" })
	require.NoError(t, err)
	assert.Equal(t, "testnet", cfg.Network, "file overrides default")
	assert.Equal(t, "from-env", cfg.DataDir, "environment overrides file")
	assert.Equal(t, "debug", cfg.Logging.Level, "flag overrides environment")
}

func TestLoadRejectsBadFiles(t *testing.T) {
	_, err := Load(filepath.Join(t.TempDir(), "missing.yaml"), nil)
	require.ErrorIs(t, err, os.ErrNotExist)

	_, err = Load(writeConfig(t, "netwrok: mainnet\n"), nil)
	require.ErrorContains(t, err, "netwrok")

	_, err = Load(writeConfig(t, "network: testnet\n---\nnetwork: mainnet\n"), nil)
	require.ErrorContains(t, err, "more than one document")

	cfg, err := Load(writeConfig(t, "# all defaults\n"), nil)
	require.NoError(t, err)
	assert.Equal(t, Default(), cfg)
}

func TestInvalidEnvironmentValueIsAnError(t *testing.T) {
	t.Setenv("ERGO_NODE_BLOCKS_TO_KEEP", "many")
	_, err := Load("", nil)
	require.ErrorContains(t, err, "ERGO_NODE_BLOCKS_TO_KEEP")
}

func TestValidate(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		change  func(*Config)
		wantErr string
	}{
		{"unknown network", func(c *Config) { c.Network = "nope" }, "nope"},
		{"empty data directory", func(c *Config) { c.DataDir = "" }, "dataDir"},
		{"unknown log level", func(c *Config) { c.Logging.Level = "loud" }, "loud"},
		{"unknown log format", func(c *Config) { c.Logging.Format = "xml" }, "xml"},
		{"unknown state type", func(c *Config) { c.Node.State = "both" }, "both"},
		{"negative rollback depth", func(c *Config) { c.Node.KeepVersions = -1 }, "keepVersions"},
		{"blocks to keep below -1", func(c *Config) { c.Node.BlocksToKeep = -2 }, "blocksToKeep"},
		{"unverified UTXO state", func(c *Config) {
			c.Node.VerifyTransactions = false
			c.Node.BlocksToKeep = 0
		}, "state: digest"},
		{"unverified blocks kept", func(c *Config) {
			c.Node.State = StateDigest
			c.Node.VerifyTransactions = false
		}, "blocksToKeep: 0"},
		{"snapshot in digest state", func(c *Config) {
			c.Node.State = StateDigest
			c.Node.UTXOBootstrap = true
		}, "state: utxo"},
		{"NiPoPoW with full history", func(c *Config) { c.Node.NiPoPoWBootstrap = true }, "nipopowBootstrap"},
		{"NiPoPoW without genesis ID", func(c *Config) {
			c.Network = "testnet"
			c.Node.UTXOBootstrap = true
			c.Node.NiPoPoWBootstrap = true
		}, "genesis"},
		{"headers only", func(c *Config) {
			c.Node.State = StateDigest
			c.Node.VerifyTransactions = false
			c.Node.BlocksToKeep = 0
		}, ""},
		{"fast bootstrap", func(c *Config) {
			c.Node.UTXOBootstrap = true
			c.Node.NiPoPoWBootstrap = true
		}, ""},
		{"pruned digest with NiPoPoW", func(c *Config) {
			c.Node.State = StateDigest
			c.Node.BlocksToKeep = 1000
			c.Node.NiPoPoWBootstrap = true
		}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg := Default()
			tt.change(cfg)
			err := cfg.Validate()
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}
