// Package gguf reads what a GGUF file is without loading it: the header,
// the key-value block and the tensor table.
//
// The reader walks the key-value block and the tensor table through a small
// window and stops before the tensor data. It stores scalars, strings and
// short arrays, and walks past a long array such as the tokenizer vocabulary
// without storing it. From the tensor table it works out where the tensor
// data ends, so a file that was cut inside its tensor data is not complete.
// Every count and length from the file is checked against a limit and
// against the size of the file before it is used, so a damaged or hostile
// file gives an error and not a large allocation.
package gguf

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"time"
)

// Errors of Read and Parse. A returned error wraps one of them, so errors.Is
// tells the kinds apart. An error of the file system and the error of a
// context that ended are returned without a kind.
var (
	// ErrNotGGUF means the input does not start with the GGUF magic.
	ErrNotGGUF = errors.New("gguf: not a GGUF file")
	// ErrUnsupportedVersion means the file has a format version that this
	// reader does not know, or is big-endian.
	ErrUnsupportedVersion = errors.New("gguf: unsupported GGUF version")
	// ErrTruncated means the input ends before the data that its header names.
	ErrTruncated = errors.New("gguf: file is truncated")
	// ErrCorrupt means a field of the file is impossible, or is above a limit
	// of this reader. The error text says which field.
	ErrCorrupt = errors.New("gguf: file is corrupt")
)

// Origin says where a reported value came from.
type Origin string

// The origins of a value.
const (
	// OriginHeader marks a value read from the fixed header.
	OriginHeader Origin = "header"
	// OriginMetadata marks a value read from the key-value block.
	OriginMetadata Origin = "metadata"
	// OriginFileName marks a value derived from the name of the file.
	OriginFileName Origin = "file name"
	// OriginUnknown marks a value that no source gave.
	OriginUnknown Origin = "unknown"
)

// Kind says what a GGUF file holds.
type Kind string

// The kinds of GGUF file.
const (
	// KindModel is a model that an engine can serve.
	KindModel Kind = "model"
	// KindProjector is the vision projector of a model. It is loaded beside
	// the model and is not a model of its own.
	KindProjector Kind = "projector"
	// KindAdapter is an adapter that is applied to a model.
	KindAdapter Kind = "adapter"
	// KindOther is a file whose general.type this reader does not know.
	KindOther Kind = "other"
)

// Info is what a GGUF file says about itself.
type Info struct {
	// Version is the format version of the file: 2 or 3.
	Version uint32
	// TensorCount is the number of tensors in this file.
	TensorCount int64

	// Kind says whether the file is a model, a projector or an adapter.
	Kind Kind
	// KindOrigin is OriginMetadata when the key-value block names the kind,
	// OriginFileName when only the file name marks a projector, and
	// OriginUnknown when nothing says and Kind is the default, a model.
	KindOrigin Origin

	// Architecture is general.architecture.
	Architecture string
	// Draft reports that Architecture is the architecture of a draft head for
	// speculative decoding. Such a file runs only beside another model.
	Draft bool
	// Name is general.name.
	Name string
	// SizeLabel is general.size_label, for example "9B".
	SizeLabel string
	// ContextLength is the context length of the architecture in tokens.
	// It is 0 when the file does not say.
	ContextLength int64

	// FileType is general.file_type. It is valid when HasFileType is true.
	FileType uint32
	// HasFileType reports that the file has the key general.file_type.
	HasFileType bool
	// Quant is the quantisation, for example "Q4_K_M": the usual name of
	// FileType when this reader knows the number, and NameQuant when it
	// does not.
	Quant string
	// QuantOrigin is OriginMetadata when Quant comes from FileType,
	// OriginFileName when it comes from the file name, and OriginUnknown
	// when Quant is empty.
	QuantOrigin Origin
	// NameQuant is the quantisation that the file name states, in upper
	// case, or empty. It can say more than FileType: a name such as
	// UD-Q4_K_XL marks a scheme that the header has no number for.
	NameQuant string

	// HasChatTemplate reports the key tokenizer.chat_template.
	HasChatTemplate bool
	// Sampling holds the sampling defaults of the model.
	Sampling Sampling

	// SplitNo is the index of this file in its split set. The first file is
	// 0, and an engine is given that one. A later file of a set holds only
	// the split keys, so it has no architecture and no name.
	SplitNo int
	// SplitCount is the number of files of the split set, from split.count.
	// It is 0 or 1 for a model in one file.
	SplitCount int
	// Files lists the files of the split set in order, or only this file.
	// A set whose files cannot be named has only this file; Complete then
	// reports false.
	Files []File
	// DiskBytes is the sum of the sizes of the files that are present.
	DiskBytes int64
	// StatedBytes is the sum of the sizes that the files of the set state:
	// File.StatedBytes of each file. A file that was not read adds 0.
	StatedBytes int64
	// StatedExact reports that StatedBytes is exact: every file of the set
	// is present and was read, and the reader knows the type of every
	// tensor.
	StatedExact bool

	// Metadata holds the key-value pairs that the reader stored.
	Metadata Metadata
}

