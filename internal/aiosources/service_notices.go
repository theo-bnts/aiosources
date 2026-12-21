package aiosources

import (
	"time"

	"github.com/theo-bnts/aiosources/internal/stremio"
)

const (
	serviceNoticeTTL        = 5 * time.Minute
	maxServiceNoticeEntries = 512
)

type serviceNotice struct {
	code    string
	expires time.Time
}

func (s *debridCache) updateServiceNotice(service, key string, err error) {
	if s == nil || service == "" || key == "" {
		return
	}
	if err == nil {
		s.clearServiceNotice(service, key)
		return
	}
	if code := stremio.ServiceErrorCode(err); code == "authentication" || code == "subscription" {
		s.recordServiceNotice(service, key, code)
	}
}

func (s *debridCache) recordServiceNotice(service, key, code string) {
	if s == nil || service == "" || key == "" || (code != "authentication" && code != "subscription") {
		return
	}
	now := time.Now()
	cacheKey := service + ":" + fingerprint(key)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.serviceNotices == nil {
		s.serviceNotices = map[string]serviceNotice{}
	}
	for k, item := range s.serviceNotices {
		if now.After(item.expires) {
			delete(s.serviceNotices, k)
		}
	}
	if _, exists := s.serviceNotices[cacheKey]; !exists && len(s.serviceNotices) >= maxServiceNoticeEntries {
		oldestKey := ""
		for k, item := range s.serviceNotices {
			if oldestKey == "" || item.expires.Before(s.serviceNotices[oldestKey].expires) {
				oldestKey = k
			}
		}
		if oldestKey != "" {
			delete(s.serviceNotices, oldestKey)
		}
	}
	s.serviceNotices[cacheKey] = serviceNotice{
		code:    code,
		expires: now.Add(serviceNoticeTTL),
	}
}

func (s *debridCache) clearServiceNotice(service, key string) {
	if s == nil || service == "" || key == "" {
		return
	}
	cacheKey := service + ":" + fingerprint(key)
	s.mu.Lock()
	delete(s.serviceNotices, cacheKey)
	s.mu.Unlock()
}

func (s *debridCache) serviceNotice(service, key string) string {
	if s == nil || service == "" || key == "" {
		return ""
	}
	now := time.Now()
	cacheKey := service + ":" + fingerprint(key)
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.serviceNotices[cacheKey]
	if !ok {
		return ""
	}
	if now.After(item.expires) {
		delete(s.serviceNotices, cacheKey)
		return ""
	}
	return item.code
}
