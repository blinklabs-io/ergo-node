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
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
)

// tiers are the parts of the suite.
var tiers = []string{"eval", "wire", "transaction", "block", "chain", "authds", "nipopow"}

// versions are the protocol versions that files are sorted by, in order.
var versions = []string{"any", "v4", "v5", "v6"}

var provenances = []string{"spec", "authored", "vendored", "captured"}

// scope is what the runner claims to support, as in runner.json.
type scope struct {
	Version    string   `json:"version"`
	Tiers      []string `json:"tiers"`
	Cost       bool     `json:"cost"`
	Kinds      []string `json:"kinds,omitempty"`
	Activation *bool    `json:"activation,omitempty"`
	Scripts    *bool    `json:"scripts,omitempty"`
}

// vectorFile holds the properties of a vector file that select it.
type vectorFile struct {
	// Path is relative to the vectors directory.
	Path           string `json:"path"`
	Kind           string `json:"kind"`
	ActivationRule bool   `json:"activation_rule"`
	ScriptRule     bool   `json:"script_rule"`
}

func (f *vectorFile) tier() string { return strings.Split(f.Path, "/")[0] }

// slice names the group of files that results are counted by.
func (f *vectorFile) slice() string { return path.Dir(f.Path) }

// isVector reports whether a path below the vectors directory names a vector file.
func isVector(name string) (bool, error) {
	if path.Ext(name) != ".json" || name == "grading.json" {
		return false, nil
	}
	parts := strings.Split(name, "/")
	if len(parts) != 4 || !slices.Contains(tiers, parts[0]) ||
		!slices.Contains(versions, parts[1]) || !slices.Contains(provenances, parts[2]) {
		return false, fmt.Errorf("unexpected file vectors/%s", name)
	}
	return true, nil
}

func (s scope) selects(f vectorFile) bool {
	version := strings.Split(f.Path, "/")[1]
	if !slices.Contains(s.Tiers, f.tier()) ||
		slices.Index(versions, version) > slices.Index(versions, s.Version) {
		return false
	}
	if f.tier() != "wire" {
		return true
	}
	return (s.Kinds == nil || slices.Contains(s.Kinds, f.Kind)) &&
		(!f.ActivationRule || s.Activation == nil || *s.Activation) &&
		(!f.ScriptRule || s.Scripts == nil || *s.Scripts)
}

// checkSelection compares the selection with the cases that the suite gives.
func checkSelection(suite fs.FS) error {
	var oracle struct {
		Schema      string       `json:"schema"`
		Description string       `json:"description"`
		Files       []vectorFile `json:"files"`
		Cases       []struct {
			Name        string   `json:"name"`
			Description string   `json:"description"`
			Scope       scope    `json:"scope"`
			Selects     []string `json:"selects"`
		} `json:"cases"`
	}
	if err := readJSON(suite, "oracle/selection.json", &oracle); err != nil {
		return err
	}
	if oracle.Schema != "santa-oracle-selection/v1" || len(oracle.Cases) == 0 {
		return fmt.Errorf("unknown selection oracle %q", oracle.Schema)
	}
	for _, c := range oracle.Cases {
		selected := []string{}
		for _, f := range oracle.Files {
			ok, err := isVector(f.Path)
			if err != nil {
				return err
			}
			if ok && c.Scope.selects(f) {
				selected = append(selected, f.Path)
			}
		}
		slices.Sort(selected)
		if !slices.Equal(selected, c.Selects) {
			return fmt.Errorf("selection case %s: selected %v instead of %v", c.Name, selected, c.Selects)
		}
	}
	return nil
}

// readJSON decodes a file that holds one value without unknown fields.
func readJSON(fsys fs.FS, name string, v any) error {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return err
	}
	if err := decodeStrict(data, v); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

func decodeStrict(data []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return errors.New("data after the value")
	}
	return nil
}
