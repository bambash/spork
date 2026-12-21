package checkpoint

import (
	"bytes"
	"math"
	"strings"
)

// Limits on what the reader keeps from the JSON files of a checkpoint. A
// value above one of them is left out.
const (
	maxTextBytes      = 256 // one name, such as a model type
	maxListLen        = 16  // the architectures
	maxAutoMapEntries = 64
	maxTargets        = 4 // the classes of one auto_map entry

	// maxConfigDepth is how many objects below the top level of config.json
	// the reader walks into for values: the config of a part of the model,
	// and an object inside that one.
	maxConfigDepth = 2
	// configSuffix ends the key of an object that the reader walks into.
	configSuffix = "_config"
	// ropeScalingKey and ropeParametersKey are the keys of more objects that
	// the reader walks into: the settings of the position encoding of the
	// model, in the two forms that the writers use. They count for the depth
	// as a config does.
	ropeScalingKey    = "rope_scaling"
	ropeParametersKey = "rope_parameters"

	// maxLength is the largest context length that the reader believes.
	// Files hold placeholders far above it, such as 1e30 for "no limit".
	maxLength = 1 << 30

	// gptqMethod is the method of a checkpoint whose quantize_config.json
	// names none: the GPTQ tools write that file.
	gptqMethod = "gptq"
)

// config is what config.json says.
type config struct {
	architectures []string

	// archElems counts the elements of the architectures list, all of them.
	// archOther is set when one element is not a draft name, or when the list
	// has more than maxListLen elements. The list is a draft when archElems
	// is above 0 and archOther is false: a longer list is a model.
	archElems int
	archOther bool

	modelType string
	dtype     string
	autoMap   autoMap
	// quant is the quantisation config that counts: the first of quantPaths
	// that is there.
	quant      quantConfig
	hasVision  bool
	context    int64
	contextKey string
	values     Values
	// cut is the number of values that the walk left out of values because
	// of a limit: see Info.ConfigCut.
	cut int
}

// quantConfig is what one quantisation config says.
type quantConfig struct {
	found  bool // the config is there and is an object
	method string
	format string
}

// quantPaths names the objects of config.json that hold a quantisation
// config, in the order of preference.
func quantPaths() [3]string {
	return [3]string{"quantization_config", "compression_config", textQuantPath}
}

// The quantisation config of the text part, and its place in quantPaths.
const (
	textQuantPath  = "text_config.quantization_config"
	textQuantIndex = 2
)

// contextKeys names the keys that hold a context length, in the order of
// preference.
func contextKeys() [3]string {
	return [3]string{"max_position_embeddings", "n_positions", "max_seq_len"}
}

// lengths holds the context lengths that one object states, in the order of
// contextKeys. An entry is 0 when the key is absent or holds no usable
// number.
type lengths [3]int64

// first returns the first usable length in the order of preference, and the
// key that holds it.
func (n *lengths) first() (int64, string) {
	for rank, name := range contextKeys() {
		if n[rank] > 0 {
			return n[rank], name
		}
	}
	return 0, ""
}

// The facts of config.json that have a field of their own.
type factKind int

const (
	factNone factKind = iota
	factArchitectures
	factAutoMap
	factModelType
	factDType
	factTorchDType
	factTextConfig
	factLength      // with 3*part+rank: part 0 is the model, part 1 its text part
	factQuant       // with the index into quantPaths
	factQuantMethod // the same
	factQuantFormat // the same
)

// configWalk walks config.json. It keeps the small values of the top level
// and of the objects that it walks into, and the facts that have a field.
//
// When a key is there twice, the last one counts, as it does for the loaders
// that read the file. That also holds for an object: its values replace all
// the values of the object before it.
type configWalk struct {
	l *lexer
	c *config
	// path is the dotted path of the member that the walk is at: the keys of
	// the open objects with a dot after each, and the key of the member.
	path []byte
	// open[d] holds the values of the open object at depth d. Below the top
	// level it is nil until the object, or an object inside it, stores a
	// value. So a file with many empty objects makes no nodes.
	open [maxConfigDepth + 1]*node
	// span[d] is where the key of the open object at depth d is in path.
	span [maxConfigDepth + 1]struct{ from, to int }
	// full reports that a sign of a vision part found no room in the values.
	full bool
	// elems holds the elements of the list that the walk is at. The walk uses
	// its memory again for the next list.
	elems []any

	dtype, torchDType string
	top, text         lengths
	quants            [3]quantConfig
}

