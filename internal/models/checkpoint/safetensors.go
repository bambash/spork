package checkpoint

import (
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
	"slices"
)

// The layout of a safetensors file:
//
//	length:u64, little-endian
//	length bytes of JSON: an object that starts with '{'
//	the data of the tensors
//
// The JSON object maps the name of a tensor to its dtype, its shape and the
// two offsets of its data, counted from the end of the JSON. The key
// __metadata__ holds free text: a map from string to string.
const (
	lengthBytes = 8
	metadataKey = "__metadata__"

	// Limits on what the reader accepts. A file above one of them is
	// reported as corrupt.
	maxHeaderBytes = 100 << 20 // the JSON header
	maxDTypeBytes  = 32        // the name of one dtype
	maxDTypes      = 64        // different dtypes in one file

	// Limits on what the reader stores of __metadata__. An entry above one
	// of them is walked past and left out.
	maxMetadataEntries    = 256
	maxMetadataKeyBytes   = 256
	maxMetadataValueBytes = 64 << 10
	maxMetadataBytes      = 1 << 20 // all stored keys and values together
)

// Header is what the header of one safetensors file says.
type Header struct {
	// HeaderBytes is the length of the JSON header.
	HeaderBytes int64
	// DataBytes is the size of the tensor data: the file after the header.
	DataBytes int64
	// StatedBytes is the size of the file that the header states: the
	// length, the header, and the data to the end of the last tensor. It is
	// not larger than the file.
	StatedBytes int64
	// Tensors is the number of tensors.
	Tensors int64
	// Params is the number of parameters: the elements of all tensors.
	Params int64
	// ParamsByDType splits Params by the dtype of the tensor, in the names
	// of the format: F32, F16, BF16, I64, U8 and so on.
	ParamsByDType map[string]int64
	// Metadata holds the entries of __metadata__ that fit the limits of the
	// reader: 256 entries, 64 KiB for one value, 1 MiB together. An entry
	// that does not fit, or whose value is not a string, is left out.
	Metadata map[string]string
}

// ParseHeader reads the header of a safetensors file from r, which holds
// size bytes. It reads the JSON header as a stream and stores no tensor
// name. It does not read the tensor data.
//
// ParseHeader checks every tensor: the offsets are inside the file, no two
// tensors share a byte of the data, and the shape matches the size for a
// dtype that the reader knows. Tensors can touch, and the data can have
// bytes that no tensor takes. A tensor without data can have any offsets
// inside the file.
//
// For the check of the shared bytes, ParseHeader keeps 16 bytes for a run of
// tensors: tensors that follow each other in the header and in the data. A
// file whose header is in the order of its data is one run. No file takes
// more than 16 bytes for each of its tensors, and nothing else grows with
// the header.
//
// ParseHeader stops with the error of ctx when ctx ends.
func ParseHeader(ctx context.Context, r io.ReaderAt, size int64) (*Header, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("read the safetensors header: %w", err)
	}
	size = max(size, 0)
	n, err := headerLength(r, size)
	if err != nil {
		return nil, err
	}
	h, _, err := walkHeader(ctx, r, size, n)
	return h, err
}

// headerLength reads and checks the length of the JSON header of a
// safetensors file of size bytes.
func headerLength(r io.ReaderAt, size int64) (int64, error) {
	if size < lengthBytes {
		return 0, fmt.Errorf("%w: the file has %d bytes, the header length takes %d", ErrTruncated, size, lengthBytes)
	}
	// The length, and the first byte of the JSON when the file has one.
	var start [lengthBytes + 1]byte
	head := start[:min(size, int64(len(start)))]
	if err := readAt(r, head, 0); err != nil {
		return 0, fmt.Errorf("read the header length: %w", err)
	}
	n := binary.LittleEndian.Uint64(head)
	switch {
	case n == 0:
		return 0, fmt.Errorf("%w: the header length is 0", ErrCorrupt)
	case len(head) > lengthBytes && head[lengthBytes] != '{':
		// The format has no magic. A header that does not start an object
		// is the sign of another kind of file.
		return 0, fmt.Errorf("%w: the header does not start with '{'", ErrNotSafetensors)
	case n > maxHeaderBytes:
		return 0, fmt.Errorf("%w: a header of %d bytes, the limit is %d", ErrCorrupt, n, maxHeaderBytes)
	case n > uint64(size-lengthBytes):
		return 0, fmt.Errorf("%w: the header takes %d bytes, the file has %d after the length", ErrTruncated, n, size-lengthBytes)
	}
	return int64(n), nil
}

