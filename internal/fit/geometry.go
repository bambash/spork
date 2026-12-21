package fit

import (
	"encoding/json"
	"math"
	"strconv"
)

// maxGeometryValue bounds each geometry field. A larger value is read as
// unknown, so no later product can overflow.
const maxGeometryValue = 1 << 40

// GeometryFromGGUF reads the cache shape from the metadata of a GGUF file. The
// keys are prefixed with the architecture name, as in "llama.block_count". A
// value that is missing, not a whole number, or a list leaves its field 0. When
// the key length or the value length is missing, the head size is the
// embedding length divided by the head count, as GGUF defines it.
func GeometryFromGGUF(arch string, kv map[string]any) Geometry {
	key := func(name string) string {
		return arch + "." + name
	}
	get := func(name string) int64 {
		return wholeNumber(kv[key(name)])
	}
	g := Geometry{
		Layers:   get("block_count"),
		KVHeads:  get("attention.head_count_kv"),
		KeyDim:   get("attention.key_length"),
		ValueDim: get("attention.value_length"),
	}
	heads := get("attention.head_count")
	embed := get("embedding_length")
	headSize := headSizeOf(embed, heads)
	if g.KeyDim == 0 {
		g.KeyDim = headSize
	}
	if g.ValueDim == 0 {
		g.ValueDim = headSize
	}
	g.KVLayers = kvLayers(g.Layers, get("full_attention_interval"))
	g.LatentDim = latentDim(get("attention.kv_lora_rank"), get("rope.dimension_count"))
	return g
}

// GeometryFromConfig reads the cache shape from the names of a checkpoint's
// config.json. It follows the rules of GeometryFromGGUF.
func GeometryFromConfig(cfg map[string]any) Geometry {
	get := func(name string) int64 {
		return wholeNumber(cfg[name])
	}
	g := Geometry{
		Layers:  get("num_hidden_layers"),
		KVHeads: get("num_key_value_heads"),
	}
	headSize := get("head_dim")
	if headSize == 0 {
		headSize = headSizeOf(get("hidden_size"), get("num_attention_heads"))
	}
	g.KeyDim = headSize
	g.ValueDim = headSize
	g.KVLayers = kvLayers(g.Layers, get("full_attention_interval"))
	g.LatentDim = latentDim(get("kv_lora_rank"), get("qk_rope_head_dim"))
	return g
}

// headSizeOf returns the embedding length divided by the head count, when the
// division is exact. Otherwise it returns 0.
func headSizeOf(embed, heads int64) int64 {
	if embed <= 0 || heads <= 0 || embed%heads != 0 {
		return 0
	}
	return embed / heads
}

// kvLayers returns the layers that keep a cache. A hybrid model keeps a full
// attention layer once per interval. A layer count that the interval does not
// divide gives 0, so the cache is unknown and no guess is made.
func kvLayers(layers, interval int64) int64 {
	if interval <= 0 {
		return layers
	}
	if layers%interval != 0 {
		return 0
	}
	return layers / interval
}

// latentDim returns the size of an MLA latent vector: the rank plus the rope
// size. It is 0 unless both are known.
func latentDim(rank, rope int64) int64 {
	if rank <= 0 || rope <= 0 {
		return 0
	}
	return rank + rope
}

// wholeNumber returns a number that is a whole, positive value within the
// geometry bound. Any other value gives 0: a missing key, a fraction, a string,
// a list and a boolean.
func wholeNumber(v any) int64 {
	var n int64
	switch x := v.(type) {
	case int:
		n = int64(x)
	case int8:
		n = int64(x)
	case int16:
		n = int64(x)
	case int32:
		n = int64(x)
	case int64:
		n = x
	case uint:
		if uint64(x) > maxGeometryValue {
			return 0
		}
		n = int64(x)
	case uint8:
		n = int64(x)
	case uint16:
		n = int64(x)
	case uint32:
		n = int64(x)
	case uint64:
		if x > maxGeometryValue {
			return 0
		}
		n = int64(x)
	case json.Number:
		// Only a whole number is read. A fraction or an exponent is 0.
		v, err := strconv.ParseInt(string(x), 10, 64)
		if err != nil {
			return 0
		}
		n = v
	case float64:
		if !(x >= 1 && x <= maxGeometryValue) || x != math.Trunc(x) {
			return 0
		}
		n = int64(x)
	case float32:
		if !(x >= 1 && x <= maxGeometryValue) || float64(x) != math.Trunc(float64(x)) {
			return 0
		}
		n = int64(x)
	default:
		return 0
	}
	if n <= 0 || n > maxGeometryValue {
		return 0
	}
	return n
}
