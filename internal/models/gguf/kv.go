package gguf

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
	"strconv"
	"strings"
)

// The layout of a GGUF file. All numbers are little-endian.
//
//	magic[4] version:u32 tensor_count:u64 kv_count:u64
//	kv_count pairs: key (length:u64 and bytes), type:u32, value
//	tensor_count entries: name (length:u64 and bytes), n_dims:u32,
//	n_dims dimensions:u64, type:u32, offset:u64
//	padding to general.alignment, then the tensor data, which this
//	reader does not read
//
// A string value is a length:u64 and bytes. An array value is an element
// type:u32, a count:u64 and the elements.
const (
	magic      = "GGUF"
	headerSize = 24

	// Limits on what the reader accepts. A file above one of them is
	// reported as corrupt.
	maxKVCount    = 1 << 16   // key-value pairs
	maxKeyBytes   = 1<<16 - 1 // the format's own limit for a key
	maxKVBytes    = 256 << 20 // the whole key-value block
	maxArrayDepth = 4         // arrays inside arrays
	maxSplitFiles = 1024      // files of one split set

	// Limits on what the reader stores. A value above one of them is
	// walked past and recorded as a Skipped.
	maxStoredKeyBytes    = 256
	maxStoredStringBytes = 64 << 10
	maxStoredArrayLen    = 64
	maxStoredBytes       = 4 << 20 // all stored strings and arrays together

	// What an element of a stored array is charged against maxStoredBytes,
	// on top of its bytes: its slot in the []any, and the header of a
	// string. Without the charge, a file of many short arrays would take
	// several times its size in memory.
	slotBytes = 16
	textBytes = 16

	// windowSize is how much of the file the reader holds at one time. A
	// stored string is read from the window, so the window is as large as
	// the longest stored string.
	windowSize = maxStoredStringBytes

	// minTensorInfoBytes is the smallest entry of the tensor table: an empty
	// name, no dimensions, a type and an offset.
	minTensorInfoBytes = 24
)

// ValueType is the type of a metadata value, with the number that the GGUF
// format gives it.
type ValueType uint32

// The value types of the GGUF format.
const (
	TypeUint8 ValueType = iota
	TypeInt8
	TypeUint16
	TypeInt16
	TypeUint32
	TypeInt32
	TypeFloat32
	TypeBool
	TypeString
	TypeArray
	TypeUint64
	TypeInt64
	TypeFloat64
)

// String returns the name of the type, for example "uint32" or "array".
func (t ValueType) String() string {
	names := [...]string{"uint8", "int8", "uint16", "int16", "uint32", "int32", "float32", "bool", "string", "array", "uint64", "int64", "float64"}
	if int64(t) < int64(len(names)) {
		return names[t]
	}
	return fmt.Sprintf("type %d", uint32(t))
}

// scalarSize returns the size in bytes of a value of a fixed-size type, and
// 0 for a string, an array and an unknown type.
func (t ValueType) scalarSize() int {
	switch t {
	case TypeUint8, TypeInt8, TypeBool:
		return 1
	case TypeUint16, TypeInt16:
		return 2
	case TypeUint32, TypeInt32, TypeFloat32:
		return 4
	case TypeUint64, TypeInt64, TypeFloat64:
		return 8
	}
	return 0
}

// Metadata holds the key-value pairs of a GGUF file. A value has the Go type
// that matches its GGUF type: uint8, int8, uint16, int16, uint32, int32,
// float32, bool, string, uint64, int64 or float64, and []any for an array of
// those. A value that the reader did not store is a Skipped.
//
// Every value encodes as JSON. A number that is not finite does not, so it
// is a Skipped.
type Metadata map[string]any

// Skipped stands in Metadata for a value that the reader did not store: an
// array of more than 64 elements, a string of more than 64 KiB, an array of
// arrays, a value that came after the space for stored values was used up,
// or a number that is not finite (NaN or an infinity), alone or in an array.
type Skipped struct {
	// Type is the type of the value.
	Type ValueType
	// ElemType is the element type of an array.
	ElemType ValueType
	// Len is the number of elements of an array, or the number of bytes of
	// a string. It is 0 for a number.
	Len uint64
}

