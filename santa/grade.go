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
	"math/big"
	"slices"
	"strings"
)

// rules is vectors/grading.json, which says how to compare an answer with the
// expected one. docs/contract/grading.md in the suite specifies the language.
type rules struct {
	Schema string                 `json:"schema"`
	Tiers  map[string]string      `json:"tiers"`
	Types  map[string]gradingType `json:"types"`
}

type gradingType struct {
	Branches []branch `json:"branches"`
	// Unmatched lists the dimensions that fail when no branch applies.
	Unmatched []string `json:"unmatched"`
}

type branch struct {
	When map[string]any `json:"when"`
	Dims []dimension    `json:"dims"`
}

type dimension struct {
	Name string `json:"name"`
	// Requires lists the dimensions that must pass for this one to count.
	Requires []string `json:"requires"`
	// Claimed limits the dimension to runners that support cost.
	Claimed bool         `json:"claimed"`
	Clean   *bool        `json:"clean"`
	Compare []comparison `json:"compare"`
}

type comparison struct {
	A               operand `json:"a"`
	B               operand `json:"b"`
	CaseInsensitive bool    `json:"case_insensitive"`
	Nonempty        bool    `json:"nonempty"`
}

// operand has exactly one form. Field belongs to Pluck.
type operand struct {
	Path  string          `json:"path"`
	Lit   json.RawMessage `json:"lit"`
	First []string        `json:"first"`
	Pluck string          `json:"pluck"`
	Field string          `json:"field"`
}

const (
	nice = "nice"
	red  = "red"

	outcomeGraded         = "graded"
	outcomeExceeded       = "exceeded"
	outcomePanicked       = "panicked"
	outcomeNotImplemented = "not-implemented"
)

type verdict struct {
	Outcome string            `json:"outcome"`
	Limit   string            `json:"limit,omitempty"`
	Dims    map[string]string `json:"dims,omitempty"`
}

// question is what an entry is graded from.
type question struct {
	entry, file, actual map[string]any
	claimsCost          bool
}

func readRules(suite fs.FS) (*rules, error) {
	r := new(rules)
	if err := readJSON(suite, "vectors/grading.json", r); err != nil {
		return nil, err
	}
	if r.Schema != "santa-grading/v1" {
		return nil, fmt.Errorf("unknown grading rules %q", r.Schema)
	}
	for tier, label := range r.Tiers {
		if _, ok := r.Types[label]; !ok {
			return nil, fmt.Errorf("tier %s has unknown grading type %q", tier, label)
		}
	}
	for label, t := range r.Types {
		if err := t.check(); err != nil {
			return nil, fmt.Errorf("grading type %s: %w", label, err)
		}
	}
	return r, nil
}

