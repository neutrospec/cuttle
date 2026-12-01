package config

import (
	"errors"
	"strings"
	"testing"
)

// TestDocForwardEdits checks the edits of the admin's Forwards and RD
// Gateway pages (design 0013 D14) on the model: a forward is added,
// replaced, and deleted by name, an edit of a forward that is gone wraps
// ErrNotFound, forward names follow the D12 pattern and refuse the
// reserved "new", and the change summary names each forward and each
// changed key of [rd_gateway], without a note's text.
func TestDocForwardEdits(t *testing.T) {
	d := &Doc{}
	d.AddForward(DocForward{Name: "rdg", Listen: "127.0.0.1:443", Target: "rdg.internal.example:443"})
	if f, i := d.Forward("rdg"); i != 0 || f.Listen != "127.0.0.1:443" {
		t.Fatalf("Forward: %+v %d", f, i)
	}
	if _, i := d.Forward("other"); i != -1 {
		t.Error("an unknown forward was found")
	}
	if err := d.ReplaceForward("other", DocForward{Name: "x"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("replace of a missing forward: %v", err)
	}
	if err := d.DeleteForward("other"); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete of a missing forward: %v", err)
	}
	for name, ok := range map[string]bool{"rdg": true, "rdg-lan": true, "RDG": false, "new": false, "1rdg": false, "": false} {
		if ValidName(KindForward, name) != ok {
			t.Errorf("ValidName(forward, %q) = %v", name, !ok)
		}
	}

	old := d.Clone()
	n := d.Clone()
	if err := n.ReplaceForward("rdg", DocForward{Name: "rdg", Listen: "127.0.0.1:8443", Target: "rdg.internal.example:443", Note: Some("secret note")}); err != nil {
		t.Fatal(err)
	}
	n.AddForward(DocForward{Name: "ssh", Listen: "127.0.0.1:2222", Target: "build.internal.example:22"})
	n.RDGateway = Some(DocRDGateway{Names: Some([]string{"rdg.internal.example"})})
	got := lines(Summarize(old, n, Hint{}))
	want := "Forward `rdg`: note changed, listen 127.0.0.1:443 → 127.0.0.1:8443\nForward `ssh` added\n`[rd_gateway]` added: names rdg.internal.example"
	if got != want || strings.Contains(got, "secret note") {
		t.Errorf("summary:\n%s\nwant\n%s", got, want)
	}
	m := n.Clone()
	if err := m.DeleteForward("ssh"); err != nil {
		t.Fatal(err)
	}
	m.RDGateway.V.Ports = Some([]int64{})
	m.RDGateway.V.Listen = Some("127.0.0.1:18443")
	m.RDGateway.V.Keepalive = Some("30s")
	m.RDGateway.V.Names = Some([]string{"rdg.internal.example", "rdg.office.example"})
	got = lines(Summarize(n, m, Hint{}))
	want = "Forward `ssh` removed\n`rd_gateway.names`: rdg.internal.example → rdg.internal.example, rdg.office.example\n" +
		"`rd_gateway.listen`: default → 127.0.0.1:18443\n`rd_gateway.ports`: default → []\n`rd_gateway.keepalive`: default → 30s"
	if got != want {
		t.Errorf("summary:\n%s\nwant\n%s", got, want)
	}
	off := m.Clone()
	off.RDGateway = Opt[DocRDGateway]{}
	if got := lines(Summarize(m, off, Hint{})); got != "`[rd_gateway]` removed: the RD Gateway turns off" {
		t.Errorf("summary of the removal: %s", got)
	}
	// A rename by the hint reads as one line.
	r := m.Clone()
	r.Forwards[0].Name = "rdg-mac"
	if got := lines(Summarize(m, r, Hint{Kind: KindForward, From: "rdg", To: "rdg-mac"})); got != "Forward renamed `rdg` → `rdg-mac`" {
		t.Errorf("summary of a rename: %s", got)
	}
}

func lines(l []SummaryLine) string {
	out := make([]string, len(l))
	for i, x := range l {
		out[i] = x.String()
	}
	return strings.Join(out, "\n")
}