// Text returns the string value of key.
func (m Metadata) Text(key string) (string, bool) {
	s, ok := m[key].(string)
	return s, ok
}

// hasText reports a string value of key that is not empty, stored or not.
func (m Metadata) hasText(key string) bool {
	switch v := m[key].(type) {
	case string:
		return v != ""
	case Skipped:
		return v.Type == TypeString
	}
	return false
}

// Uint returns the value of key when it is an integer of any width that is
// not negative.
func (m Metadata) Uint(key string) (uint64, bool) {
	switch v := m[key].(type) {
	case uint8:
		return uint64(v), true
	case uint16:
		return uint64(v), true
	case uint32:
		return uint64(v), true
	case uint64:
		return v, true
	}
	if n, ok := m.signed(key); ok && n >= 0 {
		return uint64(n), true
	}
	return 0, false
}

// Int returns the value of key when it is an integer of any width that fits
// in an int64.
func (m Metadata) Int(key string) (int64, bool) {
	if n, ok := m.signed(key); ok {
		return n, true
	}
	if n, ok := m.Uint(key); ok && n <= math.MaxInt64 {
		return int64(n), true
	}
	return 0, false
}

// signed returns the value of key when it has a signed integer type.
func (m Metadata) signed(key string) (int64, bool) {
	switch v := m[key].(type) {
	case int8:
		return int64(v), true
	case int16:
		return int64(v), true
	case int32:
		return int64(v), true
	case int64:
		return v, true
	}
	return 0, false
}

// Float returns the value of key when it is a number. A float32 gives the
// float64 with the same shortest decimal form, so 0.8 stays 0.8.
func (m Metadata) Float(key string) (float64, bool) {
	switch v := m[key].(type) {
	case float32:
		return widen(v), true
	case float64:
		return v, true
	}
	if n, ok := m.Int(key); ok {
		return float64(n), true
	}
	if n, ok := m.Uint(key); ok {
		return float64(n), true
	}
	return 0, false
}

// widen converts a float32 to the float64 with the same shortest decimal
// form. A plain conversion turns 0.8 into 0.800000011920929.
func widen(f float32) float64 {
	wide, err := strconv.ParseFloat(strconv.FormatFloat(float64(f), 'g', -1, 32), 64)
	if err != nil {
		return float64(f)
	}
	return wide
}

// header is the fixed start of a GGUF file, and where its tensor data ends.
type header struct {
	version uint32
	tensors int64
	data    tensorData
}

