package units

import (
	"encoding/json"
	"math"
	"math/big"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// sizeCase is one case of testdata/sizes.json. The test of the workbench
// formatter, web/src/ui/format.test.ts, reads the same file. Neither test
// holds a case of its own, so the two formatters cannot drift apart unseen.
type sizeCase struct {
	// Bytes is the count.
	Bytes int64 `json:"bytes"`
	// Amount and Unit are the two parts of the size. Both are null for a
	// count that gives no text.
	Amount *string `json:"amount"`
	Unit   *string `json:"unit"`
	// GoOnly marks a count above 2^53. JavaScript does not hold every whole
	// number above 2^53, so the test of the workbench leaves the case out.
	GoOnly bool `json:"go_only"`
	// Note says why the case is in the file.
	Note string `json:"note"`
}

func readCases(t testing.TB) []sizeCase {
	t.Helper()
	file, err := os.Open(filepath.Join("testdata", "sizes.json"))
	if err != nil {
		t.Fatalf("open the cases: %v", err)
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	// A field with a misspelled name fails the test. Without this the
	// decoder drops it without a word.
	decoder.DisallowUnknownFields()
	var cases []sizeCase
	if err := decoder.Decode(&cases); err != nil {
		t.Fatalf("read the cases: %v", err)
	}
	return cases
}

func TestBytesWritesTheSharedCases(t *testing.T) {
	cases := readCases(t)
	var none, goOnly int
	for _, c := range cases {
		if c.Amount == nil {
			none++
		}
		if c.GoOnly {
			goOnly++
		}
		t.Run(strconv.FormatInt(c.Bytes, 10), func(t *testing.T) {
			// The mark is for a count that JavaScript cannot hold, and for
			// nothing else. It must not hide a count that the two formatters
			// write differently.
			if c.GoOnly != (c.Bytes > 1<<53) {
				t.Errorf("go_only is %v: the mark belongs to every count above 2^53 and to no other", c.GoOnly)
			}
			if c.Note == "" {
				t.Error("the case has no note")
			}
			if (c.Amount == nil) != (c.Unit == nil) {
				t.Fatal("the case has an amount without a unit, or a unit without an amount")
			}
			got, ok := Bytes(c.Bytes)
			if c.Amount == nil {
				if ok || got != (Size{}) {
					t.Errorf("Bytes(%d) = %q, %v, want no size: %s", c.Bytes, got, ok, c.Note)
				}
				return
			}
			want := Size{Amount: *c.Amount, Unit: *c.Unit}
			if !ok || got != want {
				t.Errorf("Bytes(%d) = %q, %v, want %q: %s", c.Bytes, got, ok, want, c.Note)
			}
		})
	}
	// The file keeps a case of each kind, so that both tests keep reading one.
	if len(cases) < 40 || none == 0 || goOnly == 0 {
		t.Errorf("the file holds %d cases, %d with no text and %d for Go only", len(cases), none, goOnly)
	}
}

func TestSizeString(t *testing.T) {
	tests := []struct {
		name string
		size Size
		want string
	}{
		{"a plain space, not the no-break space of the workbench", Size{Amount: "19.6", Unit: "GB"}, "19.6\u0020GB"},
		{"less than the smallest amount", Size{Amount: "<1", Unit: "MB"}, "<1 MB"},
		{"no size gives no text", Size{}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.size.String(); got != tt.want {
				t.Errorf("String() = %q, want %q", got, tt.want)
			}
		})
	}
}

// amountForm is the form of an amount: a whole number with a comma between
// thousands, and one decimal that is not zero, or none.
var amountForm = regexp.MustCompile(`^(0|[1-9][0-9]{0,2}(,[0-9]{3})*)(\.[1-9])?$`)

// checkCount tests what holds for every count. A negative count gives no
// size. Any other count gives the nearest amount that its unit can show,
// with a half rounded up, in MB below 1,023.5 MB and in GB from there.
func checkCount(t *testing.T, n int64) {
	t.Helper()
	size, ok := Bytes(n)
	if n < 0 {
		if ok || size != (Size{}) || size.String() != "" {
			t.Errorf("Bytes(%d) = %q, %v, want no size", n, size, ok)
		}
		return
	}
	// unit is the unit in bytes. steps is the number of steps of the last
	// digit in one unit: an amount in GB has one decimal.
	name, unit, steps := "GB", int64(gb), int64(10)
	if n < gb-mb/2 {
		name, unit, steps = "MB", mb, 1
	}
	if !ok || size.Unit != name {
		t.Errorf("Bytes(%d) = %q, %v, want a size in %s", n, size, ok, name)
		return
	}
	if size.Amount == "<1" {
		if name != "MB" || n == 0 || n >= mb/2 {
			t.Errorf("Bytes(%d) = %q, and the count does not round to zero from above", n, size)
		}
		return
	}
	if !amountForm.MatchString(size.Amount) || (name == "MB" && strings.Contains(size.Amount, ".")) {
		t.Errorf("Bytes(%d) = %q, which is not the form of an amount in %s", n, size, name)
		return
	}

	// Read the amount back as a number of steps.
	digits := strings.ReplaceAll(size.Amount, ",", "")
	if name == "GB" {
		whole, tenth, found := strings.Cut(digits, ".")
		if !found {
			tenth = "0"
		}
		digits = whole + tenth
	}
	amount, _ := new(big.Int).SetString(digits, 10)
	if amount.Sign() == 0 && n != 0 {
		t.Errorf("Bytes(%d) = %q: a count above zero never shows as zero", n, size)
	}
	// off is the distance from the amount up to the count. It is counted in
	// parts of which one step holds unit, so that it is a whole number. The
	// nearest amount, with a half rounded up, has -unit/2 <= off < unit/2.
	off := new(big.Int).Mul(big.NewInt(n), big.NewInt(steps))
	off.Sub(off, amount.Mul(amount, big.NewInt(unit)))
	if off.Cmp(big.NewInt(-unit/2)) < 0 || off.Cmp(big.NewInt(unit/2)) >= 0 {
		t.Errorf("Bytes(%d) = %q, which is not the nearest amount with a half rounded up", n, size)
	}
}

// sample returns counts that are not negative: the counts at every boundary
// between two amounts in MB, at the boundaries between two amounts in GB up
// to 300 GB, and at every power of two, then counts of every length from a
// generator with a fixed seed.
func sample() []int64 {
	var counts []int64
	for whole := range int64(1024) {
		half := whole*mb + mb/2
		counts = append(counts, half-1, half)
	}
	for tenth := range int64(3000) {
		// Halfway between two tenths of a GB. It is a whole count only at
		// x.25 GB and x.75 GB, so the division rounds down.
		half := (2*tenth + 1) * (gb / 2) / 10
		counts = append(counts, half-1, half, half+1)
	}
	for bit := range 63 {
		power := int64(1) << bit
		counts = append(counts, power-1, power, power+1)
	}
	counts = append(counts, math.MaxInt64-1, math.MaxInt64)
	random := rand.New(rand.NewPCG(1, 2))
	for range 50_000 {
		counts = append(counts, random.Int64()>>random.IntN(63))
	}
	return counts
}

func TestBytesWritesTheNearestAmount(t *testing.T) {
	for _, n := range sample() {
		checkCount(t, n)
		// The negative counts, down to the smallest int64.
		checkCount(t, -n-1)
		if t.Failed() {
			t.FailNow()
		}
	}
}

// FuzzBytes runs the same check on the counts of the file, and on the counts
// that the fuzzer makes from them:
//
//	go test -fuzz=FuzzBytes ./internal/units
func FuzzBytes(f *testing.F) {
	for _, c := range readCases(f) {
		f.Add(c.Bytes)
	}
	f.Fuzz(checkCount)
}
