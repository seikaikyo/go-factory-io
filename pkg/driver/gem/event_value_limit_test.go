package gem

import (
	"testing"

	"github.com/dashfactory/go-factory-io/pkg/message/secs2"
	"github.com/dashfactory/go-factory-io/pkg/transport/hsms"
)

// link builds L,2 { CEID, L,m { RPTID... } }.
func link(ceid uint32, rptids ...uint32) *secs2.Item {
	items := make([]*secs2.Item, len(rptids))
	for i, id := range rptids {
		items[i] = secs2.NewU4(id)
	}
	return secs2.NewList(secs2.NewU4(ceid), secs2.NewList(items...))
}

// s2f35 sends L,2 { DATAID, L,n { links } } and returns the LRACK byte.
func s2f35(t *testing.T, h *Handler, links ...*secs2.Item) byte {
	t.Helper()
	body := secs2.NewList(secs2.NewU4(1), secs2.NewList(links...))
	reply, err := h.handleS2F35(hsms.NewDataMessage(1, 2, 35, true, 1, mustEncode(t, body)))
	if err != nil {
		t.Fatalf("handleS2F35: %v", err)
	}
	b, err := reply.ToBinary()
	if err != nil || len(b) != 1 {
		t.Fatalf("LRACK reply %s, want one binary byte", reply)
	}
	return b[0]
}

func linkedRPTIDs(t *testing.T, h *Handler, ceid uint32) []uint32 {
	t.Helper()
	ce, ok := h.events.GetEvent(ceid)
	if !ok {
		t.Fatalf("CEID %d not defined", ceid)
	}
	return ce.ReportIDs
}

// TestS2F35DedupesRPTIDs reproduces the 2026-11-29 finding: one 256-VID
// report linked to an event 1000 times made every S6F11 carry 256,000 values.
// Duplicates are dropped, keeping the first occurrence order.
func TestS2F35DedupesRPTIDs(t *testing.T) {
	h := newTestHandler(t)
	h.events.DefineEvent(100, "ProcessComplete")
	if got := s2f33(t, h, rpt(1, MaxVIDsPerReport), rpt(2, 1)); got != 0 {
		t.Fatalf("define reports: DRACK %d", got)
	}

	ids := make([]uint32, 0, MaxReportDefinitions)
	for len(ids) < MaxReportDefinitions-2 {
		ids = append(ids, 1)
	}
	ids = append(ids, 2, 1)
	if got := s2f35(t, h, link(100, ids...)); got != 0 {
		t.Fatalf("link with duplicates: LRACK %d, want 0", got)
	}
	got := linkedRPTIDs(t, h, 100)
	if len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Errorf("linked %d RPTIDs, want [1 2]", len(got))
	}
	// GetEventReportVIDs returns nil for a disabled event.
	h.events.EnableEvent(100, true)
	vids, err := h.events.GetEventReportVIDs(100)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, r := range vids {
		n += len(r.VIDs)
	}
	if n != MaxVIDsPerReport+1 {
		t.Errorf("event expands to %d values, want %d", n, MaxVIDsPerReport+1)
	}
}

// fullReports defines count reports of MaxVIDsPerReport VIDs starting at RPTID 1.
func fullReports(t *testing.T, h *Handler, count int) []uint32 {
	t.Helper()
	items := make([]*secs2.Item, count)
	ids := make([]uint32, count)
	for i := range items {
		ids[i] = uint32(i + 1)
		items[i] = rpt(ids[i], MaxVIDsPerReport)
	}
	if got := s2f33(t, h, items...); got != 0 {
		t.Fatalf("define %d full reports: DRACK %d", count, got)
	}
	return ids
}

// TestS2F35EventValueLimit checks that one event cannot expand past
// MaxEventReportValues, and that a refused message links nothing, including
// links in it that would fit on their own.
func TestS2F35EventValueLimit(t *testing.T) {
	h := newTestHandler(t)
	h.events.DefineEvent(100, "ProcessComplete")
	h.events.DefineEvent(200, "AlarmSet")
	perEvent := MaxEventReportValues / MaxVIDsPerReport
	ids := fullReports(t, h, perEvent+1)

	if got := s2f35(t, h, link(200, 1), link(100, ids...)); got != lrackInsufficientSpace {
		t.Errorf("over the value limit: LRACK %d, want %d", got, lrackInsufficientSpace)
	}
	if n := len(linkedRPTIDs(t, h, 100)); n != 0 {
		t.Errorf("CEID 100 linked %d RPTIDs from a refused S2F35", n)
	}
	if n := len(linkedRPTIDs(t, h, 200)); n != 0 {
		t.Errorf("CEID 200 linked %d RPTIDs from a refused S2F35", n)
	}

	if got := s2f35(t, h, link(200, 1), link(100, ids[:perEvent]...)); got != 0 {
		t.Errorf("at the value limit: LRACK %d, want 0", got)
	}
	if n := len(linkedRPTIDs(t, h, 100)); n != perEvent {
		t.Errorf("CEID 100 linked %d RPTIDs, want %d", n, perEvent)
	}
}

// TestS2F33RedefineRespectsEventValueLimit closes the other order: link small
// reports first, then grow them with S2F33. A redefinition that would push a
// linked event past MaxEventReportValues is refused as a whole.
func TestS2F33RedefineRespectsEventValueLimit(t *testing.T) {
	h := newTestHandler(t)
	h.events.DefineEvent(100, "ProcessComplete")
	perEvent := MaxEventReportValues / MaxVIDsPerReport
	count := perEvent + 1
	ids := make([]uint32, count)
	if got := s2f33(t, h, manyReports(1, count)...); got != 0 {
		t.Fatalf("define small reports: DRACK %d", got)
	}
	for i := range ids {
		ids[i] = uint32(i + 1)
	}
	if got := s2f35(t, h, link(100, ids...)); got != 0 {
		t.Fatalf("link small reports: LRACK %d", got)
	}

	grow := make([]*secs2.Item, count)
	for i := range grow {
		grow[i] = rpt(ids[i], MaxVIDsPerReport)
	}
	if got := s2f33(t, h, grow...); got != drackInsufficientSpace {
		t.Errorf("growing a linked event past the limit: DRACK %d, want %d", got, drackInsufficientSpace)
	}
	if r, _ := h.events.GetReport(1); len(r.VIDs) != 1 {
		t.Errorf("RPTID 1 changed by a refused S2F33: %d VIDs", len(r.VIDs))
	}

	// Growing all but two still fits: (perEvent-1)*256 + 2 values.
	if got := s2f33(t, h, grow[:perEvent-1]...); got != 0 {
		t.Errorf("growing within the limit: DRACK %d, want 0", got)
	}
	// Deleting a linked report always fits.
	if got := s2f33(t, h, rpt(1, 0)); got != 0 {
		t.Errorf("deleting a linked report: DRACK %d, want 0", got)
	}
}