// readMetadata reads the header, walks the key-value block and walks the tensor table.
func readMetadata(ctx context.Context, r io.ReaderAt, size int64) (header, Metadata, error) {
	le := binary.LittleEndian
	head := make([]byte, min(size, headerSize))
	if err := readAt(r, head, 0); err != nil {
		return header{}, nil, fmt.Errorf("read the GGUF header: %w", err)
	}
	if len(head) < len(magic) {
		// A file that stops inside the magic is cut short. Any other short
		// file is something else.
		if strings.HasPrefix(magic, string(head)) {
			return header{}, nil, fmt.Errorf("%w: the file has %d bytes, the header needs %d", ErrTruncated, len(head), headerSize)
		}
		return header{}, nil, ErrNotGGUF
	}
	if string(head[:len(magic)]) != magic {
		return header{}, nil, ErrNotGGUF
	}
	if len(head) < 8 {
		return header{}, nil, fmt.Errorf("%w: the file has %d bytes, the header needs %d", ErrTruncated, len(head), headerSize)
	}
	version := le.Uint32(head[4:])
	if version != 2 && version != 3 {
		if swapped := bits.ReverseBytes32(version); swapped >= 1 && swapped <= 3 {
			return header{}, nil, fmt.Errorf("%w: version %d in big-endian byte order", ErrUnsupportedVersion, swapped)
		}
		return header{}, nil, fmt.Errorf("%w: version %d", ErrUnsupportedVersion, version)
	}
	if len(head) < headerSize {
		return header{}, nil, fmt.Errorf("%w: the file has %d bytes, the header needs %d", ErrTruncated, len(head), headerSize)
	}
	tensors := le.Uint64(head[8:])
	pairs := le.Uint64(head[16:])
	if pairs > maxKVCount {
		return header{}, nil, fmt.Errorf("%w: %d key-value pairs, the limit is %d", ErrCorrupt, pairs, maxKVCount)
	}

	p := parser{
		c: cursor{
			ctx:      ctx,
			r:        r,
			size:     size,
			limit:    min(size, headerSize+maxKVBytes),
			off:      headerSize,
			win:      make([]byte, 0, windowSize),
			block:    "the key-value block",
			blockMax: maxKVBytes,
		},
		md: make(Metadata),
	}
	for n := range pairs {
		if err := p.pair(); err != nil {
			return header{}, nil, fmt.Errorf("key-value pair %d of %d: %w", n+1, pairs, err)
		}
	}
	// The tensor table follows. A count that cannot fit in the rest of the
	// file means the file was cut. The check also bounds the walk of the
	// table by the size of the file.
	if rest := uint64(size - p.c.off); tensors > rest/minTensorInfoBytes {
		return header{}, nil, fmt.Errorf("%w: the header names %d tensors, the file has %d bytes after the key-value block", ErrTruncated, tensors, rest)
	}
	alignment, err := tensorAlignment(p.md)
	if err != nil {
		return header{}, nil, err
	}
	p.c.block, p.c.blockMax = "the tensor table", maxTensorTableBytes
	p.c.limit = min(size, p.c.off+maxTensorTableBytes)
	data, err := p.c.tensorTable(tensors, alignment)
	if err != nil {
		return header{}, nil, err
	}
	return header{version: version, tensors: int64(tensors), data: data}, p.md, nil
}

// cursor reads the file forward through a window. It never reads past limit.
type cursor struct {
	// ctx ends the walk early. The cursor checks it each time it fills the
	// window, and every loop of the walk takes its bytes from the window.
	ctx      context.Context
	r        io.ReaderAt
	size     int64  // size of the file
	limit    int64  // end of what the cursor may read; at most size
	off      int64  // offset of the next byte; at most limit
	win      []byte // the bytes of the file from winOff
	winOff   int64
	block    string // what the cursor walks, for its errors
	blockMax int64  // the limit of the reader for that block
}

// check reports whether the next n bytes are inside the file and inside the
// limit. A length above the limit of the reader is corrupt. A smaller length
// that points past the end of the file means the file was cut.
func (c *cursor) check(n uint64) error {
	switch {
	case n > maxKVBytes:
		return fmt.Errorf("%w: a length of %d bytes at offset %d, the limit is %d", ErrCorrupt, n, c.off, maxKVBytes)
	case n > uint64(c.size-c.off):
		return fmt.Errorf("%w: %d bytes are needed at offset %d, the file has %d", ErrTruncated, n, c.off, c.size)
	case n > uint64(c.limit-c.off):
		return fmt.Errorf("%w: %s is larger than %d bytes", ErrCorrupt, c.block, c.blockMax)
	}
	return nil
}

// take returns the next n bytes and moves past them. n is at most
// windowSize. The slice is valid until the next call of take.
func (c *cursor) take(n int) ([]byte, error) {
	if err := c.check(uint64(n)); err != nil {
		return nil, err
	}
	if c.off < c.winOff || c.off+int64(n) > c.winOff+int64(len(c.win)) {
		if err := c.ctx.Err(); err != nil {
			return nil, fmt.Errorf("read %s: %w", c.block, err)
		}
		c.winOff = c.off
		c.win = c.win[:min(int64(cap(c.win)), c.limit-c.off)]
		if err := readAt(c.r, c.win, c.off); err != nil {
			c.win = c.win[:0]
			return nil, fmt.Errorf("read %s: %w", c.block, err)
		}
	}
	start := c.off - c.winOff
	c.off += int64(n)
	return c.win[start : start+int64(n)], nil
}

