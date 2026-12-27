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

// Package oracle builds and runs the reference node oracle for the tools that
// write conformance data. They run from the repository root and need Docker.
package oracle

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	// Dir holds the oracle's source.
	Dir = "conformance/oracle"
	// Image is the tag of the oracle's image.
	Image = "ergo-node-oracle"
)

// Oracle is one build of the oracle. Another checkout can move the tag, so it is
// known by the identifier of the image.
type Oracle struct{ id string }

// Build builds the oracle.
func Build(ctx context.Context) (Oracle, error) {
	id, err := docker(ctx, nil, "build", "--quiet", "--tag", Image, Dir)
	return Oracle{id: strings.TrimSpace(string(id))}, err
}

// Ask puts requests, one per line, to the oracle and returns its answers.
func (o Oracle) Ask(ctx context.Context, requests []byte) ([]byte, error) {
	return docker(ctx, requests, "run", "--rm", "-i", o.id)
}

func docker(ctx context.Context, stdin []byte, command string, args ...string) ([]byte, error) {
	args = append([]string{command}, args...)
	cmd := exec.CommandContext(ctx, "docker", args...) //nolint:gosec // callers pass constants
	cmd.Stdin = bytes.NewReader(stdin)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("docker %s: %w", command, err)
	}
	return out, nil
}

// WriteFile swaps in a complete new file, so a failed or interrupted write
// leaves the old one as it was.
func WriteFile(path string, data []byte) (err error) {
	mode := fs.FileMode(0o600)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(tmp.Name()))
		}
	}()
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Chmod(mode)
	}
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