// walkHeader walks the JSON header of n bytes of a safetensors file of size
// bytes. stated is the size of the file that the header states.
//
// A file that ends before the data that its header names gives ErrTruncated.
// stated is then set all the same, because the walk goes to the end of the
// header. It is 0 with any other error.
func walkHeader(ctx context.Context, r io.ReaderAt, size, n int64) (h *Header, stated int64, err error) {
	end := lengthBytes + n
	w := headerWalk{
		l: newLexer(&region{ctx: ctx, r: r, off: lengthBytes, end: end}),
		h: &Header{HeaderBytes: n, DataBytes: size - end},
	}
	if err := w.run(); err != nil {
		return nil, 0, fmt.Errorf("read the safetensors header: %w", err)
	}
	if w.cut != nil {
		return nil, w.h.StatedBytes, fmt.Errorf("read the safetensors header: %w", w.cut)
	}
	return w.h, w.h.StatedBytes, nil
}

// errOverlap reports two tensors that share bytes of the data.
var errOverlap = fmt.Errorf("%w: two tensors share bytes of the data", ErrCorrupt)

// span is the place of a run of tensors in the data: the bytes from begin up
// to end, counted from the end of the header.
type span struct{ begin, end uint64 }

// headerWalk walks the JSON header and adds up what the tensors say.
type headerWalk struct {
	l *lexer
	h *Header
	// spans holds the runs of the tensors so far. A tensor that begins where
	// the tensor before it in the header ends is in the same run. A tensor
	// without data is in no run.
	spans  []span
	last   uint64       // where the data of the tensors so far ends
	stored int          // bytes of the metadata that h holds
	kinds  []dtypeCount // the dtypes seen so far
	// cut is the error for the first tensor whose data ends after the end of
	// the file. The walk goes on after it, to learn the size that the header
	// states and to check the rest of the header.
	cut error
	// name holds the start of the name of the current tensor, for errors.
	name    [64]byte
	nameLen int
}

// dtypeCount counts the parameters of one dtype.
type dtypeCount struct {
	name   string
	params int64
}

// tensor is one entry of the header.
type tensor struct {
	kind       int    // index into headerWalk.kinds
	params     uint64 // product of the shape
	overflow   bool   // the product does not fit in 64 bits
	empty      bool   // a dimension is 0, so the product is 0
	begin, end uint64
	// What the entry held so far. Each of the three is needed once.
	hasDType, hasShape, hasOffsets bool
}

func (w *headerWalk) run() error {
	l := w.l
	if err := l.enter('{'); err != nil {
		return err
	}
	for {
		key, more, err := l.member()
		if err != nil {
			return err
		}
		if !more {
			break
		}
		if string(key) == metadataKey {
			if err := w.metadata(); err != nil {
				return err
			}
			continue
		}
		// The read of the entry uses the buffer that holds the key.
		w.nameLen = copy(w.name[:], key)
		if err := w.tensor(); err != nil {
			return fmt.Errorf("tensor %d (%q): %w", w.h.Tensors+1, w.name[:w.nameLen], err)
		}
	}
	if err := l.end(); err != nil {
		return err
	}
	if err := w.overlap(); err != nil {
		return err
	}
	h := w.h
	if w.last > uint64(math.MaxInt64-lengthBytes-h.HeaderBytes) {
		return fmt.Errorf("%w: the header names more data than 63 bits count", ErrCorrupt)
	}
	h.StatedBytes = lengthBytes + h.HeaderBytes + int64(w.last)
	w.h.ParamsByDType = make(map[string]int64, len(w.kinds))
	for _, kind := range w.kinds {
		w.h.ParamsByDType[kind.name] = kind.params
	}
	return nil
}

// overlap reports two tensors that share a byte of the data. Such tensors
// would count parameters that the file does not hold.
//
// It sorts the runs by their first byte. No two tensors then share a byte
// when each run begins at or after the end of the run before it. A header
// of 100 MiB can hold about two million tensors, so the check must not
// compare every pair: the sort takes n log n steps.
func (w *headerWalk) overlap() error {
	slices.SortFunc(w.spans, func(a, b span) int {
		return cmp.Or(cmp.Compare(a.begin, b.begin), cmp.Compare(a.end, b.end))
	})
	for n := 1; n < len(w.spans); n++ {
		// Every byte of a run is the data of a tensor, and a run is not
		// empty. So the first byte of this run is in two tensors.
		if before, s := w.spans[n-1], w.spans[n]; s.begin < before.end {
			return fmt.Errorf("%w: byte %d", errOverlap, s.begin)
		}
	}
	return nil
}

