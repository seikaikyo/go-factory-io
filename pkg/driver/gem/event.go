package gem

import (
	"errors"
	"fmt"
	"sync"
)

// EventManager manages Collection Events (CE), Reports, and their linkages.
type EventManager struct {
	mu      sync.RWMutex
	events  map[uint32]*CollectionEvent
	reports map[uint32]*ReportDef
}

// CollectionEvent represents a GEM collection event (CEID).
type CollectionEvent struct {
	CEID      uint32
	Name      string
	Enabled   bool
	ReportIDs []uint32 // Linked report IDs
}

// ReportDef defines a report (RPTID) and its associated variable IDs.
type ReportDef struct {
	RPTID uint32
	VIDs  []uint32 // Variable IDs included in this report
}

// NewEventManager creates an empty event manager.
func NewEventManager() *EventManager {
	return &EventManager{
		events:  make(map[uint32]*CollectionEvent),
		reports: make(map[uint32]*ReportDef),
	}
}

// --- Report Management (S2F33) ---

// Limits on the report definitions a host can store through S2F33. SEMI E5
// leaves the capacity to the equipment and answers a request beyond it with
// DRACK 1 (insufficient space). The worst case these allow is about
// 1000 reports x 256 VIDs x 4 bytes, roughly 1 MB, which keeps a host that
// keeps sending S2F33 from growing the process without bound while staying
// well above what a real equipment specification defines.
const (
	// MaxReportDefinitions caps the number of reports defined at once.
	MaxReportDefinitions = 1000
	// MaxVIDsPerReport caps the variable IDs in a single report.
	MaxVIDsPerReport = 256
)

// DefineReport creates or replaces a report definition.
func (em *EventManager) DefineReport(rptid uint32, vids []uint32) {
	em.mu.Lock()
	defer em.mu.Unlock()
	em.reports[rptid] = &ReportDef{
		RPTID: rptid,
		VIDs:  vids,
	}
}

// ErrReportSpace is returned by ApplyReportDefinitions when the request
// would exceed MaxReportDefinitions or MaxVIDsPerReport.
var ErrReportSpace = errors.New("gem: report definitions exceed the equipment limit")

// ApplyReportDefinitions applies the definitions of one S2F33 in order: a
// definition with VIDs creates or replaces its report, one with no VIDs
// deletes it. The request is all or nothing: if any report carries more than
// MaxVIDsPerReport VIDs, or the table would hold more than
// MaxReportDefinitions reports afterwards, nothing is written and
// ErrReportSpace is returned. Replacing or deleting an existing report never
// counts as growth, so a full table can still be edited.
func (em *EventManager) ApplyReportDefinitions(defs []ReportDef) error {
	em.mu.Lock()
	defer em.mu.Unlock()

	count := len(em.reports)
	present := make(map[uint32]bool, len(defs))
	for _, d := range defs {
		if len(d.VIDs) > MaxVIDsPerReport {
			return ErrReportSpace
		}
		was, seen := present[d.RPTID]
		if !seen {
			_, was = em.reports[d.RPTID]
		}
		now := len(d.VIDs) > 0
		switch {
		case now && !was:
			count++
		case !now && was:
			count--
		}
		present[d.RPTID] = now
	}
	if count > MaxReportDefinitions {
		return ErrReportSpace
	}

	for _, d := range defs {
		if len(d.VIDs) == 0 {
			delete(em.reports, d.RPTID)
			continue
		}
		em.reports[d.RPTID] = &ReportDef{RPTID: d.RPTID, VIDs: d.VIDs}
	}
	return nil
}

// DeleteReport removes a report definition.
func (em *EventManager) DeleteReport(rptid uint32) {
	em.mu.Lock()
	defer em.mu.Unlock()
	delete(em.reports, rptid)
}

// DeleteAllReports removes all report definitions and event links.
func (em *EventManager) DeleteAllReports() {
	em.mu.Lock()
	defer em.mu.Unlock()
	em.reports = make(map[uint32]*ReportDef)
	for _, ce := range em.events {
		ce.ReportIDs = nil
	}
}

// GetReport returns a report definition by ID.
func (em *EventManager) GetReport(rptid uint32) (*ReportDef, bool) {
	em.mu.RLock()
	defer em.mu.RUnlock()
	rpt, ok := em.reports[rptid]
	return rpt, ok
}

// --- Event Management ---

// DefineEvent registers a collection event.
func (em *EventManager) DefineEvent(ceid uint32, name string) {
	em.mu.Lock()
	defer em.mu.Unlock()
	em.events[ceid] = &CollectionEvent{
		CEID:    ceid,
		Name:    name,
		Enabled: true,
	}
}

// GetEvent returns a collection event by ID.
func (em *EventManager) GetEvent(ceid uint32) (*CollectionEvent, bool) {
	em.mu.RLock()
	defer em.mu.RUnlock()
	ce, ok := em.events[ceid]
	return ce, ok
}

// --- Link Event to Report (S2F35) ---

// LinkEventReport links reports to a collection event.
func (em *EventManager) LinkEventReport(ceid uint32, rptids []uint32) error {
	em.mu.Lock()
	defer em.mu.Unlock()
	ce, ok := em.events[ceid]
	if !ok {
		return fmt.Errorf("gem: unknown CEID %d", ceid)
	}
	// Verify all reports exist
	for _, rptid := range rptids {
		if _, ok := em.reports[rptid]; !ok {
			return fmt.Errorf("gem: unknown RPTID %d", rptid)
		}
	}
	ce.ReportIDs = rptids
	return nil
}

// --- Enable/Disable Events (S2F37) ---

// EnableEvent enables or disables a collection event.
func (em *EventManager) EnableEvent(ceid uint32, enabled bool) error {
	em.mu.Lock()
	defer em.mu.Unlock()
	ce, ok := em.events[ceid]
	if !ok {
		return fmt.Errorf("gem: unknown CEID %d", ceid)
	}
	ce.Enabled = enabled
	return nil
}

// EnableAllEvents enables or disables all collection events.
func (em *EventManager) EnableAllEvents(enabled bool) {
	em.mu.Lock()
	defer em.mu.Unlock()
	for _, ce := range em.events {
		ce.Enabled = enabled
	}
}

// IsEventEnabled returns whether a collection event is enabled.
func (em *EventManager) IsEventEnabled(ceid uint32) bool {
	em.mu.RLock()
	defer em.mu.RUnlock()
	ce, ok := em.events[ceid]
	if !ok {
		return false
	}
	return ce.Enabled
}

// --- Event Triggering ---

// GetEventReportVIDs returns the variable IDs needed for an event's reports.
// Used when building S6F11 event report messages.
func (em *EventManager) GetEventReportVIDs(ceid uint32) ([]ReportVIDs, error) {
	em.mu.RLock()
	defer em.mu.RUnlock()

	ce, ok := em.events[ceid]
	if !ok {
		return nil, fmt.Errorf("gem: unknown CEID %d", ceid)
	}
	if !ce.Enabled {
		return nil, nil // Event disabled, no reports
	}

	var result []ReportVIDs
	for _, rptid := range ce.ReportIDs {
		rpt, ok := em.reports[rptid]
		if !ok {
			continue
		}
		result = append(result, ReportVIDs{
			RPTID: rpt.RPTID,
			VIDs:  rpt.VIDs,
		})
	}
	return result, nil
}

// ReportVIDs pairs a report ID with its variable IDs.
type ReportVIDs struct {
	RPTID uint32
	VIDs  []uint32
}
