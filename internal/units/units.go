// Package units writes a size as the workbench writes it, so that every part
// of Spork shows the same amount for the same count of bytes (docs/design.md
// section 2.4, docs/brand.md section 2, rule 3):
//
//   - 1 MB is 2^20 bytes and 1 GB is 2^30 bytes, as in Windows.
//   - A size below 1 GB is in MB, as a whole number. A size from 1 GB is in
//     GB, with one decimal at most. No unit is larger than GB.
//   - A half rounds up: 1.25 GB is "1.3 GB".
//   - A comma stands between thousands.
//   - A size above zero that rounds to zero is "<1 MB".
//   - A size that rounds to 1,024 MB is "1 GB".
//
// The workbench has the same rule in web/src/ui/format.ts. The file
// testdata/sizes.json holds the cases of the rule, and the tests of both
// read it.
//
// The package rounds the exact count, in whole numbers. The workbench rounds
// a float. Both give the same amount for every count below 2^51 bytes, which
// is 2,097,152 GB. From there a float cannot tell a count from an amount of
// x.x5 GB that lies a part of a byte above it, and the workbench then shows
// one tenth more.
//
// The package imports only the standard library.
package units

import "strconv"

// The units of a size, in bytes.
const (
	mb = 1 << 20
	gb = 1 << 30
)

// Size is a size, ready to show: the amount as text, and its unit. The zero
// Size is no size.
type Size struct {
	// Amount is the number: "19.6", "1,023", "<1".
	Amount string
	// Unit is "MB" or "GB".
	Unit string
}

// String returns the amount and its unit as one text: "19.6 GB". The zero
// Size gives no text.
//
// A plain space stands between the two. The workbench puts a no-break space
// there, so that a line of a page does not break between them. A terminal
// does not break a line at a space. A search for the text as a user types it
// does not find a no-break space, and a console or a pipe that does not read
// UTF-8 shows a no-break space as two wrong characters. A caller that writes
// for a page joins Amount and Unit itself.
func (s Size) String() string {
	if s == (Size{}) {
		return ""
	}
	return s.Amount + " " + s.Unit
}

// Bytes returns the size of a count of bytes. ok is false for a count that
// cannot be right, which is a negative one: the caller then shows that it has
// no reading, and never a number.
func Bytes(n int64) (size Size, ok bool) {
	if n < 0 {
		return Size{}, false
	}
	// From 1,023.5 MB the amount in MB would round to 1,024, so the size is
	// in GB from there.
	if n < gb-mb/2 {
		whole := (n + mb/2) / mb
		if whole == 0 && n > 0 {
			return Size{Amount: "<1", Unit: "MB"}, true
		}
		return Size{Amount: group(whole), Unit: "MB"}, true
	}
	// The amount is counted in tenths of a GB. Ten times the largest count
	// does not fit an int64, so only the part below one GB is multiplied.
	whole := n / gb
	tenths := (n%gb*10 + gb/2) / gb
	if tenths == 10 {
		whole, tenths = whole+1, 0
	}
	amount := group(whole)
	if tenths > 0 {
		amount += "." + strconv.FormatInt(tenths, 10)
	}
	return Size{Amount: amount, Unit: "GB"}, true
}

// group writes a whole number that is not negative with a comma between
// thousands: "12,345".
func group(v int64) string {
	digits := strconv.FormatInt(v, 10)
	out := make([]byte, 0, len(digits)+len(digits)/3)
	for i := range len(digits) {
		if i > 0 && (len(digits)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, digits[i])
	}
	return string(out)
}
