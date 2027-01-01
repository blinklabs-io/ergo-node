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
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
)

// results is results.json, which docs/contract/runner-integration.md in the suite
// specifies.
type results struct {
	Schema string                 `json:"schema"`
	Santa  *string                `json:"santa"`
	Scope  scope                  `json:"scope"`
	Slices map[string]*sliceCount `json:"slices"`
	Totals struct {
		Red            int `json:"red"`
		NotImplemented int `json:"not_implemented"`
	} `json:"totals"`
}

type sliceCount struct {
	Files          []string             `json:"files"`
	Dims           map[string]*dimCount `json:"dims"`
	NotImplemented int                  `json:"not_implemented"`
	Panicked       int                  `json:"panicked"`
	Exceeded       int                  `json:"exceeded"`
	Red            []failure            `json:"red"`
}

type dimCount struct {
	Graded int `json:"graded"`
	Nice   int `json:"nice"`
}

// failure is an answer that is not the expected one. Expected and Got are for
// people.
type failure struct {
	File     string `json:"file"`
	Entry    string `json:"entry"`
	Dim      string `json:"dim"`
	Expected string `json:"expected"`
	Got      string `json:"got"`
	Note     string `json:"note,omitempty"`
}

// actuals holds the answers to one file by the name of the entry.
type actuals map[string]map[string]any

// envelope is a vector file.
type envelope struct {
	Schema         string            `json:"schema"`
	Grading        string            `json:"grading"`
	Limits         json.RawMessage   `json:"limits"`
	ActivationRule bool              `json:"activation_rule"`
	ScriptRule     bool              `json:"script_rule"`
	Entries        []json.RawMessage `json:"entries"`
}

// vectorFiles lists the vector files of the suite with what selects them.
func vectorFiles(suite fs.FS) ([]vectorFile, error) {
	vectors, err := fs.Sub(suite, "vectors")
	if err != nil {
		return nil, err
	}
	var files []vectorFile
	err = fs.WalkDir(vectors, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if ok, err := isVector(name); !ok {
			return err
		}
		f := vectorFile{Path: name}
		if f.tier() == "wire" {
			if err := f.describe(vectors); err != nil {
				return fmt.Errorf("vectors/%s: %w", name, err)
			}
		}
		files = append(files, f)
		return nil
	})
	return files, err
}

// describe reads what selects a wire file.
func (f *vectorFile) describe(vectors fs.FS) error {
	data, err := fs.ReadFile(vectors, f.Path)
	if err != nil {
		return err
	}
	var file envelope
	if err := json.Unmarshal(data, &file); err != nil {
		return err
	}
	f.ActivationRule, f.ScriptRule = file.ActivationRule, file.ScriptRule
	for i, raw := range file.Entries {
		var e wireEntry
		if err := json.Unmarshal(raw, &e); err != nil {
			return err
		}
		if i > 0 && e.Kind != f.Kind {
			return fmt.Errorf("both %s and %s", f.Kind, e.Kind)
		}
		f.Kind = e.Kind
	}
	return nil
}

// run answers and grades every file that the scope selects. It passes the answers to
// each file to keep.
func run(suite fs.FS, s scope, keep func(path string, a actuals) error) (*results, error) {
	r, err := readRules(suite)
	if err != nil {
		return nil, err
	}
	if err := errors.Join(checkGrading(suite, r), checkSelection(suite)); err != nil {
		return nil, err
	}
	files, err := vectorFiles(suite)
	if err != nil {
		return nil, err
	}
	res := &results{Schema: "santa-runner-results/v1", Scope: s, Slices: map[string]*sliceCount{}}
	for _, f := range files {
		if !s.selects(f) {
			continue
		}
		count := res.Slices[f.slice()]
		if count == nil {
			count = &sliceCount{Dims: map[string]*dimCount{}, Red: []failure{}}
			res.Slices[f.slice()] = count
		}
		count.Files = append(count.Files, f.Path)
		answers, err := count.runFile(suite, r, f, s.Cost)
		if err != nil {
			return nil, fmt.Errorf("vectors/%s: %w", f.Path, err)
		}
		if err := keep(f.Path, answers); err != nil {
			return nil, err
		}
	}
	if len(res.Slices) == 0 {
		return nil, errors.New("no vectors in scope")
	}
	for _, count := range res.Slices {
		res.Totals.Red += len(count.Red)
		res.Totals.NotImplemented += count.NotImplemented
	}
	return res, nil
}

