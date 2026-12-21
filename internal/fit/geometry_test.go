package fit

import (
	"testing"
)

func TestGeometryFromGGUF(t *testing.T) {
	tests := []struct {
		name string
		arch string
		kv   map[string]any
		want Geometry
	}{
		{
			name: "standard, with the key lengths",
			arch: "example",
			kv: map[string]any{
				"example.block_count":             10,
				"example.attention.head_count_kv": 2,
				"example.attention.head_count":    8,
				"example.embedding_length":        2048,
				"example.attention.key_length":    256,
				"example.attention.value_length":  256,
			},
			want: Geometry{Layers: 10, KVLayers: 10, KVHeads: 2, KeyDim: 256, ValueDim: 256},
		},
		{
			name: "head size from the embedding when the key lengths are missing",
			arch: "example",
			kv: map[string]any{
				"example.block_count":             10,
				"example.attention.head_count_kv": 2,
				"example.attention.head_count":    8,
				"example.embedding_length":        2048,
			},
			want: Geometry{Layers: 10, KVLayers: 10, KVHeads: 2, KeyDim: 256, ValueDim: 256},
		},
		{
			name: "mla rank plus rope",
			arch: "example",
			kv: map[string]any{
				"example.block_count":             61,
				"example.attention.kv_lora_rank":  512,
				"example.rope.dimension_count":    64,
				"example.attention.head_count_kv": 1,
				"example.attention.key_length":    192,
				"example.attention.value_length":  128,
			},
			want: Geometry{Layers: 61, KVLayers: 61, KVHeads: 1, KeyDim: 192, ValueDim: 128, LatentDim: 576},
		},
		{
			name: "hybrid model keeps one layer in four",
			arch: "example",
			kv: map[string]any{
				"example.block_count":             48,
				"example.full_attention_interval": 4,
				"example.attention.head_count_kv": 2,
				"example.attention.key_length":    256,
				"example.attention.value_length":  256,
			},
			want: Geometry{Layers: 48, KVLayers: 12, KVHeads: 2, KeyDim: 256, ValueDim: 256},
		},
		{
			name: "interval that the layers do not divide leaves the cache unknown",
			arch: "example",
			kv: map[string]any{
				"example.block_count":             47,
				"example.full_attention_interval": 4,
				"example.attention.head_count_kv": 2,
				"example.attention.key_length":    256,
				"example.attention.value_length":  256,
			},
			want: Geometry{Layers: 47, KVLayers: 0, KVHeads: 2, KeyDim: 256, ValueDim: 256},
		},
		{
			name: "a list of heads per layer leaves the field 0",
			arch: "example",
			kv: map[string]any{
				"example.block_count":             10,
				"example.attention.head_count_kv": []any{2, 2, 2},
				"example.attention.key_length":    256,
				"example.attention.value_length":  256,
			},
			want: Geometry{Layers: 10, KVLayers: 10, KVHeads: 0, KeyDim: 256, ValueDim: 256},
		},
		{
			name: "values that are not whole numbers leave their fields 0",
			arch: "example",
			kv: map[string]any{
				"example.block_count":             10.5,
				"example.attention.head_count_kv": "2",
				"example.attention.key_length":    true,
				"example.attention.value_length":  -256,
			},
			want: Geometry{},
		},
		{
			name: "a whole float is a whole number",
			arch: "example",
			kv: map[string]any{
				"example.block_count":             10.0,
				"example.attention.head_count_kv": uint32(2),
				"example.attention.key_length":    int64(256),
				"example.attention.value_length":  uint16(256),
			},
			want: Geometry{Layers: 10, KVLayers: 10, KVHeads: 2, KeyDim: 256, ValueDim: 256},
		},
		{
			name: "a value above the bound leaves the field 0",
			arch: "example",
			kv: map[string]any{
				"example.block_count":             int64(1) << 41,
				"example.attention.head_count_kv": 2,
			},
			want: Geometry{KVHeads: 2},
		},
		{
			name: "no keys",
			arch: "example",
			kv:   map[string]any{},
			want: Geometry{},
		},
		{
			name: "keys of another architecture do not count",
			arch: "example",
			kv: map[string]any{
				"other.block_count":             10,
				"other.attention.head_count_kv": 2,
			},
			want: Geometry{},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := GeometryFromGGUF(tc.arch, tc.kv); got != tc.want {
				t.Errorf("GeometryFromGGUF = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestGeometryFromConfig(t *testing.T) {
	tests := []struct {
		name string
		cfg  map[string]any
		want Geometry
	}{
		{
			name: "standard, with head_dim",
			cfg: map[string]any{
				"num_hidden_layers":   10,
				"num_key_value_heads": 2,
				"head_dim":            256,
			},
			want: Geometry{Layers: 10, KVLayers: 10, KVHeads: 2, KeyDim: 256, ValueDim: 256},
		},
		{
			name: "head size from the hidden size when head_dim is null",
			cfg: map[string]any{
				"num_hidden_layers":   10,
				"num_key_value_heads": 2,
				"num_attention_heads": 8,
				"hidden_size":         2048,
				"head_dim":            nil,
			},
			want: Geometry{Layers: 10, KVLayers: 10, KVHeads: 2, KeyDim: 256, ValueDim: 256},
		},
		{
			name: "mla from the lora rank and the rope size",
			cfg: map[string]any{
				"num_hidden_layers":   61,
				"num_key_value_heads": 128,
				"kv_lora_rank":        512,
				"qk_rope_head_dim":    64,
				"head_dim":            128,
			},
			want: Geometry{Layers: 61, KVLayers: 61, KVHeads: 128, KeyDim: 128, ValueDim: 128, LatentDim: 576},
		},
		{
			name: "hybrid from the full attention interval",
			cfg: map[string]any{
				"num_hidden_layers":       48,
				"num_key_value_heads":     2,
				"head_dim":                256,
				"full_attention_interval": 4,
			},
			want: Geometry{Layers: 48, KVLayers: 12, KVHeads: 2, KeyDim: 256, ValueDim: 256},
		},
		{
			name: "a list of heads leaves the field 0",
			cfg: map[string]any{
				"num_hidden_layers":   10,
				"num_key_value_heads": []any{2},
				"head_dim":            256,
			},
			want: Geometry{Layers: 10, KVLayers: 10, KeyDim: 256, ValueDim: 256},
		},
		{
			name: "rope without a lora rank is not mla",
			cfg: map[string]any{
				"num_hidden_layers": 10,
				"qk_rope_head_dim":  64,
				"head_dim":          256,
			},
			want: Geometry{Layers: 10, KVLayers: 10, KeyDim: 256, ValueDim: 256},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := GeometryFromConfig(tc.cfg); got != tc.want {
				t.Errorf("GeometryFromConfig = %+v, want %+v", got, tc.want)
			}
		})
	}
}
