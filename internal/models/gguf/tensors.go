package gguf

import (
	"fmt"
	"math"
	"math/bits"
)

// Limits and defaults of the tensor table. A file above one of the limits is
// reported as corrupt.
const (
	// defaultAlignment is the alignment of the tensor data in a file without
	// the key general.alignment.
	defaultAlignment = 32
	// maxAlignment is the largest general.alignment that the reader accepts.
	// Real files use 32.
	maxAlignment = 1 << 20
	// maxTensorTableBytes is the limit for the whole tensor table. An entry
	// of a real table takes under 100 bytes, and a large model has a few
	// thousand tensors.
	maxTensorTableBytes = 64 << 20
	// maxTensorNameBytes is the limit for the name of one tensor. llama.cpp
	// takes names of up to 63 bytes; the reader leaves that rule to the
	// engine and only keeps the walk short.
	maxTensorNameBytes = 1 << 10
	// maxTensorDims is the number of dimensions that ggml gives a tensor.
	maxTensorDims = 4
	// maxStatedBytes is the limit for the size that one file states: 1 PiB.
	// Under it, the sizes of the files of a set of maxSplitFiles files add up
	// without an overflow.
	maxStatedBytes = 1 << 50
)

// tensorType is how ggml stores a tensor type: each block of blockSize
// values takes typeSize bytes.
type tensorType struct {
	blockSize uint64
	typeSize  uint64
}

// tensorTypeOf returns the storage of the ggml tensor type with the number
// n. The sizes are those of the block structures of ggml. A number that ggml
// no longer uses, or that is newer than this table, is unknown: ok is false.
func tensorTypeOf(n uint32) (t tensorType, ok bool) {
	switch n {
	case 0: // F32
		return tensorType{1, 4}, true
	case 1: // F16
		return tensorType{1, 2}, true
	case 2: // Q4_0
		return tensorType{32, 18}, true
	case 3: // Q4_1
		return tensorType{32, 20}, true
	case 6: // Q5_0
		return tensorType{32, 22}, true
	case 7: // Q5_1
		return tensorType{32, 24}, true
	case 8: // Q8_0
		return tensorType{32, 34}, true
	case 9: // Q8_1
		return tensorType{32, 36}, true
	case 10: // Q2_K
		return tensorType{256, 84}, true
	case 11: // Q3_K
		return tensorType{256, 110}, true
	case 12: // Q4_K
		return tensorType{256, 144}, true
	case 13: // Q5_K
		return tensorType{256, 176}, true
	case 14: // Q6_K
		return tensorType{256, 210}, true
	case 15: // Q8_K
		return tensorType{256, 292}, true
	case 16: // IQ2_XXS
		return tensorType{256, 66}, true
	case 17: // IQ2_XS
		return tensorType{256, 74}, true
	case 18: // IQ3_XXS
		return tensorType{256, 98}, true
	case 19: // IQ1_S
		return tensorType{256, 50}, true
	case 20: // IQ4_NL
		return tensorType{32, 18}, true
	case 21: // IQ3_S
		return tensorType{256, 110}, true
	case 22: // IQ2_S
		return tensorType{256, 82}, true
	case 23: // IQ4_XS
		return tensorType{256, 136}, true
	case 24: // I8
		return tensorType{1, 1}, true
	case 25: // I16
		return tensorType{1, 2}, true
	case 26: // I32
		return tensorType{1, 4}, true
	case 27: // I64
		return tensorType{1, 8}, true
	case 28: // F64
		return tensorType{1, 8}, true
	case 29: // IQ1_M
		return tensorType{256, 56}, true
	case 30: // BF16
		return tensorType{1, 2}, true
	case 34: // TQ1_0
		return tensorType{256, 54}, true
	case 35: // TQ2_0
		return tensorType{256, 66}, true
	case 39: // MXFP4
		return tensorType{32, 17}, true
	}
	return tensorType{}, false
}

// tensorData says where the tensor data of a file ends.
type tensorData struct {
	// end is the size that the file must have: the end of the tensor that
	// ends last, or the end of the tensor table when there is no tensor.
	end int64
	// exact is false when a tensor has a type that the reader cannot size.
	// end then counts only the start of that tensor, so it is a lower limit.
	exact bool
}

