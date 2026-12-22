package usage

import (
	"reflect"
	"testing"

	"github.com/bambash/spork/internal/api/apitypes"
)

// TestAddRowAddsEveryField proves that addRow adds each count of a row. A count
// that addRow leaves out keeps its old value, and the test fails. It fills each
// count of the source with its index and each count of the destination with
// 100, so a missed field is visible.
func TestAddRowAddsEveryField(t *testing.T) {
	var src, dst apitypes.UsageHour
	sv, dv := reflect.ValueOf(&src).Elem(), reflect.ValueOf(&dst).Elem()
	var counts []int
	for i := range sv.NumField() {
		switch sv.Field(i).Kind() {
		case reflect.Int64:
			sv.Field(i).SetInt(int64(i + 1))
			dv.Field(i).SetInt(100)
			counts = append(counts, i)
		case reflect.Float64:
			sv.Field(i).SetFloat(float64(i + 1))
			dv.Field(i).SetFloat(100)
			counts = append(counts, i)
		}
	}
	addRow(&dst, src)
	for _, i := range counts {
		name := sv.Type().Field(i).Name
		switch dv.Field(i).Kind() {
		case reflect.Int64:
			if got, want := dv.Field(i).Int(), int64(100+i+1); got != want {
				t.Errorf("%s = %d, want %d", name, got, want)
			}
		case reflect.Float64:
			if got, want := dv.Field(i).Float(), float64(100+i+1); got != want {
				t.Errorf("%s = %v, want %v", name, got, want)
			}
		}
	}
	if len(counts) < 10 {
		t.Fatalf("the test found %d counts in UsageHour, want at least 10", len(counts))
	}
}
