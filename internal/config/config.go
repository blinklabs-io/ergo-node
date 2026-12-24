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

// Package config loads and validates the node configuration.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"

	"github.com/blinklabs-io/ergo-node/params"
	"github.com/kelseyhightower/envconfig"
	"go.yaml.in/yaml/v3"
)

// Values of Node.State.
const (
	StateUTXO   = "utxo"
	StateDigest = "digest"
)

// Config is the node configuration.
type Config struct {
	Network string  `yaml:"network" envconfig:"ERGO_NODE_NETWORK"`
	DataDir string  `yaml:"dataDir" envconfig:"ERGO_NODE_DATA_DIR"`
	Logging Logging `yaml:"logging"`
	Node    Node    `yaml:"node"`
}

// Logging selects what is logged and how.
type Logging struct {
	Level  string `yaml:"level"  envconfig:"ERGO_NODE_LOG_LEVEL"`
	Format string `yaml:"format" envconfig:"ERGO_NODE_LOG_FORMAT"`
}

// Node selects how the node bootstraps, validates and keeps the chain.
type Node struct {
	State              string `yaml:"state"              envconfig:"ERGO_NODE_STATE"`
	VerifyTransactions bool   `yaml:"verifyTransactions" envconfig:"ERGO_NODE_VERIFY_TRANSACTIONS"`
	// BlocksToKeep is the number of recent full blocks to keep, or -1 for all.
	BlocksToKeep int `yaml:"blocksToKeep" envconfig:"ERGO_NODE_BLOCKS_TO_KEEP"`
	// KeepVersions is the number of state versions kept for rollback.
	KeepVersions     int  `yaml:"keepVersions"     envconfig:"ERGO_NODE_KEEP_VERSIONS"`
	UTXOBootstrap    bool `yaml:"utxoBootstrap"    envconfig:"ERGO_NODE_UTXO_BOOTSTRAP"`
	NiPoPoWBootstrap bool `yaml:"nipopowBootstrap" envconfig:"ERGO_NODE_NIPOPOW_BOOTSTRAP"`
}

// Default returns the configuration used when nothing is set.
func Default() *Config {
	return &Config{
		Network: "mainnet",
		DataDir: ".ergo-node",
		Logging: Logging{Level: "info", Format: "json"},
		Node: Node{
			State:              StateUTXO,
			VerifyTransactions: true,
			BlocksToKeep:       -1,
			KeepVersions:       200,
		},
	}
}

// Load returns the validated configuration. Values from path override the
// defaults, environment variables override the file, and flags, when not nil,
// overrides everything. An empty path loads no file.
func Load(path string, flags func(*Config)) (*Config, error) {
	cfg := Default()
	if path != "" {
		if err := cfg.loadFile(path); err != nil {
			return nil, err
		}
	}
	if err := envconfig.Process("", cfg); err != nil {
		return nil, fmt.Errorf("read environment: %w", err)
	}
	if flags != nil {
		flags(cfg)
	}
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("invalid configuration: %w", err)
	}
	return cfg, nil
}

func (c *Config) loadFile(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read configuration: %w", err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(c); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return fmt.Errorf("parse %s: %w", path, err)
	}
	if err := dec.Decode(new(yaml.Node)); !errors.Is(err, io.EOF) {
		if err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
		return fmt.Errorf("parse %s: more than one document", path)
	}
	return nil
}

// Validate reports the first setting, or combination of settings, that the node
// cannot run with.
func (c *Config) Validate() error {
	network, err := params.ByName(c.Network)
	if err != nil {
		return err
	}
	if c.DataDir == "" {
		return errors.New("dataDir must not be empty")
	}
	if err := oneOf("logging.level", c.Logging.Level, "debug", "info", "warn", "error"); err != nil {
		return err
	}
	if err := oneOf("logging.format", c.Logging.Format, "json", "text"); err != nil {
		return err
	}
	return c.Node.validate(network)
}

func (n *Node) validate(network *params.Network) error {
	if err := oneOf("node.state", n.State, StateUTXO, StateDigest); err != nil {
		return err
	}
	if n.KeepVersions < 0 {
		return errors.New("node.keepVersions must not be negative")
	}
	if n.BlocksToKeep < -1 {
		return errors.New("node.blocksToKeep must be -1 or more")
	}
	if !n.VerifyTransactions {
		if n.State != StateDigest {
			return errors.New("node.verifyTransactions: false requires node.state: digest")
		}
		if n.BlocksToKeep != 0 {
			return errors.New("node.verifyTransactions: false requires node.blocksToKeep: 0")
		}
	}
	if n.UTXOBootstrap && n.State != StateUTXO {
		return errors.New("node.utxoBootstrap requires node.state: utxo")
	}
	if n.NiPoPoWBootstrap {
		if !n.UTXOBootstrap && n.BlocksToKeep < 0 {
			return errors.New(
				"node.nipopowBootstrap requires node.utxoBootstrap or node.blocksToKeep of 0 or more",
			)
		}
		if network.GenesisID == nil {
			return fmt.Errorf(
				"node.nipopowBootstrap requires a known genesis block, which %s does not have",
				network.Name,
			)
		}
	}
	return nil
}

func oneOf(name, value string, allowed ...string) error {
	if slices.Contains(allowed, value) {
		return nil
	}
	return fmt.Errorf("%s is %q, want one of %v", name, value, allowed)
}