// tensorAlignment returns the alignment of the tensor data: the value of
// general.alignment, or 32 when the file does not have the key. ggml takes
// only a power of two.
func tensorAlignment(md Metadata) (uint64, error) {
	v, ok := md["general.alignment"]
	if !ok {
		return defaultAlignment, nil
	}
	a, ok := md.Uint("general.alignment")
	if !ok || a == 0 || a&(a-1) != 0 || a > maxAlignment {
		return 0, fmt.Errorf("%w: general.alignment is %v, want a power of two up to %d", ErrCorrupt, v, maxAlignment)
	}
	return a, nil
}

// tensorTable walks count entries of the tensor table from the offset of the
// cursor and works out where the tensor data ends. It reads no tensor data
// and stores nothing for a tensor, so a large count costs time and no
// memory. The caller has checked that count entries of the smallest size fit
// in the rest of the file.
func (c *cursor) tensorTable(count, alignment uint64) (tensorData, error) {
	var last uint64 // the end of the tensor data, from the start of the data
	exact := true
	for n := range count {
		end, known, err := c.tensorInfo()
		if err != nil {
			return tensorData{}, fmt.Errorf("tensor %d of %d: %w", n+1, count, err)
		}
		last = max(last, end)
		exact = exact && known
	}
	if count == 0 {
		return tensorData{end: c.off, exact: true}, nil
	}
	// The table ends inside the file and alignment is at most maxAlignment,
	// so the rounding cannot overflow.
	start := (uint64(c.off) + alignment - 1) &^ (alignment - 1)
	end, carry := bits.Add64(start, last, 0)
	if carry != 0 || end > maxStatedBytes {
		return tensorData{}, fmt.Errorf("%w: the tensor data ends %d bytes after offset %d, past the limit of %d bytes", ErrCorrupt, last, start, maxStatedBytes)
	}
	return tensorData{end: int64(end), exact: exact}, nil
}

// tensorInfo reads one entry of the tensor table: the name, the dimensions,
// the type and the offset. It returns where the data of the tensor ends,
// counted from the start of the tensor data. For a type that the reader
// cannot size, it returns the offset, which is a lower limit, and known
// false.
func (c *cursor) tensorInfo() (end uint64, known bool, err error) {
	nameLen, err := c.u64()
	if err != nil {
		return 0, false, err
	}
	if nameLen > maxTensorNameBytes {
		return 0, false, fmt.Errorf("%w: a tensor name of %d bytes, the limit is %d", ErrCorrupt, nameLen, maxTensorNameBytes)
	}
	if err := c.skip(nameLen); err != nil {
		return 0, false, err
	}
	dims, err := c.u32()
	if err != nil {
		return 0, false, err
	}
	if dims > maxTensorDims {
		return 0, false, fmt.Errorf("%w: a tensor of %d dimensions, the limit is %d", ErrCorrupt, dims, maxTensorDims)
	}
	// ggml counts dimensions and values in an int64, so a larger count is
	// impossible.
	values, row := uint64(1), uint64(1)
	for d := range dims {
		size, err := c.u64()
		if err != nil {
			return 0, false, err
		}
		hi, lo := bits.Mul64(values, size)
		if size > math.MaxInt64 || hi != 0 || lo > math.MaxInt64 {
			return 0, false, fmt.Errorf("%w: dimension %d of a tensor is %d, so the tensor holds more values than an int64 counts", ErrCorrupt, d+1, size)
		}
		values = lo
		if d == 0 {
			row = size
		}
	}
	typ, err := c.u32()
	if err != nil {
		return 0, false, err
	}
	offset, err := c.u64()
	if err != nil {
		return 0, false, err
	}
	if offset > maxStatedBytes {
		return 0, false, fmt.Errorf("%w: a tensor at offset %d of the tensor data, the limit is %d", ErrCorrupt, offset, maxStatedBytes)
	}
	t, ok := tensorTypeOf(typ)
	if !ok {
		return offset, false, nil
	}
	if row%t.blockSize != 0 {
		return 0, false, fmt.Errorf("%w: a row of %d values is not a whole number of blocks of %d values of the tensor type %d", ErrCorrupt, row, t.blockSize, typ)
	}
	hi, n := bits.Mul64(values/t.blockSize, t.typeSize)
	end, carry := bits.Add64(offset, n, 0)
	if hi != 0 || carry != 0 || end > maxStatedBytes {
		return 0, false, fmt.Errorf("%w: a tensor of %d values of the type %d at offset %d ends past the limit of %d bytes", ErrCorrupt, values, typ, offset, maxStatedBytes)
	}
	return end, true, nil
}