// read walks config.json. A key with a value of an unexpected kind is left
// out, so one odd value does not hide the rest.
func (c *config) read(l *lexer) error {
	w := configWalk{l: l, c: c}
	root := &node{}
	w.open[0] = root
	if err := w.object(0); err != nil {
		return err
	}
	if err := l.end(); err != nil {
		return err
	}

	c.values = make(Values, root.count)
	root.flatten("", c.values)
	c.hasVision = w.full || root.signs > 0
	for _, child := range root.children {
		c.hasVision = c.hasVision || child.signs > 0
	}
	// Newer files write dtype, older ones torch_dtype.
	c.dtype = w.dtype
	if c.dtype == "" {
		c.dtype = w.torchDType
	}
	// The keys of the model itself win over the keys of its text part. A
	// model with a vision part states the context length only there.
	if n, key := w.top.first(); n > 0 {
		c.context, c.contextKey = n, key
	} else if n, key := w.text.first(); n > 0 {
		c.context, c.contextKey = n, "text_config."+key
	}
	for _, quant := range w.quants {
		if quant.found {
			c.quant = quant
			break
		}
	}
	return nil
}

// object walks the members of the object at the given depth.
func (w *configWalk) object(depth int) error {
	if err := w.l.enter('{'); err != nil {
		return err
	}
	for {
		// The limit of a key of the values counts the key. Its text in the
		// file can be six times as long.
		key, more, err := w.l.nextMember(6 * maxValueKeyBytes)
		if err != nil || !more {
			return err
		}
		base := len(w.path)
		if key == nil || base+len(key) > maxValueKeyBytes || bytes.IndexByte(key, '.') >= 0 {
			// A key that the values do not hold. No fact has such a key.
			if err := w.l.skip(); err != nil {
				return err
			}
			continue
		}
		// The lexer uses the memory of the key again, so the walk copies
		// the key before it reads the value.
		w.path = append(w.path, key...)
		err = w.member(depth, base)
		w.path = w.path[:base]
		if err != nil {
			return err
		}
	}
}

// member reads the value of the member at w.path. The key of the member
// starts at base.
func (w *configWalk) member(depth, base int) error {
	l := w.l
	name := w.path[base:]
	first, err := l.peek()
	if err != nil {
		return err
	}
	w.forget(depth, name)
	fact, n := w.fact()
	// A sign of a vision part is a key that names one, at the top level or
	// in an object of the top level that the walk goes into, with a value
	// other than null and false.
	sign := depth <= 1 && visionKey(name)

	switch first {
	case '{':
		w.note(fact, n, nil, true)
		if sign && !w.store(depth, name, visionSign{}) {
			w.full = true
		}
		switch {
		case fact == factAutoMap:
			w.c.autoMap, err = readAutoMap(l, false)
			return err
		case depth < maxConfigDepth && (hasSuffix(name, configSuffix) || string(name) == ropeScalingKey || string(name) == ropeParametersKey):
			w.span[depth+1].from, w.span[depth+1].to = base, len(w.path)
			w.path = append(w.path, '.')
			w.open[depth+1] = nil
			err = w.object(depth + 1)
			w.open[depth+1] = nil
			return err
		}
		return l.skip()
	case '[':
		w.note(fact, n, nil, false)
		return w.list(depth, name, sign, fact == factArchitectures)
	case 'n':
		w.note(fact, n, nil, false)
		return l.skip()
	}

	// A string, a number or a bool. The walk decodes it only when something
	// keeps it, so a file with many values makes no value for each.
	if !sign && fact == factNone && w.open[0].count >= maxValues {
		w.c.cut++
		return l.skip()
	}
	v, ok, err := l.scalar(maxValueTextBytes)
	if err != nil {
		return err
	}
	w.note(fact, n, v, false)
	if ok && w.store(depth, name, v) {
		return nil
	}
	// The values do not hold the member: it is above a limit, or it found no
	// room.
	w.c.cut++
	if sign && (!ok || v != false) && !w.store(depth, name, visionSign{}) {
		w.full = true
	}
	return nil
}

