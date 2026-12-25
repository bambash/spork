// Package fit says whether a model fits on a machine, and which limit binds.
//
// The package is pure. It reads no file, no network, no clock and no
// environment, and it starts no process. Every value comes in an Input or in
// Coefficients, so a test passes fakes and gets the same answer every time.
//
// Sizes are bytes. Sums use int64 and saturate at math.MaxInt64, and a
// saturated sum is over every limit it reaches. Comparisons of ratios use
// 128-bit products, so no rounding enters a verdict.
//
// The package trusts its coefficients. A caller passes a table that Validate
// accepted, and the package does not check the table again.
//
// # Rules that are not pure arithmetic
//
// A sum alone cannot show some failures that the field notes record. These
// rules make a label stricter than the arithmetic does:
//
//   - Page file below the share. When the commit limit less the Windows RAM
//     is below the GPU share, the commit limit is at least tight, with
//     page_file_below_share. FN-07 records loads that fail with free GPU
//     memory in that case. A commit limit below the RAM counts as a page file
//     of 0.
//   - Page-lock band. Outside 29 to 48 GiB of Windows RAM, the locked-RAM limit
//     with a term is at least tight, with split_untested. The rule is measured
//     only inside the band.
//   - cpu-moe without a cache. The expert weights stay in RAM and their share
//     is not known, so the weights are unknown, with expert_share_unknown.
//   - Expert cache of llama.cpp with kv-offload on. FN-51 records no context
//     for its reserve. The engine's default context is assumed, so a cache inside
//     the reserve is at least tight when the launch context is above the default.
//     A cache above the reserve adds its excess to the GPU sum, and the limit is
//     at least tight with kv_cache_too_small, and over when the sum passes the
//     share. So pass needs a cache that is known, fits the reserve, and a launch
//     context at or below the default. FN-51 also needs LLAMA_MOE_CACHE_DEVICE=0,
//     which the fit model cannot see.
//   - Expert cache of llama.cpp with kv-offload off. The cache is a RAM term in
//     the Windows RAM sum and in the commit sum.
//   - A partial split of the layers. The even split of the weights across the
//     layers is a rule of the fit model, so the GPU and RAM weights of a partial
//     split are estimates. A negative layer count makes the weights unknown.
//   - An invalid vLLM utilization. A value above 1, at or below 0, or NaN makes
//     the GPU capacity unknown. It does not fall back to the engine default.
//   - Settings that hold memory the model does not count. A launch setting
//     that holds memory the fit model does not count makes the label at most
//     tight, with setting_not_modeled. The sums and the binding limit do not
//     change, and will_not_fit stays.
//   - Pack larger than the memory. On a GPU with memory of its own, a Basalt pack
//     larger than the GPU memory and the available RAM together gets
//     weights_exceed_memory. The rule changes no sum and no label (D1517-3).
//
// Rules that make a label less strict than the arithmetic does:
//
//   - Measured uncapped tier. A Basalt pack with no cap has a RAM tier of the
//     most RAM that a recorded load locked, in one case only: at the 80 GB split,
//     one pack of 61.9 GB loaded with no cap, and the rule extends it to smaller
//     packs with the same conditions (FN-46). The tier is a soft term, so it can
//     make a label tight but never will not fit. Outside that case the tier is
//     unknown, so the label is at most tight.
//   - Pool at the start. On Windows with a GPU that shares its memory, a Basalt
//     cache that grows with the conversations counts as the pool that a load
//     takes, at most 3 GiB (FN-47, D1294). The whole cache stays in the search
//     for the context that fits (SoftCacheContext).
//   - Measured cache. In that search only, a Basalt cache counts the smallest
//     measured size of the catalog for a conversation that is at least as long.
//     Other conversations keep the estimate from the cache shape (D1749).
//   - Loaded size. On Windows with a GPU that shares its memory, a Basalt pack
//     whose catalog entry gives a smaller loaded size places that size, not the
//     file size (D1294-2). The file size counts on every other machine.
//   - Soft terms. A soft term cannot prove a failure by itself. A limit whose
//     sum passes its capacity, while the sum of its other known terms does not,
//     is tight and not over. Only Basalt has soft terms: the cache when the pool
//     grows with the conversations (FN-47), and the weights then take the GPU
//     before it; every term of the Windows RAM limit (FN-09); and the commit
//     charge of the reading (FN-21, FN-46). The commit sum of the fit model, with
//     the charge of an idle machine, can pass the limit for a load that worked.
//     That sum is the model's, not a measured one (FN-46). The locked-RAM limit
//     has no soft term, and a refusing term still makes its limit over.
//
// # Larger GPU share
//
// A larger GPU share can give a worse label. The commit charge grows with the
// GPU allocations, and the page-file rule applies when the page file falls
// below the share, so a larger share can make the commit limit tight.
//
// # Linux
//
// A machine with System set to SystemLinux follows Linux rules. The GPU memory,
// the Windows RAM, and the disk limits apply as they are. The locked-RAM limit
// is unknown when a term is locked, and left out otherwise, because the driver
// limit is measured only on Windows. The commit limit is left out when the
// system does not enforce it, which is a nil commit limit. When it applies, its
// sum has no GPU terms and an unknown term, so it can never pass. The page-file
// rule never runs. Without coefficients, the verdict on Linux lists no
// locked-RAM limit, because Spork cannot tell whether a load locks RAM.
package fit
