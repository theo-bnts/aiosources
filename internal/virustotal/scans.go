package virustotal

import (
	"crypto/rand"
	"encoding/hex"
	"slices"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
)

type scanEntry struct {
	ownerKey    string
	releaseKey  string
	forceRescan bool
	attached    bool
	scan        model.VirusTotalScan
}

func newScanID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

func (m *Manager) sweepScansLocked(now time.Time) {
	for id, entry := range m.scans {
		st := entry.scan.Status
		if st == "pending" && !entry.attached && now.Sub(entry.scan.StartedAt) > pendingScanTTL {
			entry.scan.Status = "failed"
			entry.scan.Code = "expired"
			entry.scan.Message = "Download did not start in time for scanning."
			entry.scan.UpdatedAt = now
			done := now
			entry.scan.CompletedAt = &done
		}
		if entry.scan.CompletedAt != nil && now.Sub(*entry.scan.CompletedAt) > finishedScanTTL {
			delete(m.scans, id)
		}
	}
	if len(m.scans) <= maxRetainedScans {
		return
	}
	type pair struct {
		id string
		at time.Time
	}
	finished := make([]pair, 0, len(m.scans))
	for id, entry := range m.scans {
		if entry.scan.CompletedAt != nil {
			finished = append(finished, pair{id: id, at: *entry.scan.CompletedAt})
		}
	}
	slices.SortFunc(finished, func(a, b pair) int {
		if a.at.Before(b.at) {
			return -1
		}
		if a.at.After(b.at) {
			return 1
		}
		return 0
	})
	for _, p := range finished {
		if len(m.scans) <= maxRetainedScans {
			break
		}
		delete(m.scans, p.id)
	}
}

func cloneScan(s model.VirusTotalScan) model.VirusTotalScan {
	if s.Report != nil {
		cp := *s.Report
		s.Report = &cp
	}
	if s.CompletedAt != nil {
		cp := *s.CompletedAt
		s.CompletedAt = &cp
	}
	return s
}

func (m *Manager) CreatePending(ownerKey, filename, releaseKey string, size int64, forceRescan bool) (model.VirusTotalScan, error) {
	id, err := newScanID()
	if err != nil {
		return model.VirusTotalScan{}, err
	}
	now := m.now()
	scan := model.VirusTotalScan{
		ID:        id,
		Status:    "pending",
		Filename:  sanitizeScanFilename(filename),
		FileSize:  max(int64(0), size),
		StartedAt: now,
		UpdatedAt: now,
	}
	m.mu.Lock()
	m.sweepScansLocked(now)
	m.scans[id] = &scanEntry{
		ownerKey:    ownerKey,
		releaseKey:  releaseKey,
		forceRescan: forceRescan,
		scan:        scan,
	}
	m.mu.Unlock()
	return scan, nil
}

func (m *Manager) Get(scanID, ownerKey string) (model.VirusTotalScan, bool) {
	if scanID == "" || ownerKey == "" {
		return model.VirusTotalScan{}, false
	}
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sweepScansLocked(now)
	entry, ok := m.scans[scanID]
	if !ok || entry.ownerKey != ownerKey {
		return model.VirusTotalScan{}, false
	}
	return cloneScan(entry.scan), true
}

func (m *Manager) ListForOwner(ownerKey string) []model.VirusTotalScan {
	if ownerKey == "" {
		return []model.VirusTotalScan{}
	}
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sweepScansLocked(now)
	items := make([]model.VirusTotalScan, 0, 4)
	for _, entry := range m.scans {
		if entry.ownerKey == ownerKey {
			items = append(items, cloneScan(entry.scan))
		}
	}
	slices.SortFunc(items, func(a, b model.VirusTotalScan) int {
		if a.StartedAt.After(b.StartedAt) {
			return -1
		}
		if a.StartedAt.Before(b.StartedAt) {
			return 1
		}
		return 0
	})
	return items
}

func (m *Manager) MarkUnavailable(scanID, ownerKey, code, message string) {
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.scans[scanID]
	if !ok || (ownerKey != "" && entry.ownerKey != ownerKey) || entry.attached || entry.scan.CompletedAt != nil {
		return
	}
	entry.attached = true
	entry.scan.Status = "unavailable"
	entry.scan.Code = code
	entry.scan.Message = message
	entry.scan.UpdatedAt = now
	done := now
	entry.scan.CompletedAt = &done
}

func (m *Manager) updateScan(scanID string, fn func(*model.VirusTotalScan)) {
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.scans[scanID]
	if !ok {
		return
	}
	fn(&entry.scan)
	entry.scan.UpdatedAt = now
}

func (m *Manager) finishScan(scanID, status, code, message string, report *model.VirusTotalReport) {
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.scans[scanID]
	if !ok || entry.scan.CompletedAt != nil {
		return
	}
	entry.scan.Status = status
	entry.scan.Code = code
	entry.scan.Message = message
	if report != nil {
		cp := *report
		entry.scan.Report = &cp
		if entry.scan.SHA256 == "" {
			entry.scan.SHA256 = cp.SHA256
		}
	}
	entry.scan.UpdatedAt = now
	done := now
	entry.scan.CompletedAt = &done
}
