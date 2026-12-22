# D47: The model list states the context

Date: 2026-12-19

## Decision

The model list of the gateway states the context that a request gets (the loaded instance, else the saved context setting, else the model files) under `context_length` and `context_window`, the longest reply under `max_output_tokens` and `max_completion_tokens`, the input modalities under `architecture`, and the owner's reasoning facts. The owner sets the longest reply, images, reasoning and the reasoning levels of each model in Spork; the facts change no start.

## Why

A harness sizes its prompts and its replies from the model list, so the list must state what the engine holds, not what the model file says. A proxy in front of Spork passes on only what the list states in the keys that it knows, and one known proxy reads `context_window` and nothing else. The longest reply by default leaves three quarters of the context for the prompt, so an engine does not refuse a request for the sum of the two.