// list reads the list that is the value of the member name of the open
// object at depth. The values keep a list of strings, numbers and bools. A
// list that is above a limit of the values, or that finds no room in them,
// counts as cut. A list that holds a null, an object or a list is no value,
// and is left out without a count.
//
// With texts set, the list names the architectures of the model: the config
// takes its short strings, at most maxListLen of them.
func (w *configWalk) list(depth int, name []byte, sign, texts bool) error {
	l := w.l
	if err := l.enter('['); err != nil {
		return err
	}
	// room is how many elements the values can take. A list without
	// elements takes one place, so full values take no list at all.
	room := min(maxValueListLen, maxValues-w.open[0].count)
	w.elems = w.elems[:0]
	mixed, over := false, room == 0
	for n := 0; ; n++ {
		more, err := l.element()
		if err != nil {
			return err
		}
		if !more {
			break
		}
		first, err := l.peek()
		if err != nil {
			return err
		}
		mixed = mixed || first == '{' || first == '[' || first == 'n'
		over = over || n >= room
		// The walk decodes an element only when something keeps it, so a
		// long list makes no value for each element.
		keep := !mixed && !over
		// For the architectures, the walk counts every element. It decodes a
		// name to judge it only while the list can still be a draft, and at
		// most maxListLen names, so a long list costs no allocation per name.
		var judge, keepName bool
		if texts {
			w.c.archElems++
			if first != '"' || w.c.archElems > maxListLen {
				w.c.archOther = true
			}
			judge = first == '"' && !w.c.archOther
			keepName = first == '"' && len(w.c.architectures) < maxListLen
		}
		if !keep && !judge && !keepName {
			if err := l.skip(); err != nil {
				return err
			}
			continue
		}
		v, ok, err := l.scalar(maxValueTextBytes)
		if err != nil {
			return err
		}
		if !ok {
			// A string or a number that the values do not hold.
			if texts {
				w.c.archOther = true
			}
			if keep {
				over = true
			}
			continue
		}
		if keep {
			w.elems = append(w.elems, v)
		}
		if texts && (judge || keepName) {
			s, isText := v.(string)
			if judge && (!isText || !isDraftName(s)) {
				w.c.archOther = true
			}
			if keepName && isText {
				w.c.architectures = append(w.c.architectures, s)
			}
		}
	}

	stored := false
	switch {
	case mixed:
	case over:
		w.c.cut++
	default:
		// The values have room for the list: over would be set otherwise.
		list := make([]any, len(w.elems))
		copy(list, w.elems)
		stored = w.store(depth, name, list)
	}
	if sign && !stored && !w.store(depth, name, visionSign{}) {
		w.full = true
	}
	return nil
}

// fact returns what the member at w.path is to the reader.
func (w *configWalk) fact() (kind factKind, n int) {
	path := w.path
	switch string(path) {
	case "architectures":
		return factArchitectures, 0
	case "auto_map":
		return factAutoMap, 0
	case "model_type":
		return factModelType, 0
	case "dtype":
		return factDType, 0
	case "torch_dtype":
		return factTorchDType, 0
	case "text_config":
		return factTextConfig, 0
	}
	for n, object := range quantPaths() {
		if !hasPrefix(path, object) {
			continue
		}
		switch string(path[len(object):]) {
		case "":
			return factQuant, n
		case ".quant_method":
			return factQuantMethod, n
		case ".format":
			return factQuantFormat, n
		}
	}
	part, key := 0, path
	if hasPrefix(path, "text_config.") {
		part, key = 1, path[len("text_config."):]
	}
	for rank, name := range contextKeys() {
		if string(key) == name {
			return factLength, 3*part + rank
		}
	}
	return factNone, 0
}