func (t gradingType) check() error {
	if len(t.Branches) == 0 {
		return errors.New("no branches")
	}
	for _, b := range t.Branches {
		for p := range b.When {
			if err := checkPath(p); err != nil {
				return err
			}
		}
		if len(b.Dims) == 0 {
			return errors.New("branch without dimensions")
		}
		var before []string
		for _, d := range b.Dims {
			if d.Name == "" || slices.Contains(before, d.Name) || len(d.Compare) == 0 {
				return fmt.Errorf("invalid dimension %q", d.Name)
			}
			for _, required := range d.Requires {
				if !slices.Contains(before, required) {
					return fmt.Errorf("dimension %s requires %q, which is not before it", d.Name, required)
				}
			}
			before = append(before, d.Name)
			for _, c := range d.Compare {
				if err := errors.Join(c.A.check(), c.B.check()); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (o operand) check() error {
	forms := 0
	for _, set := range []bool{o.Path != "", o.Lit != nil, o.First != nil, o.Pluck != ""} {
		if set {
			forms++
		}
	}
	if forms != 1 || (o.Pluck != "") != (o.Field != "") {
		return errors.New("operand without exactly one form")
	}
	var paths []string
	switch {
	case o.Path != "":
		paths = []string{o.Path}
	case o.Pluck != "":
		paths = []string{o.Pluck}
	case o.First != nil:
		if paths = o.First; len(paths) == 0 {
			return errors.New("operand without paths")
		}
	}
	for _, p := range paths {
		if err := checkPath(p); err != nil {
			return err
		}
	}
	return nil
}

func checkPath(p string) error {
	parts := strings.Split(p, ".")
	if !slices.Contains([]string{"actual", "expected", "entry", "file"}, parts[0]) || slices.Contains(parts, "") {
		return fmt.Errorf("invalid path %q", p)
	}
	return nil
}

// grade compares an answer with the expected one.
func (r *rules) grade(label string, q question) (verdict, error) {
	t, ok := r.Types[label]
	if !ok {
		return verdict{}, fmt.Errorf("unknown grading type %q", label)
	}
	switch outcome := q.actual["error"]; outcome {
	case outcomeExceeded:
		limit, _ := q.actual["limit"].(string)
		return verdict{Outcome: outcomeExceeded, Limit: limit}, nil
	case outcomePanicked, outcomeNotImplemented:
		return verdict{Outcome: outcome.(string)}, nil //nolint:forcetypeassert // equal to a string
	}
	v := verdict{Outcome: outcomeGraded, Dims: map[string]string{}}
	for _, b := range t.Branches {
		applies := true
		for p, want := range b.When {
			got, _ := q.lookup(p)
			applies = applies && equal(got, want)
		}
		if !applies {
			continue
		}
		for _, d := range b.Dims {
			result, err := q.dimension(d, v.Dims)
			if err != nil {
				return verdict{}, err
			}
			if result != "" {
				v.Dims[d.Name] = result
			}
		}
		return v, nil
	}
	if len(t.Unmatched) == 0 {
		return verdict{}, fmt.Errorf("grading type %s does not cover the entry", label)
	}
	for _, name := range t.Unmatched {
		v.Dims[name] = red
	}
	return v, nil
}

// dimension returns an empty string for a dimension that does not count.
func (q question) dimension(d dimension, before map[string]string) (string, error) {
	for _, required := range d.Requires {
		if before[required] != nice {
			return "", nil
		}
	}
	if d.Claimed {
		expected, err := q.operand(d.Compare[0].B)
		if err != nil || !q.claimsCost || expected == nil {
			return "", err
		}
	}
	if (d.Clean == nil || *d.Clean) && q.actual["error"] != nil {
		return red, nil
	}
	for _, c := range d.Compare {
		a, errA := q.operand(c.A)
		b, errB := q.operand(c.B)
		if err := errors.Join(errA, errB); err != nil {
			return "", err
		}
		if !c.holds(a, b) {
			return red, nil
		}
	}
	return nice, nil
}

func (c comparison) holds(a, b any) bool {
	if c.Nonempty && (isEmpty(a) || isEmpty(b)) {
		return false
	}
	if c.CaseInsensitive {
		s, ok1 := a.(string)
		t, ok2 := b.(string)
		return ok1 && ok2 && lowerASCII(s) == lowerASCII(t)
	}
	return equal(a, b)
}

func lowerASCII(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}

func isEmpty(v any) bool {
	switch v := v.(type) {
	case nil:
		return true
	case string:
		return v == ""
	case []any:
		return len(v) == 0
	case map[string]any:
		return len(v) == 0
	default:
		return false
	}
}

func (q question) operand(o operand) (any, error) {
	switch {
	case o.Lit != nil:
		var v any
		err := decodeStrict(o.Lit, &v)
		return v, err
	case o.First != nil:
		for _, p := range o.First {
			if v, ok := q.lookup(p); ok {
				return v, nil
			}
		}
		return nil, nil
	case o.Pluck != "":
		v, _ := q.lookup(o.Pluck)
		list, ok := v.([]any)
		if !ok {
			return nil, nil
		}
		fields := make([]any, len(list))
		for i, item := range list {
			object, _ := item.(map[string]any)
			fields[i] = object[o.Field]
		}
		return fields, nil
	default:
		v, _ := q.lookup(o.Path)
		return v, nil
	}
}

// lookup also reports whether the path exists.
func (q question) lookup(p string) (any, bool) {
	keys := strings.Split(p, ".")
	var v any
	switch keys[0] {
	case "actual":
		v = q.actual
	case "entry":
		v = q.entry
	case "file":
		v = q.file
	case "expected":
		v = q.entry
	}
	if keys[0] != "expected" {
		keys = keys[1:]
	}
	for _, key := range keys {
		object, ok := v.(map[string]any)
		if !ok {
			return nil, false
		}
		if v, ok = object[key]; !ok {
			return nil, false
		}
	}
	return v, true
}

// equal compares decoded JSON values. Numbers are equal if they have the same value.
func equal(a, b any) bool {
	switch a := a.(type) {
	case json.Number:
		b, ok := b.(json.Number)
		if !ok {
			return false
		}
		x, ok1 := new(big.Rat).SetString(a.String())
		y, ok2 := new(big.Rat).SetString(b.String())
		return ok1 && ok2 && x.Cmp(y) == 0
	case []any:
		b, ok := b.([]any)
		return ok && slices.EqualFunc(a, b, equal)
	case map[string]any:
		b, ok := b.(map[string]any)
		return ok && maps.EqualFunc(a, b, equal)
	default:
		switch b.(type) {
		case json.Number, []any, map[string]any:
			return false
		}
		return a == b
	}
}

// checkGrading compares the verdicts with those that the suite gives.
func checkGrading(suite fs.FS, r *rules) error {
	names, err := fs.Glob(suite, "oracle/*.json")
	if err != nil {
		return err
	}
	checked := 0
	for _, name := range names {
		data, err := fs.ReadFile(suite, name)
		if err != nil {
			return err
		}
		var header struct {
			Schema string `json:"schema"`
		}
		if err := json.Unmarshal(data, &header); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if header.Schema != "santa-oracle-grading/v1" {
			continue
		}
		var oracle struct {
			Schema      string `json:"schema"`
			Description string `json:"description"`
			Cases       []struct {
				Name        string         `json:"name"`
				Description string         `json:"description"`
				Label       string         `json:"label"`
				Entry       map[string]any `json:"entry"`
				File        map[string]any `json:"file"`
				Actual      map[string]any `json:"actual"`
				ClaimsCost  bool           `json:"claims_cost"`
				Verdict     verdict        `json:"verdict"`
			} `json:"cases"`
		}
		if err := decodeStrict(data, &oracle); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		for _, c := range oracle.Cases {
			got, err := r.grade(c.Label, question{c.Entry, c.File, c.Actual, c.ClaimsCost})
			if err != nil {
				return fmt.Errorf("grading case %s: %w", c.Name, err)
			}
			if got.Outcome != c.Verdict.Outcome || got.Limit != c.Verdict.Limit || !maps.Equal(got.Dims, c.Verdict.Dims) {
				return fmt.Errorf("grading case %s: %v instead of %v", c.Name, got, c.Verdict)
			}
			checked++
		}
	}
	if checked == 0 {
		return errors.New("no grading oracle")
	}
	return nil
}
