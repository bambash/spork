// Package fit says whether a model fits on a machine, and which limit binds.
//
// The package is pure. It reads no file, no network, no clock and no
// environment, and it starts no process. Every value comes in an Input or in
// Coefficients, so a test passes fakes and gets the same answer every time.
//
// Sizes are bytes. Sums use int64 and saturate at math.MaxInt64, and a
// saturated sum is over every limit it reaches. Comparisons of ratios use
// 128-bit products, so no rounding enters a verdict.
package fit