// tensor reads one entry of the header and adds it to the totals.
func (w *headerWalk) tensor() error {
	l := w.l
	c, err := l.peek()
	if err != nil {
		return err
	}
	if c != '{' {
		return fmt.Errorf("%w: the entry is not an object", ErrCorrupt)
	}
	if err := l.enter('{'); err != nil {
		return err
	}
	t := tensor{params: 1}
	for {
		key, more, err := l.member()
		if err != nil {
			return err
		}
		if !more {
			break
		}
		switch string(key) {
		case "dtype":
			err = w.dtype(&t)
		case "shape":
			err = w.shape(&t)
		case "data_offsets":
			err = w.offsets(&t)
		default:
			err = l.skip()
		}
		if err != nil {
			return err
		}
	}
	return w.add(&t)
}

// dtype reads the dtype of an entry. The name is kept once for the file, so
// a header of many tensors does not hold a string for each.
func (w *headerWalk) dtype(t *tensor) error {
	if t.hasDType {
		return fmt.Errorf("%w: dtype is there twice", ErrCorrupt)
	}
	t.hasDType = true
	name, ok, err := w.l.short(maxDTypeBytes)
	if err != nil {
		return err
	}
	if !ok || len(name) == 0 {
		return fmt.Errorf("%w: dtype is not a string of 1 to %d bytes", ErrCorrupt, maxDTypeBytes)
	}
	for n := range w.kinds {
		if w.kinds[n].name == string(name) {
			t.kind = n
			return nil
		}
	}
	if len(w.kinds) == maxDTypes {
		return fmt.Errorf("%w: more than %d different dtypes", ErrCorrupt, maxDTypes)
	}
	t.kind = len(w.kinds)
	w.kinds = append(w.kinds, dtypeCount{name: string(name)})
	return nil
}

// shape reads the shape of an entry and multiplies the dimensions. An empty
// shape is a single value.
func (w *headerWalk) shape(t *tensor) error {
	if t.hasShape {
		return fmt.Errorf("%w: shape is there twice", ErrCorrupt)
	}
	t.hasShape = true
	l := w.l
	if err := l.enter('['); err != nil {
		return err
	}
	for {
		more, err := l.element()
		if err != nil || !more {
			return err
		}
		dim, err := l.uint()
		if err != nil {
			return err
		}
		if dim == 0 {
			t.empty = true
		}
		hi, lo := bits.Mul64(t.params, dim)
		if hi != 0 {
			t.overflow = true
		}
		t.params = lo
	}
}

// offsets reads the two data offsets of an entry.
func (w *headerWalk) offsets(t *tensor) error {
	if t.hasOffsets {
		return fmt.Errorf("%w: data_offsets is there twice", ErrCorrupt)
	}
	t.hasOffsets = true
	l := w.l
	if err := l.enter('['); err != nil {
		return err
	}
	count := 0
	for {
		more, err := l.element()
		if err != nil {
			return err
		}
		if !more {
			break
		}
		offset, err := l.uint()
		if err != nil {
			return err
		}
		switch count {
		case 0:
			t.begin = offset
		case 1:
			t.end = offset
		}
		// A hostile count stays small: it stops at 3.
		count = min(count+1, 3)
	}
	if count != 2 {
		return fmt.Errorf("%w: data_offsets does not hold two numbers", ErrCorrupt)
	}
	return nil
}