// note records the member for the fact that it is. v is the value of the
// member when that is a small scalar, and nil otherwise. The last member of
// a key counts, so a value of another kind clears the fact.
func (w *configWalk) note(kind factKind, n int, v any, isObject bool) {
	text, _ := v.(string)
	switch kind {
	case factArchitectures:
		w.c.architectures = nil
		w.c.archElems, w.c.archOther = 0, false
	case factAutoMap:
		w.c.autoMap = autoMap{}
	case factModelType:
		w.c.modelType = text
	case factDType:
		w.dtype = text
	case factTorchDType:
		w.torchDType = text
	case factTextConfig:
		// What the text part said before no longer counts.
		w.text, w.quants[textQuantIndex] = lengths{}, quantConfig{}
	case factLength:
		part := &w.top
		if n >= len(part) {
			part = &w.text
		}
		part[n%len(part)] = lengthOf(v)
	case factQuant:
		w.quants[n] = quantConfig{found: isObject}
	case factQuantMethod:
		w.quants[n].method = text
	case factQuantFormat:
		w.quants[n].format = text
	}
}

// store keeps the value of the member name of the open object at depth. It
// reports false when the values have no room for it. The caller has dropped
// what the member held before.
func (w *configWalk) store(depth int, name []byte, v any) bool {
	room := places(v)
	if w.open[0].count+room > maxValues {
		return false
	}
	for d := 1; d <= depth; d++ {
		if w.open[d] != nil {
			continue
		}
		parent := w.open[d-1]
		if parent.children == nil {
			parent.children = make(map[string]*node)
		}
		w.open[d] = &node{}
		parent.children[string(w.path[w.span[d].from:w.span[d].to])] = w.open[d]
	}
	n := w.open[depth]
	if n.values == nil {
		n.values = make(map[string]any)
	}
	n.values[string(name)] = v
	for d := 0; d <= depth; d++ {
		w.open[d].count += room
	}
	if depth <= 1 && v != false && visionKey(name) {
		n.signs++
	}
	return true
}

// forget drops what the member name of the open object at depth held before:
// its value, and the values of the object that was its value.
func (w *configWalk) forget(depth int, name []byte) {
	n := w.open[depth]
	if n == nil {
		return
	}
	dropped := 0
	if v, ok := n.values[string(name)]; ok {
		delete(n.values, string(name))
		dropped += places(v)
		if depth <= 1 && v != false && visionKey(name) {
			n.signs--
		}
	}
	if child, ok := n.children[string(name)]; ok {
		delete(n.children, string(name))
		dropped += child.count
	}
	for d := 0; d <= depth; d++ {
		w.open[d].count -= dropped
	}
}

// visionKey reports whether a key of config.json names a vision part: one of
// its words is "vision" or "visual", as in vision_config, mm_vision_tower
// and visual, or the key is img_processor. Underscores separate the words.
func visionKey(key []byte) bool {
	if string(key) == "img_processor" {
		return true
	}
	for len(key) > 0 {
		word := key
		if n := bytes.IndexByte(key, '_'); n >= 0 {
			word, key = key[:n], key[n+1:]
		} else {
			key = nil
		}
		if string(word) == "vision" || string(word) == "visual" {
			return true
		}
	}
	return false
}

// lengthOf returns a scalar as a number of tokens. It returns 0 for a value
// that is not a whole number from 1 to maxLength.
func lengthOf(v any) int64 {
	var f float64
	switch n := v.(type) {
	case int64:
		f = float64(n)
	case uint64:
		f = float64(n)
	case float64:
		f = n
	default:
		return 0
	}
	if f < 1 || f > maxLength || f != math.Trunc(f) {
		return 0
	}
	return int64(f)
}

func hasPrefix(b []byte, s string) bool {
	return len(b) >= len(s) && string(b[:len(s)]) == s
}

func hasSuffix(b []byte, s string) bool {
	return len(b) >= len(s) && string(b[len(b)-len(s):]) == s
}

// members walks the members of the object that a JSON text is. read reads
// the value of the member with the given key. The key is valid until the
// next call of a method of the lexer.
func members(l *lexer, read func(key []byte) error) error {
	if err := l.enter('{'); err != nil {
		return err
	}
	for {
		key, more, err := l.member()
		if err != nil {
			return err
		}
		if !more {
			return l.end()
		}
		if err := read(key); err != nil {
			return err
		}
	}
}

