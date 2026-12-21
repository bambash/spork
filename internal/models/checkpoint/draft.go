package checkpoint

import "slices"

// draftArchitectures are the names in "architectures" of config.json that
// mark a speculative decoding draft: a head that vLLM builds for a draft
// model and that cannot serve alone. The list is the keys of the table
// _SPECULATIVE_DECODING_MODELS in vllm/model_executor/models/registry.py of
// vLLM, read on 2026-12-21. A name that is not in this list is a model, so a
// new draft class shows as a model until the list gains it.
var draftArchitectures = []string{
	"ExtractHiddenStatesModel", "MiMoMTPModel", "MiMoV2MTPModel", "MiMoV2OmniMTPModel",
	"EagleCohereForCausalLM", "EagleLlamaForCausalLM", "EagleLlama4ForCausalLM",
	"EagleMiniCPMForCausalLM", "DFlashDraftModel", "LiLiCorrDraftModel", "DFlash2DraftModel",
	"DFlash2BeamDraftModel", "DFlash2RicursiveDraftModel", "DSpineDraftModel",
	"MuseGlimmerAssistantModel", "DFlashMuseGlimmerAssistantModel", "DSparkDraftModel",
	"DSparkV41DraftModel", "DSparkMiniMaxDraftModel", "Qwen3DSparkModel", "CohereDSparkModel",
	"Qwen3OmniDSparkModel", "Qwen3XPressModel", "DFlashQwen3XPressModel", "K3DSparkModel",
	"Inkling2DSparkModel", "MuseSparkDSparkModel", "MistralLarge4DSparkModel",
	"DFlashLagunaForCausalLM", "Gemma4DSparkModel", "Eagle3LlamaForCausalLM",
	"Eagle3MiniMaxM2ForCausalLM", "LlamaForCausalLMEagle3", "Eagle3Qwen2_5vlForCausalLM",
	"Eagle3Qwen3vlForCausalLM", "Eagle3Qwen3ForCausalLM", "EagleMistralForCausalLM",
	"EagleMistralLarge3ForCausalLM", "Eagle3DeepseekV2ForCausalLM", "Eagle3DeepseekV3ForCausalLM",
	"EagleDeepSeekMTPModel", "DeepSeekMTPModel", "DeepseekV32MTPModel", "Dots3NoteMTPModel",
	"DeepSeekV4MTPModel", "BailingMoeV3MTPModel", "MiniMaxM3MTP", "BailingMoeV25MTPModel",
	"InklingMTPModel", "Gemma4MTPModel", "ErnieMTPModel", "ExaoneMoeMTP", "Exaone4_5_MTP",
	"NemotronHMTPModel", "Nemotron3_5TranscribeMTPModel", "NemotronShortcutMTPModel",
	"LongCatFlashMTPModel", "Glm4MoeMTPModel", "Glm4MoeLiteMTPModel", "GlmOcrMTPModel",
	"Glm5NextMTPModel", "OpenPanguMTPModel", "ParseAuxMTPModel", "Qwen3NextMTP", "Step5MTP",
	"Qwen4ExpMTP", "Step3p5MTP", "Qwen3_5MTP", "Qwen3_5MoeMTP", "InternS2MobiusMTP",
	"HYV3MTPModel", "HYV4MTPModel", "HYV4DFlyModel", "KimiK3MTPModel",
}

// IsDraft reports whether names is the "architectures" of a draft: the list
// is not empty and every name is in draftArchitectures. The match is exact
// and case-sensitive. One name that is not a draft makes the whole list a
// model.
func IsDraft(names []string) bool {
	if len(names) == 0 {
		return false
	}
	for _, name := range names {
		if !isDraftName(name) {
			return false
		}
	}
	return true
}

// isDraftName reports whether name is one of draftArchitectures.
func isDraftName(name string) bool {
	return name != "" && slices.Contains(draftArchitectures, name)
}