// skip moves past the next n bytes without reading them.
func (c *cursor) skip(n uint64) error {
	if err := c.check(n); err != nil {
		return err
	}
	c.off += int64(n)
	return nil
}

func (c *cursor) u32() (uint32, error) {
	b, err := c.take(4)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint32(b), nil
}

func (c *cursor) u64() (uint64, error) {
	b, err := c.take(8)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint64(b), nil
}

// parser walks the key-value block and stores what fits the limits.
type parser struct {
	c      cursor
	md     Metadata
	stored uint64 // what the strings and arrays of md are charged
}

// room reports whether n more bytes of values fit in what the reader stores.
func (p *parser) room(n uint64) bool {
	return p.stored+n <= maxStoredBytes
}

// pair reads one key and its value.
func (p *parser) pair() error {
	keyLen, err := p.c.u64()
	if err != nil {
		return err
	}
	if keyLen > maxKeyBytes {
		return fmt.Errorf("%w: a key of %d bytes, the limit is %d", ErrCorrupt, keyLen, maxKeyBytes)
	}
	// No real key is near the limit for stored keys. A longer one is
	// walked past with its value, so its bytes are never held.
	store := keyLen <= maxStoredKeyBytes
	var key string
	if store {
		b, err := p.c.take(int(keyLen))
		if err != nil {
			return err
		}
		key = string(b)
		if _, dup := p.md[key]; dup {
			return fmt.Errorf("%w: the key %q is there twice", ErrCorrupt, key)
		}
	} else if err := p.c.skip(keyLen); err != nil {
		return err
	}
	var v any
	typ, err := p.c.u32()
	if err == nil {
		v, err = p.value(ValueType(typ), store)
	}
	switch {
	case err != nil && store:
		return fmt.Errorf("key %q: %w", key, err)
	case err != nil:
		return fmt.Errorf("the value of a key of %d bytes: %w", keyLen, err)
	case store:
		p.md[key] = v
	}
	return nil
}

// value reads one value of type t. With store false it only walks past it.
func (p *parser) value(t ValueType, store bool) (any, error) {
	if size := t.scalarSize(); size > 0 {
		b, err := p.c.take(size)
		if err != nil {
			return nil, err
		}
		v := scalar(t, b)
		if !isFinite(v) {
			return Skipped{Type: t}, nil
		}
		return v, nil
	}
	switch t {
	case TypeString:
		n, err := p.c.u64()
		if err != nil {
			return nil, err
		}
		if store && n <= maxStoredStringBytes && p.room(n) {
			b, err := p.c.take(int(n))
			if err != nil {
				return nil, err
			}
			p.stored += n
			return string(b), nil
		}
		return Skipped{Type: TypeString, Len: n}, p.c.skip(n)
	case TypeArray:
		return p.array(store, 1)
	}
	return nil, fmt.Errorf("%w: a value of the unknown type %d", ErrCorrupt, uint32(t))
}

