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

// Package consensus implements the rules that decide whether blocks are valid.
package consensus

import (
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/blinklabs-io/ergo-node/params"
)

// DecodeCompact returns the number that a header stores in compact form: a length in
// bytes, followed by the three highest bytes. The highest bit of those is a sign.
func DecodeCompact(compact uint32) *big.Int {
	const sign = 0x800000
	mantissa := big.NewInt(int64(compact & (sign - 1)))
	size := uint(compact >> 24)
	if size > 3 {
		mantissa.Lsh(mantissa, 8*(size-3))
	} else {
		mantissa.Rsh(mantissa, 8*(3-size))
	}
	if compact&sign != 0 && size > 0 {
		mantissa.Neg(mantissa)
	}
	return mantissa
}

// EncodeCompact returns the compact form of a number that is not negative. All but
// the three highest bytes are lost, or the two highest if the first of them has its
// highest bit set.
func EncodeCompact(v *big.Int) uint32 {
	// The length leaves room for a sign bit. Zero takes one byte.
	size := uint(v.BitLen()/8 + 1)
	mantissa := new(big.Int)
	if size > 3 {
		mantissa.Rsh(v, 8*(size-3))
	} else {
		mantissa.Lsh(v, 8*(3-size))
	}
	return uint32(size<<24) | uint32(mantissa.Uint64()) //nolint:gosec // at most 32 bytes and 3 bytes
}

// precision is the factor that keeps the fractions of an interpolation.
const precision = 1_000_000_000

// ChainPoint holds what the difficulty depends on in a header.
type ChainPoint struct {
	Height uint32
	// Timestamp is in milliseconds.
	Timestamp uint64
	NBits     uint32
}

func (p ChainPoint) difficulty() *big.Int { return DecodeCompact(p.NBits) }

var errEpochs = errors.New("headers do not start epochs")

// RequiredDifficulty returns the difficulty of the block after parent. It asks for
// the ancestors of parent that it needs, so it works on any branch.
func RequiredDifficulty(
	network *params.Network, parent ChainPoint, ancestor func(height uint32) (ChainPoint, error),
) (*big.Int, error) {
	d := network.Difficulty
	height := parent.Height + 1
	eip37 := d.EIP37ActivationHeight != 0 && height >= d.EIP37ActivationHeight
	epochLength := d.EpochLength
	if eip37 {
		epochLength = d.EIP37EpochLength
	} else if v2 := network.Version2; height == v2.ActivationHeight || parent.Height == v2.ActivationHeight {
		return new(big.Int).SetBytes(v2.Difficulty), nil
	}
	if parent.Height%epochLength != 0 {
		return parent.difficulty(), nil
	}

	// The last headers of up to LastEpochs+1 epochs, oldest first.
	points := []ChainPoint{parent}
	for i := 1; i <= d.LastEpochs; i++ {
		back := uint32(i) * epochLength //nolint:gosec // a small number of epochs
		if back >= parent.Height {
			break
		}
		p, err := ancestor(parent.Height - back)
		if err != nil {
			return nil, fmt.Errorf("ancestor at height %d: %w", parent.Height-back, err)
		}
		points = append([]ChainPoint{p}, points...)
	}
	a := adjustment{interval: network.BlockInterval, epochLength: epochLength, initial: new(big.Int).SetBytes(d.Initial)}
	if eip37 {
		return a.eip37(points)
	}
	return a.interpolated(points)
}

// adjustment calculates difficulties from the last headers of consecutive epochs,
// oldest first.
type adjustment struct {
	interval    time.Duration
	epochLength uint32
	initial     *big.Int
}