func (c *sliceCount) runFile(suite fs.FS, r *rules, f vectorFile, claimsCost bool) (actuals, error) {
	data, err := fs.ReadFile(suite, "vectors/"+f.Path)
	if err != nil {
		return nil, err
	}
	var file envelope
	var fields map[string]any
	if err := errors.Join(json.Unmarshal(data, &file), decodeStrict(data, &fields)); err != nil {
		return nil, err
	}
	if file.Limits != nil {
		return nil, errors.New("this runner cannot enforce the limits of the file")
	}
	label := file.Grading
	if label == "" {
		label = r.Tiers[f.tier()]
	}
	answers := actuals{}
	for _, raw := range file.Entries {
		var entry map[string]any
		if err := decodeStrict(raw, &entry); err != nil {
			return nil, err
		}
		name, _ := entry["name"].(string)
		if _, repeated := answers[name]; repeated || name == "" {
			return nil, fmt.Errorf("missing or repeated entry name %q", name)
		}
		var answer map[string]any
		switch {
		case file.Schema == wireSchema:
			answer = answerWire(raw)
		case file.Schema == chainSchema:
			answer = answerChain(raw)
		case file.Schema == treeSchema:
			answer = answerTree(raw)
		case evalSchemas[file.Schema]:
			answer = answerEval(raw)
		default:
			answer = map[string]any{"error": outcomeNotImplemented}
		}
		answers[name] = answer
		v, err := r.grade(label, question{entry: entry, file: fields, actual: answer, claimsCost: claimsCost})
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		c.add(failure{File: f.Path, Entry: name, Expected: expected(entry), Got: got(answer)}, v, answer)
	}
	return answers, nil
}

// add counts a verdict. The failure describes the entry in case it is one.
func (c *sliceCount) add(f failure, v verdict, answer map[string]any) {
	switch v.Outcome {
	case outcomeNotImplemented:
		c.NotImplemented++
	case outcomePanicked:
		c.Panicked++
	case outcomeExceeded:
		c.Exceeded++
	}
	if v.Outcome != outcomeGraded {
		f.Dim = v.Outcome
		f.Note, _ = answer["note"].(string)
		c.Red = append(c.Red, f)
		return
	}
	for _, name := range slices.Sorted(maps.Keys(v.Dims)) {
		count := c.Dims[name]
		if count == nil {
			count = new(dimCount)
			c.Dims[name] = count
		}
		count.Graded++
		if v.Dims[name] == nice {
			count.Nice++
			continue
		}
		f.Dim = name
		c.Red = append(c.Red, f)
	}
}

func expected(entry map[string]any) string {
	for _, key := range []string{"error", "expected_bytes_hex", "bytes_hex"} {
		if s, ok := entry[key].(string); ok {
			return shorten(s)
		}
	}
	return encoded(entry["expected"])
}

func got(answer map[string]any) string {
	if s, ok := answer["bytes_hex"].(string); ok {
		return shorten(s)
	}
	outcome, ok := answer["error"].(string)
	if !ok {
		return encoded(answer)
	}
	if reason, ok := answer["reason"].(string); ok {
		outcome += ": " + reason
	}
	return shorten(outcome)
}

// encoded returns a value for people to read.
func encoded(v any) string {
	if v == nil {
		return ""
	}
	data, err := json.Marshal(v)
	if err != nil {
		return err.Error()
	}
	return shorten(string(data))
}

func shorten(s string) string {
	const limit = 200
	if len(s) > limit {
		return s[:limit] + "..."
	}
	return s
}

func (c *sliceCount) String() string {
	if c == nil {
		return "not run"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d files", len(c.Files))
	for _, name := range slices.Sorted(maps.Keys(c.Dims)) {
		if d := c.Dims[name]; d != nil {
			fmt.Fprintf(&b, ", %s %d/%d", name, d.Nice, d.Graded)
		}
	}
	fmt.Fprintf(&b, ", not implemented %d, panicked %d", c.NotImplemented, c.Panicked)
	return b.String()
}