// File is one file of a split set.
type File struct {
	// Path is the path of the file. Parse does not know the folder and
	// gives the name only.
	Path string
	// Present reports that the file is on disk. Parse sees only its input,
	// so it reports that file as present and the others as not.
	Present bool
	// DiskBytes is the size of the file when it is present.
	DiskBytes int64
	// ModTime is the modification time of the file when it is present. Read
	// takes it from the same stat as DiskBytes, before it opens the file.
	ModTime time.Time
	// StatedBytes is the size that the file must have: where its tensor
	// data ends, from its tensor table. A file with no tensor ends with its
	// tensor table. A file may be larger. It is 0 when the file was not
	// read.
	StatedBytes int64
	// StatedExact reports that StatedBytes is exact. It is false when a
	// tensor has a type that the reader cannot size: StatedBytes then counts
	// only the start of that tensor, and is a lower limit.
	StatedExact bool
	// Problem says why a file that is present cannot be used: the error of
	// its read. It is empty when the file was read, and for a file that is
	// not present.
	Problem string
}

// Sampling holds the sampling defaults of a model. A nil field is not set.
type Sampling struct {
	Temperature *float64
	TopP        *float64
	TopK        *int64
	MinP        *float64
}

// Complete reports whether the model is whole: Files has the number of
// files that split.count states, and each one is on disk, was read up to
// its tensor data, and is at least as large as its tensor table states.
// A model in one file needs only that file.
//
// Complete does not read the tensor data, so it does not find damage
// inside it. When StatedExact is false, the size it checks is a lower
// limit.
func (i *Info) Complete() bool {
	if len(i.Files) != max(1, i.SplitCount) {
		return false
	}
	for _, f := range i.Files {
		if !f.Present || f.Problem != "" || f.DiskBytes < f.StatedBytes {
			return false
		}
	}
	return true
}

// Read reads the GGUF file at path. When the file belongs to a split set,
// Read looks beside it for the other files of the set, reports which of them
// are present, and reads each one up to its tensor data to learn the size
// that it states. A file of the set that cannot be read gets a Problem and
// does not fail Read.
//
// Read stops with the error of ctx when ctx ends.
func Read(ctx context.Context, path string) (*Info, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("read GGUF file: %w", err)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open GGUF file: %w", err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat GGUF file: %w", err)
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s is not a regular file", ErrNotGGUF, filepath.Base(path))
	}
	info, err := Parse(ctx, f, st.Size(), filepath.Base(path))
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(path)
	for n := range info.Files {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("look for the files of the split set: %w", err)
		}
		file := &info.Files[n]
		if file.Present {
			// The entry of the file that was read.
			file.Path = path
			continue
		}
		file.Path = filepath.Join(dir, file.Path)
		other, err := os.Stat(file.Path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("stat file %d of the split set: %w", n+1, err)
		}
		if other.Mode().IsRegular() {
			file.Present = true
			file.DiskBytes = other.Size()
			file.ModTime = other.ModTime()
			info.DiskBytes += other.Size()
			file.StatedBytes, file.StatedExact, file.Problem = readPart(ctx, file.Path, file.DiskBytes)
			if err := ctx.Err(); err != nil {
				return nil, fmt.Errorf("read file %d of the split set: %w", n+1, err)
			}
		}
	}
	info.setStated()
	return info, nil
}

// readPart reads another file of a split set up to its tensor data and
// returns the size that its tensor table states. When the file cannot be
// read, it returns the reason as a problem: the set is then incomplete,
// and the file that was asked for still reads.
func readPart(ctx context.Context, path string, size int64) (stated int64, exact bool, problem string) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false, fmt.Sprintf("open GGUF file: %v", err)
	}
	defer f.Close()
	head, _, err := readMetadata(ctx, f, size)
	if err != nil {
		return 0, false, err.Error()
	}
	return head.data.end, head.data.exact, ""
}

