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

// Command santa grades this node against the vectors of SANTA, a conformance suite
// for Ergo implementations. See README.md.
package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

//go:embed runner.json
var runnerJSON []byte

func main() {
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "usage: santa <suite directory> <output directory>")
	}
	flag.Parse()
	if flag.NArg() != 2 {
		flag.Usage()
		os.Exit(2)
	}
	if err := grade(context.Background(), flag.Arg(0), flag.Arg(1), os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "santa:", err)
		os.Exit(1)
	}
}

// grade writes the results of a run to a directory.
func grade(ctx context.Context, suiteDir, outDir string, summary io.Writer) error {
	suiteDir, outDir, err := checkDirs(suiteDir, outDir)
	if err != nil {
		return err
	}
	resultsFile, actualsDir := filepath.Join(outDir, "results.json"), filepath.Join(outDir, "actuals")
	// A run that fails must not leave the results of an earlier one.
	if err := errors.Join(os.RemoveAll(resultsFile), os.RemoveAll(actualsDir)); err != nil {
		return err
	}
	var s scope
	if err := decodeStrict(runnerJSON, &s); err != nil {
		return fmt.Errorf("runner.json: %w", err)
	}
	suite := os.DirFS(suiteDir)
	res, err := run(suite, s, func(path string, a actuals) error {
		return writeJSON(filepath.Join(actualsDir, filepath.FromSlash(path)), a)
	})
	if err != nil {
		return err
	}
	res.Santa = revision(ctx, suiteDir)
	if err := writeJSON(resultsFile, res); err != nil {
		return err
	}
	return summarize(summary, suite, res)
}

// checkDirs resolves the directories and refuses an output directory where a run
// would delete or change the suite.
func checkDirs(suite, out string) (string, string, error) {
	suite, err := realPath(suite)
	if err != nil {
		return "", "", err
	}
	if out, err = realPath(out); err != nil {
		return "", "", err
	}
	overlaps := within(suite, out)
	for _, name := range []string{"vectors", "oracle"} {
		dir, err := realPath(filepath.Join(suite, name))
		if err != nil {
			return "", "", err
		}
		overlaps = overlaps || within(out, dir) || within(dir, out)
	}
	if overlaps {
		return "", "", fmt.Errorf("output directory %s overlaps the suite", out)
	}
	return suite, out, nil
}

// realPath resolves the links in a path whose last elements may not exist yet.
func realPath(path string) (string, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(path)
	if !errors.Is(err, fs.ErrNotExist) || filepath.Dir(path) == path {
		return resolved, err
	}
	parent, err := realPath(filepath.Dir(path))
	return filepath.Join(parent, filepath.Base(path)), err
}

// within reports whether path is dir or below it.
func within(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// revision returns the commit of the suite, or nil if the directory is not the top of
// a Git checkout.
func revision(ctx context.Context, dir string) *string {
	top, err := git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil
	}
	if top, err = realPath(top); err != nil || top != dir {
		return nil
	}
	commit, err := git(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return nil
	}
	return &commit
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...).Output() //nolint:gosec // no shell
	return strings.TrimSpace(string(out)), err
}

func writeJSON(name string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(name), 0o750); err != nil {
		return err
	}
	return os.WriteFile(name, append(data, '\n'), 0o600)
}

// summarize prints the counts and names the tiers that were not run.
func summarize(w io.Writer, suite fs.FS, res *results) error {
	var b strings.Builder
	for _, name := range slices.Sorted(maps.Keys(res.Slices)) {
		fmt.Fprintf(&b, "%s: %s\n", name, res.Slices[name])
	}
	files, err := vectorFiles(suite)
	if err != nil {
		return err
	}
	for _, tier := range tiers {
		if slices.Contains(res.Scope.Tiers, tier) {
			continue
		}
		n := 0
		for _, f := range files {
			if f.tier() == tier {
				n++
			}
		}
		fmt.Fprintf(&b, "%s: not supported, %d files not run\n", tier, n)
	}
	fmt.Fprintf(&b, "%d answers differ\n", res.Totals.Red)
	_, err = io.WriteString(w, b.String())
	return err
}
