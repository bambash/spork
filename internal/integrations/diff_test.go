package integrations

import (
	"strings"
	"testing"
)

func numbered(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		b.WriteString("l" + itoa(i) + "\n")
	}
	return b.String()
}

func itoa(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + string(rune('0'+n%10))
}

func TestUnifiedDiff(t *testing.T) {
	before := numbered(10)
	after := strings.Replace(before, "l5\n", "l5\nnew\n", 1)
	got := unifiedDiff("p", []byte(before), []byte(after), false)
	want := "--- p\n+++ p\n@@ -3,6 +3,7 @@\n l3\n l4\n l5\n+new\n l6\n l7\n l8\n"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}

	created := unifiedDiff("p", nil, []byte("a\nb\n"), true)
	if want := "--- /dev/null\n+++ p\n@@ -0,0 +1,2 @@\n+a\n+b\n"; created != want {
		t.Errorf("new file:\n%s\nwant:\n%s", created, want)
	}

	far := numbered(20)
	farAfter := strings.Replace(strings.Replace(far, "l2\n", "x2\n", 1), "l19\n", "x19\n", 1)
	if hunks := strings.Count(unifiedDiff("p", []byte(far), []byte(farAfter), false), "\n@@"); hunks != 2 {
		t.Errorf("hunks = %d, want 2", hunks)
	}

	same := []byte("a\nb\n")
	if got := unifiedDiff("p", same, same, false); got != "--- p\n+++ p\n" {
		t.Errorf("equal texts: %q", got)
	}

	if got := unifiedDiff("p", []byte("a\r\nb\r\n"), []byte("a\nb\n"), false); got != "--- p\n+++ p\n" {
		t.Errorf("CRLF against LF: %q", got)
	}
}

// TestPreviewDiffShowsOnlyTheEdits checks that a preview holds the settings
// of the edits and no other text of the document.
func TestPreviewDiffShowsOnlyTheEdits(t *testing.T) {
	doc := []byte(`{"other":"canary-1","env":{"A":"same","K":"canary-2","Z":"canary-3"}}`)
	edits := []Edit{
		{Path: []string{"env", "A"}, Value: JSONString("same")},
		{Path: []string{"env", "K"}, Value: JSONString("spork_********")},
		{Path: []string{"env", "N"}, Value: JSONString("new")},
	}
	got, err := previewDiff("p", FormatJSON, doc, true, edits)
	if err != nil {
		t.Fatal(err)
	}
	want := "--- p\n+++ p\n@@ -1,6 +1,7 @@\n {\n   \"env\": {\n     \"A\": \"same\",\n-    \"K\": \"********\"\n+    \"K\": \"spork_********\",\n+    \"N\": \"new\"\n   }\n }\n"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if strings.Contains(got, "canary") {
		t.Errorf("the diff holds text of the file:\n%s", got)
	}

	created, err := previewDiff("p", FormatJSON, nil, false, edits)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(created, "--- /dev/null\n+++ p\n") || strings.Contains(created, "\n-") {
		t.Errorf("a new file:\n%s", created)
	}

	same := []Edit{{Path: []string{"env", "A"}, Value: JSONString("same")}}
	unchanged, err := previewDiff("p", FormatJSON, doc, true, same)
	if err != nil {
		t.Fatal(err)
	}
	if unchanged != "--- p\n+++ p\n" {
		t.Errorf("edits the document holds already:\n%q", unchanged)
	}
}

// TestPreviewDiffHidesEqualValuesThatAreWrittenDifferently checks that a
// value shows only when its raw text is the text Spork writes. The same
// value in other quotes or with an escape stays hidden.
func TestPreviewDiffHidesEqualValuesThatAreWrittenDifferently(t *testing.T) {
	doc := []byte(`{"env":{"K":"spork\u005f********"}}`)
	edits := []Edit{{Path: []string{"env", "K"}, Value: JSONString("spork_********")}}
	got, err := previewDiff("p", FormatJSON, doc, true, edits)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "-    \"K\": \"********\"") || strings.Contains(got, "spork\\u005f") {
		t.Errorf("the escaped value is not hidden:\n%s", got)
	}
}