// tokenizerConfig is what tokenizer_config.json says.
type tokenizerConfig struct {
	maxLength   int64
	autoMap     autoMap
	hasTemplate bool
}

// read walks tokenizer_config.json. The file can hold a table of thousands of
// added tokens, which the walk passes without storing.
func (t *tokenizerConfig) read(l *lexer) error {
	return members(l, func(key []byte) (err error) {
		switch string(key) {
		case "model_max_length":
			t.maxLength, err = readLength(l)
		case "auto_map":
			// An older tokenizer names its classes in a list.
			t.autoMap, err = readAutoMap(l, true)
		case "chat_template":
			t.hasTemplate, err = readTemplate(l)
		default:
			err = l.skip()
		}
		return err
	})
}

// read walks generation_config.json and takes the sampling defaults.
func (s *Sampling) read(l *lexer) error {
	return members(l, func(key []byte) (err error) {
		switch string(key) {
		case "temperature":
			s.Temperature, err = readFloat(l)
		case "top_p":
			s.TopP, err = readFloat(l)
		case "top_k":
			s.TopK, err = readInt(l)
		case "min_p":
			s.MinP, err = readFloat(l)
		case "repetition_penalty":
			s.RepetitionPenalty, err = readFloat(l)
		default:
			err = l.skip()
		}
		return err
	})
}

// processorConfig is what the config of a processor says: the file
// preprocessor_config.json, or one of its kind.
type processorConfig struct {
	autoMap autoMap
	// What the file says about its input. An image processor names its type,
	// or the mean and the deviation of its images. A feature extractor for
	// audio names its type or a sampling rate.
	imageType, imageMean, imageStd bool
	extractorType, samplingRate    bool
}

// read walks the config of a processor.
func (p *processorConfig) read(l *lexer) error {
	return members(l, func(key []byte) (err error) {
		switch string(key) {
		case "auto_map":
			p.autoMap, err = readAutoMap(l, false)
		case "image_processor_type":
			p.imageType, err = l.present()
		case "image_mean":
			p.imageMean, err = l.present()
		case "image_std":
			p.imageStd, err = l.present()
		case "feature_extractor_type":
			p.extractorType, err = l.present()
		case "sampling_rate":
			p.samplingRate, err = l.present()
		default:
			err = l.skip()
		}
		return err
	})
}

// image reports that the file is the config of an image processor.
func (p *processorConfig) image() bool { return p.imageType || p.imageMean || p.imageStd }

// audio reports that the file is the config of a feature extractor for audio
// and of nothing else.
func (p *processorConfig) audio() bool {
	return !p.image() && (p.extractorType || p.samplingRate)
}

// quantizeConfig is what quantize_config.json says.
type quantizeConfig struct {
	method string
}

// read walks quantize_config.json.
func (q *quantizeConfig) read(l *lexer) error {
	return members(l, func(key []byte) (err error) {
		if string(key) != "quant_method" {
			return l.skip()
		}
		q.method, _, err = l.name(maxTextBytes)
		return err
	})
}

// readLength reads one value as a number of tokens. It returns 0 for a value
// that is not a whole number from 1 to maxLength.
func readLength(l *lexer) (int64, error) {
	f, ok, err := l.number()
	if err != nil || !ok {
		return 0, err
	}
	return lengthOf(f), nil
}

// readFloat reads one value. It returns nil for a value that is not a number.
func readFloat(l *lexer) (*float64, error) {
	f, ok, err := l.number()
	if err != nil || !ok {
		return nil, err
	}
	return &f, nil
}

// readInt reads one value. It returns nil for a value that is not a whole
// number.
func readInt(l *lexer) (*int64, error) {
	f, ok, err := l.number()
	if err != nil || !ok {
		return nil, err
	}
	// A float64 holds every whole number up to 2^53.
	if f != math.Trunc(f) || math.Abs(f) > 1<<53 {
		return nil, nil
	}
	n := int64(f)
	return &n, nil
}

