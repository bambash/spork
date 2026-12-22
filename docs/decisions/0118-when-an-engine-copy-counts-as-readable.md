# D118: When an engine copy counts as readable

Date: 2026-12-22

## Decision

Changes D101. A copy counts as readable only when one program file holds every anchor, each as a text of its own. A name in any file still counts as known. The anchors of llama.cpp do not occur in the tokenizer or chat-template sources of b13595 that were read.

## Why

Anchors that are spread over files, or that are the ends of other texts, do not prove that the table is there. If a release moved the table, every real name would read as absent.
