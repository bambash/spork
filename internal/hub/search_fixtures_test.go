package hub

import "strings"

// withHashes puts SHA-256 values into a fixture: @A@ becomes 64 times "A",
// @b@ 64 times "b", and so on, so a fixture stays readable.
func withHashes(s string) string {
	for _, c := range "ABCDEFabcdef" {
		s = strings.ReplaceAll(s, "@"+string(c)+"@", strings.Repeat(string(c), 64))
	}
	return s
}

// searchAnswer is an answer of the search: five entries, one of them with
// a path for an ID, which the client drops.
const searchAnswer = `[
{"_id":"65a0","id":"mapleworks/heron-7b-gguf","likes":67,"downloads":12345,"tags":["gguf","text-generation","en"],"pipeline_tag":"text-generation","library_name":"gguf","createdAt":"2026-01-02T03:04:05.000Z","modelId":"mapleworks/heron-7b-gguf"},
{"_id":"65a1","id":"mapleworks/heron-7b","likes":120,"downloads":54321,"tags":["safetensors","text-generation"],"pipeline_tag":"text-generation"},
{"_id":"65a2","id":"mapleworks/heron-7b-basalt","likes":3,"downloads":210,"tags":["basalt"],"pipeline_tag":"image-text-to-text"},
{"_id":"65a3","id":"../escape","likes":1,"downloads":1,"tags":[]},
{"_id":"65a4","id":"mapleworks/odd-task","likes":0,"downloads":0,"tags":[],"pipeline_tag":"Not A Task"}
]`

// ggufRepoAnswer is a repo of GGUF files: a single file, a split set, two
// projectors and a file path that the client refuses.
var ggufRepoAnswer = withHashes(`{"id":"mapleworks/heron-7b-gguf","sha":"0123456789abcdef0123456789abcdef01234567","pipeline_tag":"text-generation","downloads":12345,"likes":67,"gated":false,"tags":["gguf"],"cardData":{"license":"apache-2.0"},"siblings":[
{"rfilename":".gitattributes","size":1570},
{"rfilename":"README.md","size":4210},
{"rfilename":"heron-7b-Q4_K_M.gguf","size":4402341478,"lfs":{"sha256":"@A@","size":4402341478,"pointerSize":135}},
{"rfilename":"heron-7b-UD-Q2_K_XL.gguf","size":2684354560,"lfs":{"sha256":"@b@","size":2684354560,"pointerSize":135}},
{"rfilename":"Q8_0/heron-7b-Q8_0-00001-of-00002.gguf","size":3758096384,"lfs":{"sha256":"@c@","size":3758096384,"pointerSize":135}},
{"rfilename":"Q8_0/heron-7b-Q8_0-00002-of-00002.gguf","size":3758096384,"lfs":{"sha256":"@d@","size":3758096384,"pointerSize":135}},
{"rfilename":"mmproj-F16.gguf","size":629145600,"lfs":{"sha256":"@e@","size":629145600,"pointerSize":135}},
{"rfilename":"mmproj-F32.gguf","size":1258291200,"lfs":{"sha256":"@f@","size":1258291200,"pointerSize":135}},
{"rfilename":"../evil.gguf","size":10}
]}`)

// gatedRepoAnswer is a repo that the Hub gives only to an account with
// access: a checkpoint, with a licence that is a list.
var gatedRepoAnswer = withHashes(`{"id":"mapleworks/heron-7b-gated","sha":"0123456789abcdef0123456789abcdef01234567","pipeline_tag":"text-generation","downloads":12345,"likes":67,"gated":"manual","tags":["safetensors"],"cardData":{"license":["other","heron-community"]},"siblings":[
{"rfilename":"config.json","size":700},
{"rfilename":"model.safetensors","size":14495514624,"lfs":{"sha256":"@a@","size":14495514624,"pointerSize":135}}
]}`)

// packRepoAnswer is a repo of Basalt packs: one whole pack, and one pack in
// two parts.
var packRepoAnswer = withHashes(`{"id":"mapleworks/heron-7b-basalt","sha":"0123456789abcdef0123456789abcdef01234567","pipeline_tag":"text-generation","downloads":210,"likes":3,"gated":false,"tags":["basalt"],"siblings":[
{"rfilename":"heron-7b-NVFP4.basalt","size":5368709120,"lfs":{"sha256":"@a@","size":5368709120,"pointerSize":135}},
{"rfilename":"heron-70b-NVFP4-01.basalt","size":21474836480,"lfs":{"sha256":"@b@","size":21474836480,"pointerSize":135}},
{"rfilename":"heron-70b-NVFP4-02.basalt","size":10737418240,"lfs":{"sha256":"@c@","size":10737418240,"pointerSize":135}},
{"rfilename":"README.md","size":900}
]}`)

// checkpointRepoAnswer is a safetensors checkpoint with the files of other
// frameworks and of a subfolder, which the checkpoint leaves out.
var checkpointRepoAnswer = withHashes(`{"id":"mapleworks/heron-7b","sha":"0123456789abcdef0123456789abcdef01234567","pipeline_tag":"text-generation","downloads":54321,"likes":120,"gated":false,"tags":["safetensors"],"cardData":{"license":"apache-2.0"},"siblings":[
{"rfilename":"config.json","size":700},
{"rfilename":"generation_config.json","size":120},
{"rfilename":"model-00001-of-00002.safetensors","size":4294967296,"lfs":{"sha256":"@a@","size":4294967296,"pointerSize":135}},
{"rfilename":"model-00002-of-00002.safetensors","size":2147483648,"lfs":{"sha256":"@b@","size":2147483648,"pointerSize":135}},
{"rfilename":"model.safetensors.index.json","size":24000},
{"rfilename":"tokenizer.json","size":9000000},
{"rfilename":"pytorch_model.bin","size":6442450944},
{"rfilename":".gitattributes","size":1500},
{"rfilename":"original/consolidated.safetensors","size":6442450944}
]}`)