// interpolated fits a line through the difficulties that would have suited past
// epochs and extends it by one epoch.
func (a adjustment) interpolated(points []ChainPoint) (*big.Int, error) {
	first, last := points[0], points[len(points)-1]
	// Timestamps are signed in the reference node.
	if len(points) == 1 || int64(first.Timestamp) >= int64(last.Timestamp) { //nolint:gosec // see above
		return normalize(first.difficulty()), nil
	}
	heights, difficulties := make([]int64, len(points)-1), make([]*big.Int, len(points)-1)
	for i, end := range points[1:] {
		if end.Height-points[i].Height != a.epochLength {
			return nil, errEpochs
		}
		var err error
		heights[i] = int64(end.Height)
		if difficulties[i], err = a.classic(points[i], end); err != nil {
			return nil, err
		}
	}
	result := interpolate(heights, difficulties, int64(last.Height)+int64(a.epochLength))
	if result.Sign() <= 0 {
		result = a.initial
	}
	return normalize(result), nil
}

// classic returns the difficulty at which the epoch between two headers would have
// taken the desired time.
func (a adjustment) classic(start, end ChainPoint) (*big.Int, error) {
	// Timestamps are signed in the reference node.
	elapsed := int64(end.Timestamp) - int64(start.Timestamp) //nolint:gosec // see above
	if elapsed == 0 {
		return nil, errors.New("epoch took no time")
	}
	d := end.difficulty()
	d.Mul(d, big.NewInt(a.interval.Milliseconds()))
	d.Mul(d, big.NewInt(int64(a.epochLength)))
	return d.Quo(d, big.NewInt(elapsed)), nil
}

// eip37 averages the interpolated and the classic difficulty, and limits how far
// each can move from the last one.
func (a adjustment) eip37(points []ChainPoint) (*big.Int, error) {
	if len(points) < 2 {
		return nil, errEpochs
	}
	last := points[len(points)-1].difficulty()
	predicted, err := a.interpolated(points)
	if err != nil {
		return nil, err
	}
	classic, err := a.classic(points[len(points)-2], points[len(points)-1])
	if err != nil {
		return nil, err
	}
	average := classic.Add(classic, limitChange(predicted, last))
	average.Quo(average, big.NewInt(2))
	return normalize(limitChange(average, last)), nil
}

// limitChange keeps a difficulty between half and one and a half of the last.
func limitChange(d, last *big.Int) *big.Int {
	limit := new(big.Int)
	if d.Cmp(last) > 0 {
		limit.Mul(last, big.NewInt(3))
		if limit.Quo(limit, big.NewInt(2)); d.Cmp(limit) > 0 {
			return limit
		}
	} else if limit.Quo(last, big.NewInt(2)); d.Cmp(limit) < 0 {
		return limit
	}
	return d
}

// interpolate evaluates at x the line of best fit through points, with the rounding
// of the reference node.
func interpolate(xs []int64, ys []*big.Int, x int64) *big.Int {
	if len(ys) == 1 {
		return ys[0]
	}
	size := big.NewInt(int64(len(xs)))
	xSum, ySum, xySum, x2Sum := new(big.Int), new(big.Int), new(big.Int), new(big.Int)
	for i, y := range ys {
		xi := big.NewInt(xs[i])
		xSum.Add(xSum, xi)
		ySum.Add(ySum, y)
		xySum.Add(xySum, new(big.Int).Mul(xi, y))
		x2Sum.Add(x2Sum, new(big.Int).Mul(xi, xi))
	}
	scale := big.NewInt(precision)

	slope := new(big.Int).Mul(xySum, size)
	slope.Sub(slope, new(big.Int).Mul(xSum, ySum))
	slope.Mul(slope, scale)
	divisor := new(big.Int).Mul(x2Sum, size)
	slope.Quo(slope, divisor.Sub(divisor, new(big.Int).Mul(xSum, xSum)))

	base := new(big.Int).Mul(ySum, scale)
	base.Sub(base, new(big.Int).Mul(slope, xSum))
	base.Quo(base, size)
	base.Quo(base, scale)

	slope.Mul(slope, big.NewInt(x))
	return base.Add(base, slope.Quo(slope, scale))
}

// normalize drops the digits that a header cannot store.
func normalize(d *big.Int) *big.Int { return DecodeCompact(EncodeCompact(d)) }
