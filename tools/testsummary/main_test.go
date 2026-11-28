package main

import (
	"strings"
	"testing"
)

// stream is go test -json output with a pass, a skip with its reason, a
// skipped subtest, a failure, a package that does not build, a test that
// never ends, and a line that is not JSON.
const stream = `{"Action":"start","Package":"example.com/a"}
{"Action":"run","Package":"example.com/a","Test":"TestPass"}
{"Action":"output","Package":"example.com/a","Test":"TestPass","Output":"=== RUN   TestPass\n"}
{"Action":"output","Package":"example.com/a","Test":"TestPass","Output":"--- PASS: TestPass (0.00s)\n"}
{"Action":"pass","Package":"example.com/a","Test":"TestPass","Elapsed":0}
{"Action":"run","Package":"example.com/a","Test":"TestSkip"}
{"Action":"output","Package":"example.com/a","Test":"TestSkip","Output":"=== RUN   TestSkip\n"}
{"Action":"output","Package":"example.com/a","Test":"TestSkip","Output":"    a_test.go:12: not on Windows: Unix mode bits\n"}
{"Action":"output","Package":"example.com/a","Test":"TestSkip","Output":"--- SKIP: TestSkip (0.00s)\n"}
{"Action":"skip","Package":"example.com/a","Test":"TestSkip","Elapsed":0}
{"Action":"run","Package":"example.com/a","Test":"TestParent"}
{"Action":"run","Package":"example.com/a","Test":"TestParent/case"}
{"Action":"output","Package":"example.com/a","Test":"TestParent/case","Output":"    --- SKIP: TestParent/case (0.00s)\n"}
{"Action":"skip","Package":"example.com/a","Test":"TestParent/case","Elapsed":0}
{"Action":"output","Package":"example.com/a","Test":"TestParent","Output":"--- PASS: TestParent (0.00s)\n"}
{"Action":"pass","Package":"example.com/a","Test":"TestParent","Elapsed":0}
{"Action":"run","Package":"example.com/a","Test":"TestFail"}
{"Action":"output","Package":"example.com/a","Test":"TestFail","Output":"    a_test.go:30: got 1, want 2\n"}
{"Action":"output","Package":"example.com/a","Test":"TestFail","Output":"--- FAIL: TestFail (0.00s)\n"}
{"Action":"fail","Package":"example.com/a","Test":"TestFail","Elapsed":0}
{"Action":"run","Package":"example.com/a","Test":"TestHang"}
{"Action":"output","Package":"example.com/a","Test":"TestHang","Output":"=== RUN   TestHang\n"}
{"Action":"output","Package":"example.com/a","Output":"FAIL\texample.com/a\t0.01s\n"}
{"Action":"fail","Package":"example.com/a","Elapsed":0.01}
{"ImportPath":"example.com/b [example.com/b.test]","Action":"build-output","Output":"b_test.go:3:2: undefined: x\n"}
{"ImportPath":"example.com/b [example.com/b.test]","Action":"build-fail"}
{"Action":"output","Package":"example.com/b","Output":"FAIL\texample.com/b [build failed]\n"}
{"Action":"fail","Package":"example.com/b","Elapsed":0,"FailedBuild":"example.com/b [example.com/b.test]"}
not json
`

func TestSummarize(t *testing.T) {
	var out strings.Builder
	s := summarize(strings.NewReader(stream), &out)
	if s.passed != 2 || s.failed != 1 || s.skipped != 1 || s.ok() {
		t.Errorf("summary %+v", s)
	}
	if strings.Join(s.failedPkgs, ",") != "example.com/a,example.com/b" || strings.Join(s.incomplete, ",") != "example.com/a TestHang" {
		t.Errorf("failed packages %q, incomplete %q", s.failedPkgs, s.incomplete)
	}
	want := []skip{
		{"example.com/a", "TestSkip", "a_test.go:12: not on Windows: Unix mode bits"},
		{"example.com/a", "TestParent/case", "(no reason given)"},
	}
	if len(s.skips) != len(want) || s.skips[0] != want[0] || s.skips[1] != want[1] {
		t.Errorf("skips %+v", s.skips)
	}
	for _, line := range []string{
		"--- FAIL: example.com/a TestFail\n    a_test.go:30: got 1, want 2\n",
		"FAIL\texample.com/a\t0.01s\n",
		"b_test.go:3:2: undefined: x\n",
		"FAIL\texample.com/b [build failed]\n",
		"not json\n",
		"--- NO RESULT: example.com/a TestHang\n=== RUN   TestHang\n",
	} {
		if !strings.Contains(out.String(), line) {
			t.Errorf("output lacks %q:\n%s", line, out.String())
		}
	}
	if strings.Contains(out.String(), "TestPass") {
		t.Errorf("output of a passing test:\n%s", out.String())
	}

	var b strings.Builder
	s.write(&b)
	for _, line := range []string{
		": 2 passed, 1 failed, 1 skipped (top-level tests)\n",
		"FAIL package example.com/b\n",
		"NO RESULT example.com/a TestHang\n",
		"Skipped tests and subtests (2):\n",
		"SKIP example.com/a TestSkip: a_test.go:12: not on Windows: Unix mode bits\n",
	} {
		if !strings.Contains(b.String(), line) {
			t.Errorf("summary lacks %q:\n%s", line, b.String())
		}
	}
}

// TestSummarizeOutcomes checks the decision alone: a run with only passes
// and skips passes, and an empty run or a failed package does not.
func TestSummarizeOutcomes(t *testing.T) {
	for _, c := range []struct {
		name, stream string
		ok           bool
	}{
		{"passes and skips", `{"Action":"run","Package":"p","Test":"A"}
{"Action":"pass","Package":"p","Test":"A"}
{"Action":"run","Package":"p","Test":"B"}
{"Action":"skip","Package":"p","Test":"B"}
{"Action":"pass","Package":"p"}
`, true},
		{"no test ran", `{"Action":"skip","Package":"p"}
`, false},
		{"empty", "", false},
		{"package failed after its tests passed", `{"Action":"run","Package":"p","Test":"A"}
{"Action":"pass","Package":"p","Test":"A"}
{"Action":"fail","Package":"p"}
`, false},
	} {
		var out strings.Builder
		if s := summarize(strings.NewReader(c.stream), &out); s.ok() != c.ok {
			t.Errorf("%s: ok %v, want %v (%+v)", c.name, s.ok(), c.ok, s)
		}
	}
}