// Parse reads a GGUF file from r, which holds size bytes. It does not touch
// the file system. name is the name of the file and is used only for the
// facts that the name holds; it can be empty. Parse reads the tensor table
// of r and states where its tensor data ends; it reads no tensor data.
//
// Parse cannot see the other files of a split set. It lists them by name and
// reports them as not present.
//
// Parse stops with the error of ctx when ctx ends.
func Parse(ctx context.Context, r io.ReaderAt, size int64, name string) (*Info, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("read GGUF file: %w", err)
	}
	size = max(size, 0)
	head, md, err := readMetadata(ctx, r, size)
	if err != nil {
		return nil, err
	}
	info := &Info{
		Version:     head.version,
		TensorCount: head.tensors,
		Metadata:    md,
		NameQuant:   quantFromName(name),
		DiskBytes:   size,
	}
	info.Architecture, _ = md.Text("general.architecture")
	info.Draft = IsDraftArchitecture(info.Architecture)
	info.Name, _ = md.Text("general.name")
	info.SizeLabel, _ = md.Text("general.size_label")
	if info.Architecture != "" {
		if n, ok := md.Int(info.Architecture + ".context_length"); ok && n > 0 {
			info.ContextLength = n
		}
	}
	if ft, ok := md.Uint("general.file_type"); ok && ft <= math.MaxUint32 {
		info.FileType, info.HasFileType = uint32(ft), true
	}
	info.HasChatTemplate = md.hasText("tokenizer.chat_template")
	info.Sampling = Sampling{
		Temperature: optional(md.Float("general.sampling.temp")),
		TopP:        optional(md.Float("general.sampling.top_p")),
		MinP:        optional(md.Float("general.sampling.min_p")),
	}
	if k, ok := md.Int("general.sampling.top_k"); ok {
		info.Sampling.TopK = &k
	}

	info.setKind(name)
	info.setQuant()
	if err := info.setSplit(name, size, head.data); err != nil {
		return nil, err
	}
	info.setStated()
	return info, nil
}

// setKind decides what the file holds. The key-value block wins over the
// file name. A projector from before general.type existed has the
// architecture "clip" and no type.
func (i *Info) setKind(name string) {
	typ, hasType := i.Metadata.Text("general.type")
	switch {
	case typ == "mmproj" || typ == "projector":
		i.Kind, i.KindOrigin = KindProjector, OriginMetadata
	case typ == "adapter":
		i.Kind, i.KindOrigin = KindAdapter, OriginMetadata
	case i.Architecture == "clip":
		i.Kind, i.KindOrigin = KindProjector, OriginMetadata
	case typ == "model":
		i.Kind, i.KindOrigin = KindModel, OriginMetadata
	case hasType:
		i.Kind, i.KindOrigin = KindOther, OriginMetadata
	case nameSaysProjector(name):
		i.Kind, i.KindOrigin = KindProjector, OriginFileName
	default:
		i.Kind, i.KindOrigin = KindModel, OriginUnknown
	}
}

// setQuant picks the quantisation: a value that was read wins over a value
// that was derived from the file name.
func (i *Info) setQuant() {
	i.QuantOrigin = OriginUnknown
	if i.HasFileType {
		if q := fileTypeName(i.FileType); q != "" {
			i.Quant, i.QuantOrigin = q, OriginMetadata
			return
		}
	}
	if i.NameQuant != "" {
		i.Quant, i.QuantOrigin = i.NameQuant, OriginFileName
	}
}

// setSplit reads the split keys and lists the files of the set.
func (i *Info) setSplit(name string, size int64, data tensorData) error {
	no, _ := i.Metadata.Uint("split.no")
	count, _ := i.Metadata.Uint("split.count")
	if count > maxSplitFiles {
		return fmt.Errorf("%w: split.count is %d, the limit is %d", ErrCorrupt, count, maxSplitFiles)
	}
	if no >= max(count, 1) {
		return fmt.Errorf("%w: split.no is %d in a set of %d files", ErrCorrupt, no, count)
	}
	i.SplitNo, i.SplitCount = int(no), int(count)

	this := File{Path: name, Present: true, DiskBytes: size, StatedBytes: data.end, StatedExact: data.exact}
	names, ok := splitNames(name, i.SplitNo, i.SplitCount)
	if !ok {
		i.Files = []File{this}
		return nil
	}
	i.Files = make([]File, len(names))
	for n, file := range names {
		i.Files[n] = File{Path: file}
	}
	i.Files[i.SplitNo] = this
	return nil
}

// setStated sums the sizes that the files state. Each is at most
// maxStatedBytes and a set has at most maxSplitFiles files, so the sum
// fits in an int64.
func (i *Info) setStated() {
	i.StatedBytes = 0
	i.StatedExact = len(i.Files) == max(1, i.SplitCount)
	for _, f := range i.Files {
		i.StatedBytes += f.StatedBytes
		i.StatedExact = i.StatedExact && f.Present && f.Problem == "" && f.StatedExact
	}
}

// optional returns a pointer to f, or nil when the value is absent. The
// value is finite: Metadata holds no other number.
func optional(f float64, ok bool) *float64 {
	if !ok {
		return nil
	}
	return &f
}
