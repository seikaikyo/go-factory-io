package gem

import (
	"testing"

	"github.com/dashfactory/go-factory-io/pkg/message/secs2"
	"github.com/dashfactory/go-factory-io/pkg/transport/hsms"
)

// rpt builds L,2 { RPTID, L,m { VID... } } with vidCount VIDs.
func rpt(rptid uint32, vidCount int) *secs2.Item {
	vids := make([]*secs2.Item, vidCount)
	for j := range vids {
		vids[j] = secs2.NewU4(uint32(1000 + j))
	}
	return secs2.NewList(secs2.NewU4(rptid), secs2.NewList(vids...))
}

// s2f33 sends L,2 { DATAID, L,n { reports } } and returns the DRACK byte.
func s2f33(t *testing.T, h *Handler, reports ...*secs2.Item) byte {
	t.Helper()
	body := secs2.NewList(secs2.NewU4(1), secs2.NewList(reports...))
	reply, err := h.handleS2F33(hsms.NewDataMessage(1, 2, 33, true, 1, mustEncode(t, body)))
	if err != nil {
		t.Fatalf("handleS2F33: %v", err)
	}
	b, err := reply.ToBinary()
	if err != nil || len(b) != 1 {
		t.Fatalf("DRACK reply %s, want one binary byte", reply)
	}
	return b[0]
}

func reportCount(h *Handler) int {
	h.events.mu.RLock()
	defer h.events.mu.RUnlock()
	return len(h.events.reports)
}

func manyReports(first, count int) []*secs2.Item {
	items := make([]*secs2.Item, count)
	for i := range items {
		items[i] = rpt(uint32(first+i), 1)
	}
	return items
}

// TestS2F33ReportLimit checks that S2F33 cannot grow the report table past
// MaxReportDefinitions, that a refused message writes nothing, and that a
// full table still accepts redefinition, deletion and delete-all.
func TestS2F33ReportLimit(t *testing.T) {
	h := newTestHandler(t)
	if got := s2f33(t, h, manyReports(1, MaxReportDefinitions+1)...); got != drackInsufficientSpace {
		t.Errorf("one message over the limit: DRACK %d, want %d", got, drackInsufficientSpace)
	}
	if n := reportCount(h); n != 0 {
		t.Fatalf("report count %d after refused S2F33, want 0", n)
	}
	if got := s2f33(t, h, manyReports(1, MaxReportDefinitions)...); got != 0 {
		t.Fatalf("filling to the limit: DRACK %d, want 0", got)
	}

	// A redefinition plus one new RPTID: refused as a whole.
	if got := s2f33(t, h, rpt(1, 3), rpt(MaxReportDefinitions+1, 1)); got != drackInsufficientSpace {
		t.Errorf("over the limit: DRACK %d, want %d", got, drackInsufficientSpace)
	}
	if n := reportCount(h); n != MaxReportDefinitions {
		t.Errorf("report count %d after refused S2F33, want %d", n, MaxReportDefinitions)
	}
	if r, _ := h.events.GetReport(1); len(r.VIDs) != 1 {
		t.Errorf("RPTID 1 changed by a refused S2F33: %v", r.VIDs)
	}

	// Redefining, and deleting one while adding one, fit on a full table.
	if got := s2f33(t, h, rpt(1, 2)); got != 0 {
		t.Errorf("redefine on a full table: DRACK %d, want 0", got)
	}
	if got := s2f33(t, h, rpt(2, 0), rpt(MaxReportDefinitions+1, 1)); got != 0 {
		t.Errorf("delete plus define on a full table: DRACK %d, want 0", got)
	}
	if n := reportCount(h); n != MaxReportDefinitions {
		t.Errorf("report count %d after swap, want %d", n, MaxReportDefinitions)
	}

	if got := s2f33(t, h); got != 0 || reportCount(h) != 0 {
		t.Errorf("delete all: DRACK %d, count %d, want 0 and 0", got, reportCount(h))
	}
}

// TestS2F33VIDLimit checks that one report cannot carry more than
// MaxVIDsPerReport VIDs.
func TestS2F33VIDLimit(t *testing.T) {
	h := newTestHandler(t)
	if got := s2f33(t, h, rpt(1, MaxVIDsPerReport)); got != 0 {
		t.Fatalf("at the VID limit: DRACK %d, want 0", got)
	}
	if got := s2f33(t, h, rpt(2, MaxVIDsPerReport+1)); got != drackInsufficientSpace {
		t.Errorf("over the VID limit: DRACK %d, want %d", got, drackInsufficientSpace)
	}
	if _, ok := h.events.GetReport(2); ok {
		t.Error("RPTID 2 stored although its VID list was over the limit")
	}
}

// TestS2F35LinkLimit checks that a link cannot list more RPTIDs than
// MaxReportDefinitions, which only duplicates could reach.
func TestS2F35LinkLimit(t *testing.T) {
	h := newTestHandler(t)
	h.events.DefineEvent(100, "ProcessComplete")
	h.events.DefineReport(1, []uint32{1001})

	rptids := make([]*secs2.Item, MaxReportDefinitions+1)
	for i := range rptids {
		rptids[i] = secs2.NewU4(1)
	}
	body := secs2.NewList(secs2.NewU4(1), secs2.NewList(
		secs2.NewList(secs2.NewU4(100), secs2.NewList(rptids...))))
	reply, err := h.handleS2F35(hsms.NewDataMessage(1, 2, 35, true, 1, mustEncode(t, body)))
	if err != nil {
		t.Fatalf("handleS2F35: %v", err)
	}
	if b, _ := reply.ToBinary(); len(b) != 1 || b[0] != lrackInsufficientSpace {
		t.Errorf("LRACK reply %s, want %d", reply, lrackInsufficientSpace)
	}
	if ce, _ := h.events.GetEvent(100); len(ce.ReportIDs) != 0 {
		t.Errorf("CEID 100 linked %d RPTIDs from a refused S2F35", len(ce.ReportIDs))
	}
}