// array reads one array value. depth is 1 for an array that is the value of
// a key. An array is stored only when it is short; a long one, such as a
// vocabulary of hundreds of thousands of entries, is walked past.
func (p *parser) array(store bool, depth int) (any, error) {
	elem, err := p.c.u32()
	if err != nil {
		return nil, err
	}
	count, err := p.c.u64()
	if err != nil {
		return nil, err
	}
	et := ValueType(elem)
	skipped := Skipped{Type: TypeArray, ElemType: et, Len: count}

	if size := uint64(et.scalarSize()); size > 0 {
		if count > maxKVBytes/size {
			return nil, fmt.Errorf("%w: an array of %d elements, the limit for the block is %d bytes", ErrCorrupt, count, maxKVBytes)
		}
		if !store || count > maxStoredArrayLen || !p.room(count*(size+slotBytes)) {
			return skipped, p.c.skip(count * size)
		}
		vals := make([]any, count)
		finite := true
		for n := range vals {
			b, err := p.c.take(int(size))
			if err != nil {
				return nil, err
			}
			vals[n] = scalar(et, b)
			finite = finite && isFinite(vals[n])
		}
		if !finite {
			return skipped, nil
		}
		p.stored += count * (size + slotBytes)
		return vals, nil
	}

	switch et {
	case TypeString:
		if store && count <= maxStoredArrayLen {
			return p.shortStrings(count)
		}
		// The count is not trusted. Each element takes at least 8 bytes,
		// so the walk ends at the limit of the cursor at the latest.
		for range count {
			n, err := p.c.u64()
			if err != nil {
				return nil, err
			}
			if err := p.c.skip(n); err != nil {
				return nil, err
			}
		}
		return skipped, nil
	case TypeArray:
		if depth >= maxArrayDepth {
			return nil, fmt.Errorf("%w: arrays are nested more than %d deep", ErrCorrupt, maxArrayDepth)
		}
		// Each element takes at least 12 bytes, so this walk also ends at
		// the limit of the cursor.
		for range count {
			if _, err := p.array(false, depth+1); err != nil {
				return nil, err
			}
		}
		return skipped, nil
	}
	return nil, fmt.Errorf("%w: an array of the unknown element type %d", ErrCorrupt, elem)
}

// shortStrings reads an array of at most maxStoredArrayLen strings. It gives
// up storing and only walks when an element is long or the space is used up.
func (p *parser) shortStrings(count uint64) (any, error) {
	vals := make([]any, 0, count)
	var size uint64
	keep := true
	for range count {
		n, err := p.c.u64()
		if err != nil {
			return nil, err
		}
		if keep && n <= maxStoredStringBytes && p.room(size+n+slotBytes+textBytes) {
			b, err := p.c.take(int(n))
			if err != nil {
				return nil, err
			}
			vals = append(vals, string(b))
			size += n + slotBytes + textBytes
			continue
		}
		keep = false
		if err := p.c.skip(n); err != nil {
			return nil, err
		}
	}
	if !keep {
		return Skipped{Type: TypeArray, ElemType: TypeString, Len: count}, nil
	}
	p.stored += size
	return vals, nil
}

// scalar decodes a value of a fixed-size type from its bytes.
func scalar(t ValueType, b []byte) any {
	le := binary.LittleEndian
	switch t {
	case TypeUint8:
		return b[0]
	case TypeInt8:
		return int8(b[0])
	case TypeBool:
		return b[0] != 0
	case TypeUint16:
		return le.Uint16(b)
	case TypeInt16:
		return int16(le.Uint16(b))
	case TypeUint32:
		return le.Uint32(b)
	case TypeInt32:
		return int32(le.Uint32(b))
	case TypeFloat32:
		return math.Float32frombits(le.Uint32(b))
	case TypeUint64:
		return le.Uint64(b)
	case TypeInt64:
		return int64(le.Uint64(b))
	case TypeFloat64:
		return math.Float64frombits(le.Uint64(b))
	}
	return nil
}

// isFinite reports whether v encodes as JSON: it is not a float that is NaN
// or an infinity.
func isFinite(v any) bool {
	switch f := v.(type) {
	case float32:
		return !math.IsNaN(float64(f)) && !math.IsInf(float64(f), 0)
	case float64:
		return !math.IsNaN(f) && !math.IsInf(f, 0)
	}
	return true
}

// readAt fills p from r at off. A short read means the input is shorter than
// the caller was told, which is a truncated file.
func readAt(r io.ReaderAt, p []byte, off int64) error {
	n, err := r.ReadAt(p, off)
	if n == len(p) {
		return nil
	}
	if err == nil || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return fmt.Errorf("%w: wanted %d bytes at offset %d, got %d", ErrTruncated, len(p), off, n)
	}
	return err
}
