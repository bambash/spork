# D85: Soft terms of the fit model

Date: 2026-12-21

## Decision

Adds to D75. A term of the fit model can be soft: it cannot prove a failure by itself. A limit whose sum passes its capacity, while the sum of its other known terms does not, is tight and not over. For Basalt, three kinds of term are soft: the cache when `kv-pool` is unset or `on`, every term of the Windows RAM limit, and the commit charge of the reading. With a soft cache the weights take the GPU before it. The locked-RAM limit has no soft term, and a refusing term still makes its limit over. llama.cpp and vLLM have no soft term.

## Why

A Basalt pack loaded three times while its label read will not fit. Its pool grows with the conversations, so the load held far less than the 126 GiB estimate of its full-context cache (FN-47). An engine at its RAM floor runs slower and does not fail (FN-09). The reading kept before that load held a commit charge that the load could not have added to without passing the commit limit (FN-21). A label of will not fit must rest on terms that the load cannot undercut. The other engines keep their rules until a measurement covers them.
