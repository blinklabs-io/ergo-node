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

// Package conformance gives tests the values produced by the Ergo reference
// node. The files in testdata were written by the oracle in this directory, so
// reading them needs neither Docker nor a JVM. Only tests import this package.
package conformance

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

//go:embed testdata
var testdata embed.FS

// Manifest records where the response files came from.
type Manifest struct {
	// Image is the reference node image that the oracle was built on.
	Image string `json:"image"`
	// ReferenceVersion is the version that the reference node reports.
	ReferenceVersion string `json:"referenceVersion"`
	Files            []File `json:"files"`
}

// File is one response file.
type File struct {
	Name           string `json:"name"`
	Command        string `json:"command"`
	SHA256         string `json:"sha256"`
	RequestsSHA256 string `json:"requestsSha256"`
}

// Requests decodes every request of a suite, such as "parse".
func Requests[T any](suite string) ([]T, error) {
	return readLines[T](suite + ".requests.jsonl")
}

// Responses decodes the reference node's answers to a suite. They are in the
// order of the requests and carry the same names.
func Responses[T any](suite string) ([]T, error) {
	return readLines[T](suite + ".responses.jsonl")
}

func readLines[T any](name string) ([]T, error) {
	data, err := testdata.ReadFile("testdata/" + name)
	if err != nil {
		return nil, err
	}
	var values []T
	dec := json.NewDecoder(bytes.NewReader(data))
	for {
		var v T
		if err := dec.Decode(&v); err != nil {
			if errors.Is(err, io.EOF) {
				return values, nil
			}
			return nil, fmt.Errorf("%s: record %d: %w", name, len(values)+1, err)
		}
		values = append(values, v)
	}
}
