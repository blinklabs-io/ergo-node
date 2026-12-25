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

package logging

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/blinklabs-io/ergo-node/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLevelAndFormat(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	log, err := New(&out, config.Logging{Level: "warn", Format: "json"})
	require.NoError(t, err)
	log.Info("hidden")
	log.Warn("shown", "height", 7)
	var line map[string]any
	require.NoError(t, json.Unmarshal(out.Bytes(), &line), "exactly one JSON record")
	assert.Equal(t, "shown", line["msg"])
	assert.EqualValues(t, 7, line["height"])

	out.Reset()
	log, err = New(&out, config.Logging{Level: "debug", Format: "text"})
	require.NoError(t, err)
	log.Debug("shown")
	assert.Contains(t, out.String(), "level=DEBUG msg=shown")
}

func TestInvalidSettings(t *testing.T) {
	t.Parallel()
	_, err := New(&bytes.Buffer{}, config.Logging{Level: "loud", Format: "json"})
	require.Error(t, err)
	_, err = New(&bytes.Buffer{}, config.Logging{Level: "info", Format: "xml"})
	require.Error(t, err)
}