// add checks one entry against the file and adds it to the totals.
func (w *headerWalk) add(t *tensor) error {
	if !t.hasDType || !t.hasShape || !t.hasOffsets {
		return fmt.Errorf("%w: the entry needs dtype, shape and data_offsets", ErrCorrupt)
	}
	h := w.h
	if t.begin > t.end {
		return fmt.Errorf("%w: data_offsets run from %d back to %d", ErrCorrupt, t.begin, t.end)
	}
	if t.end > uint64(h.DataBytes) && w.cut == nil {
		w.cut = fmt.Errorf("tensor %d (%q): %w: the data of the tensor ends at byte %d, the file has %d bytes of data",
			h.Tensors+1, w.name[:w.nameLen], ErrTruncated, t.end, h.DataBytes)
	}
	size := t.end - t.begin

	params := t.params
	switch {
	case t.empty:
		params = 0
	case t.overflow:
		return fmt.Errorf("%w: the shape has more elements than 64 bits count", ErrCorrupt)
	}
	kind := &w.kinds[t.kind]
	if width := dtypeBytes(kind.name); width > 0 {
		if size%width != 0 || params != size/width {
			return fmt.Errorf("%w: %d elements of %s do not take the %d bytes of data_offsets", ErrCorrupt, params, kind.name, size)
		}
	} else if params/8 > size || (params/8 == size && params%8 != 0) {
		// A dtype that the reader does not know. An element takes one bit
		// at least.
		return fmt.Errorf("%w: %d elements do not fit in the %d bytes of data_offsets", ErrCorrupt, params, size)
	}
	if params > uint64(math.MaxInt64-h.Params) {
		return fmt.Errorf("%w: more parameters than 63 bits count", ErrCorrupt)
	}

	// A tensor without data shares no byte with another tensor, wherever
	// its offsets are: it is in no run.
	if size > 0 {
		if run := len(w.spans) - 1; run >= 0 && w.spans[run].end == t.begin {
			w.spans[run].end = t.end
		} else {
			w.spans = append(w.spans, span{begin: t.begin, end: t.end})
		}
	}
	w.last = max(w.last, t.end)
	h.Tensors++
	h.Params += int64(params)
	kind.params += int64(params)
	return nil
}

// dtypeBytes returns the size in bytes of one element of a dtype, and 0 for
// a dtype that the reader does not know. The format gains dtypes over time,
// and some are smaller than a byte.
func dtypeBytes(dtype string) uint64 {
	switch dtype {
	case "BOOL", "U8", "I8", "F8_E5M2", "F8_E4M3":
		return 1
	case "U16", "I16", "F16", "BF16":
		return 2
	case "U32", "I32", "F32":
		return 4
	case "U64", "I64", "F64":
		return 8
	}
	return 0
}

// metadata reads __metadata__ and stores the entries that fit the limits.
// When a key is there twice, the last one counts: a last value that cannot
// be stored removes the value before it.
func (w *headerWalk) metadata() error {
	l := w.l
	c, err := l.peek()
	if err != nil {
		return err
	}
	if c == 'n' {
		return l.skip()
	}
	if c != '{' {
		return fmt.Errorf("%w: %s is not an object", ErrCorrupt, metadataKey)
	}
	if err := l.enter('{'); err != nil {
		return err
	}
	for {
		key, more, err := l.member()
		if err != nil || !more {
			return err
		}
		_, known := w.h.Metadata[string(key)]
		if key == nil || len(key) > maxMetadataKeyBytes || (!known && len(w.h.Metadata) >= maxMetadataEntries) {
			if err := l.skip(); err != nil {
				return err
			}
			continue
		}
		// The read of the value uses the buffer that holds the key.
		name := string(key)
		room := min(maxMetadataValueBytes, maxMetadataBytes-w.stored-len(name))
		value, ok, err := l.text(max(room, 0))
		if err != nil {
			return err
		}
		// The limit of the read counts the text in the file. The string
		// can be longer than its text.
		if !ok || len(value) > room {
			delete(w.h.Metadata, name)
			continue
		}
		if w.h.Metadata == nil {
			w.h.Metadata = make(map[string]string)
		}
		w.h.Metadata[name] = value
		w.stored += len(name) + len(value)
	}
}

// region reads the bytes of r from off to end in order. An input that ends
// before end is reported as truncated. A read fails with the error of ctx
// when ctx has ended, so a walk over a long text stops.
type region struct {
	ctx context.Context
	r   io.ReaderAt
	off int64
	end int64
}

// Read implements io.Reader.
func (s *region) Read(p []byte) (int, error) {
	if s.off >= s.end {
		return 0, io.EOF
	}
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	if rest := s.end - s.off; int64(len(p)) > rest {
		p = p[:rest]
	}
	n, err := s.r.ReadAt(p, s.off)
	s.off += int64(n)
	if n == len(p) {
		return n, nil
	}
	if err == nil || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return n, fmt.Errorf("%w: the input ends at byte %d, before byte %d", ErrTruncated, s.off, s.end)
	}
	return n, err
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