// autoMap is what one auto_map says: the classes that a loader asks for, and
// the code of the checkpoint that provides each.
type autoMap struct {
	// members is the number of members of the auto_map, also those that the
	// reader does not keep. A loader runs the code of a checkpoint when the
	// auto_map has a member, whatever this reader can keep of it.
	members int
	// entries holds the members that the reader keeps.
	entries map[string]string
}

// readAutoMap reads one value. For an object it returns the entries: the
// class that a loader asks for, and the class of the checkpoint that
// provides it. For another value it returns nothing.
//
// With legacy set, a list is the older form of a tokenizer: it names the
// classes of the tokenizer without the key AutoTokenizer.
func readAutoMap(l *lexer, legacy bool) (autoMap, error) {
	var out autoMap
	open, err := l.peek()
	if err != nil {
		return out, err
	}
	switch {
	case open == '[' && legacy:
		target, elements, err := readClasses(l)
		if err != nil || elements == 0 {
			return out, err
		}
		return autoMap{members: 1, entries: map[string]string{"AutoTokenizer": target}}, nil
	case open != '{':
		return out, l.skip()
	}
	if err := l.enter('{'); err != nil {
		return out, err
	}
	for {
		// The limit of a key counts the key. Its text in the file can be six
		// times as long.
		key, more, err := l.nextMember(6 * maxTextBytes)
		if err != nil {
			return autoMap{}, err
		}
		if !more {
			return out, nil
		}
		out.members++
		_, known := out.entries[string(key)]
		if key == nil || len(key) > maxTextBytes || (!known && len(out.entries) == maxAutoMapEntries) {
			if err := l.skip(); err != nil {
				return autoMap{}, err
			}
			continue
		}
		// The read of the value uses the buffer that holds the key.
		name := string(key)
		target, err := readTarget(l)
		if err != nil {
			return autoMap{}, err
		}
		if out.entries == nil {
			out.entries = make(map[string]string)
		}
		out.entries[name] = target
	}
}

// readTarget reads the value of one auto_map entry: a class, or a list of
// classes and nulls, as a tokenizer has it for its slow and its fast form.
// It returns Unreadable for any other value.
func readTarget(l *lexer) (string, error) {
	open, err := l.peek()
	if err != nil {
		return "", err
	}
	if open == '[' {
		target, _, err := readClasses(l)
		return target, err
	}
	class, ok, err := l.name(maxTextBytes)
	if err != nil {
		return "", err
	}
	if !ok || class == "" {
		return Unreadable, nil
	}
	return class, nil
}

// readClasses reads a list of classes and nulls. It returns the classes,
// joined with ", ", and the number of elements of the list. The result is
// Unreadable when the list names no class, when it names more than
// maxTargets, and when an element is not a class or a null.
func readClasses(l *lexer) (target string, elements int, err error) {
	if err := l.enter('['); err != nil {
		return "", 0, err
	}
	var classes []string
	readable := true
	for {
		more, err := l.element()
		if err != nil {
			return "", 0, err
		}
		if !more {
			break
		}
		elements++
		first, err := l.peek()
		if err != nil {
			return "", 0, err
		}
		if first == 'n' || !readable || len(classes) == maxTargets {
			readable = readable && first == 'n'
			if err := l.skip(); err != nil {
				return "", 0, err
			}
			continue
		}
		class, ok, err := l.name(maxTextBytes)
		if err != nil {
			return "", 0, err
		}
		if readable = ok && class != ""; readable {
			classes = append(classes, class)
		}
	}
	if !readable || len(classes) == 0 {
		return Unreadable, elements, nil
	}
	return strings.Join(classes, ", "), elements, nil
}

// readTemplate reads the value of chat_template. It reports a template: a
// string that is not empty, or a list of named templates.
func readTemplate(l *lexer) (bool, error) {
	open, err := l.peek()
	if err != nil {
		return false, err
	}
	switch open {
	case '"':
		// One byte is enough to tell an empty string from a template.
		text, ok, err := l.short(1)
		return err == nil && (!ok || len(text) > 0), err
	case '[', '{':
		return true, l.skip()
	}
	return false, l.skip()
}
