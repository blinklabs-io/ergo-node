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

// Command ergo-node is a full node for the Ergo blockchain.
package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/blinklabs-io/ergo-node/internal/config"
	"github.com/blinklabs-io/ergo-node/internal/logging"
	"github.com/blinklabs-io/ergo-node/internal/version"
	"github.com/spf13/cobra"
)

const programName = "ergo-node"

var errNoServices = errors.New("this build has no node services to run")

func main() {
	if err := rootCommand().Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %s\n", programName, err)
		os.Exit(1)
	}
}

// flags holds the command-line settings. Only flags given on the command line
// override the configuration.
type flags struct {
	configFile string
	network    string
	dataDir    string
	logLevel   string
	logFormat  string
}

func rootCommand() *cobra.Command {
	var f flags
	cmd := &cobra.Command{
		Use:           programName,
		Short:         "Full node for the Ergo blockchain",
		Version:       version.String(),
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return run(cmd, f)
		},
	}
	defaults := config.Default()
	fs := cmd.Flags()
	fs.StringVar(&f.configFile, "config", "", "path to the configuration file")
	fs.StringVar(&f.network, "network", defaults.Network, "mainnet, testnet or devnet")
	fs.StringVar(&f.dataDir, "data-dir", defaults.DataDir, "directory for chain data")
	fs.StringVar(&f.logLevel, "log-level", defaults.Logging.Level, "debug, info, warn or error")
	fs.StringVar(&f.logFormat, "log-format", defaults.Logging.Format, "json or text")
	cmd.SetVersionTemplate(programName + " {{.Version}}\n")
	cmd.AddCommand(versionCommand())
	return cmd
}

func run(cmd *cobra.Command, f flags) error {
	cfg, err := config.Load(f.configFile, func(c *config.Config) {
		for name, set := range map[string]func(){
			"network":    func() { c.Network = f.network },
			"data-dir":   func() { c.DataDir = f.dataDir },
			"log-level":  func() { c.Logging.Level = f.logLevel },
			"log-format": func() { c.Logging.Format = f.logFormat },
		} {
			if cmd.Flags().Changed(name) {
				set()
			}
		}
	})
	if err != nil {
		return err
	}
	log, err := logging.New(cmd.ErrOrStderr(), cfg.Logging)
	if err != nil {
		return err
	}
	log.Info(
		"configuration loaded",
		"version", version.String(),
		"network", cfg.Network,
		"dataDir", cfg.DataDir,
	)
	return errNoServices
}

func versionCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version and exit",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := fmt.Fprintf(
				cmd.OutOrStdout(),
				"%s %s\n",
				programName,
				version.String(),
			)
			return err
		},
	}
}
