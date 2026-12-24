package jobs

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/theo-bnts/aiosources/internal/model"
	"github.com/theo-bnts/aiosources/internal/store"
)

// changingSource serves listings of three records, one record a page.
type changingSource struct {
	ctx      context.Context
	db       *store.Store
	manager  *Manager
	provider model.Provider
	requests []string
	// during runs before the response of this request.
	during map[string]func()
}

func newChangingSource(t *testing.T, schedule model.Schedule) *changingSource {
	t.Helper()
	s := &changingSource{during: map[string]func(){}}
	s.ctx, s.db, s.manager, s.provider = policyManager(t, func(w http.ResponseWriter, r *http.Request) {
		listing, offset := strings.TrimPrefix(r.URL.Path, "/"), r.URL.Query().Get("offset")
		request := listing + offset
		s.requests = append(s.requests, request)
		if change := s.during[request]; change != nil {
			change()
		}
		_, _ = fmt.Fprintf(w, `{"items":[{"id":%q,"title":"Release"}],"total":3}`, request)
	}, func(p *model.Provider) {
		p.URL += "/first"
		p.Schedule = schedule
	})
	return s
}

func (s *changingSource) edit(t *testing.T, change func(*model.Provider)) {
	t.Helper()
	document, err := s.manager.registry.Get(s.provider.ID)
	if err != nil {
		t.Fatal(err)
	}
	change(&s.provider)
	saveScheduledProvider(t, s.manager.registry, s.provider, document.Revision)
}

func (s *changingSource) move(t *testing.T) {
	t.Helper()
	s.edit(t, func(p *model.Provider) { p.URL = strings.Replace(p.URL, "/first", "/second", 1) })
}

func (s *changingSource) enqueue(t *testing.T, maxPages int) model.Run {
	t.Helper()
	run, err := s.manager.Enqueue(s.ctx, model.StartRun{ProviderID: s.provider.ID, Mode: model.ModeFull, MaxPages: &maxPages})
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func (s *changingSource) resume(t *testing.T, run model.Run) {
	t.Helper()
	if _, err := s.manager.Resume(s.ctx, run.ID); err != nil {
		t.Fatal(err)
	}
}

func (s *changingSource) expect(t *testing.T, run model.Run, published []string, requests ...string) {
	t.Helper()
	if !slices.Equal(s.requests, requests) {
		t.Fatalf("requests = %v, want %v", s.requests, requests)
	}
	list, err := s.db.Catalog.ListTorrents(s.ctx, model.ListOptions{ProviderID: s.provider.ID})
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, item := range list.Items {
		ids = append(ids, item.SourceID)
	}
	slices.Sort(ids)
	if !slices.Equal(ids, published) || run.Pages != len(published) || run.DistinctRecords != int64(len(published)) {
		t.Fatalf("published %v, want %v: %+v", ids, published, run)
	}
}

func TestScheduledImportStartsOverWhenItsSourceSelectsOtherData(t *testing.T) {
	s := newChangingSource(t, model.Schedule{Every: "1m", Mode: model.ModeFull, MaxPages: 2})
	due, err := s.manager.scheduleDue(s.ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	tick := func() model.Run {
		t.Helper()
		if due, err = s.manager.scheduleDue(s.ctx, due); err != nil {
			t.Fatal(err)
		}
		latest, err := s.db.Runs.LatestRuns(s.ctx, []string{s.provider.ID})
		if err != nil {
			t.Fatal(err)
		}
		return latest[s.provider.ID]
	}
	first := tick()
	collectScheduledAttempt(t, s.ctx, s.manager, s.db, first.ID, model.StatusPaused)
	s.edit(t, func(p *model.Provider) {
		p.URL = strings.Replace(p.URL, "/first", "/second", 1)
		p.Schedule.MaxPages = 5
	})
	if due, err = s.manager.scheduleDue(s.ctx, due); err != nil {
		t.Fatal(err)
	}
	if second := tick(); second.ID != first.ID {
		t.Fatalf("the change created another import: %+v", second)
	}
	finished := collectScheduledAttempt(t, s.ctx, s.manager, s.db, first.ID, model.StatusSucceeded)
	s.expect(t, finished, []string{"second0", "second1", "second2"}, "first0", "first1", "second0", "second1", "second2")
	events, err := s.db.Runs.Events(s.ctx, first.ID, model.ListOptions{})
	if err != nil || !slices.ContainsFunc(events.Items, func(event model.Event) bool {
		return event.Kind == "source_changed" && strings.HasPrefix(event.Message, "Collection starts over")
	}) {
		t.Fatalf("the history does not explain the new start: %+v %v", events, err)
	}
}

func TestRunningImportTakesTheChangesOfItsSourceAtTheNextPage(t *testing.T) {
	for name, test := range map[string]struct {
		change    func(*changingSource, *testing.T)
		published []string
		requests  []string
		attempts  int
	}{
		"other data": {
			change:    (*changingSource).move,
			published: []string{"second0", "second1", "second2"},
			requests:  []string{"first0", "first1", "second0", "second1", "second2"},
			attempts:  2,
		},
		"same data": {
			change: func(s *changingSource, t *testing.T) {
				s.edit(t, func(p *model.Provider) { p.Name, p.RequestInterval = "Renamed source", "2ms" })
			},
			published: []string{"first0", "first1", "first2"},
			requests:  []string{"first0", "first1", "first2"},
			attempts:  2,
		},
		"disabled": {
			change: func(s *changingSource, t *testing.T) {
				s.edit(t, func(p *model.Provider) { p.Name, p.Enabled = "Disabled source", false })
			},
			published: []string{"first0", "first1", "first2"},
			requests:  []string{"first0", "first1", "first2"},
			attempts:  1,
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := newChangingSource(t, model.Schedule{})
			s.during["first1"] = func() { test.change(s, t) }
			run := s.enqueue(t, 0)
			for range test.attempts - 1 {
				collectScheduledAttempt(t, s.ctx, s.manager, s.db, run.ID, model.StatusQueued)
			}
			finished := collectScheduledAttempt(t, s.ctx, s.manager, s.db, run.ID, model.StatusSucceeded)
			s.expect(t, finished, test.published, test.requests...)
			if renamed := finished.ProviderName == s.provider.Name; renamed != (test.attempts > 1) {
				t.Fatalf("import named %q after the change to %q", finished.ProviderName, s.provider.Name)
			}
		})
	}
}

func TestSourceChangeKeepsAManualPauseAndPageBudget(t *testing.T) {
	s := newChangingSource(t, model.Schedule{Every: "1m", Mode: model.ModeFull})
	run := s.enqueue(t, 2)
	s.during["first1"] = func() {
		if _, err := s.manager.Pause(s.ctx, run.ID); err != nil {
			t.Error(err)
		}
		s.move(t)
	}
	held := collectScheduledAttempt(t, s.ctx, s.manager, s.db, run.ID, model.StatusPaused)
	if held.PauseReason != model.PauseManual || !held.PauseRequested || held.Pages != 2 {
		t.Fatalf("the change released a manual pause: %+v", held)
	}
	summaries, err := s.manager.Schedules(s.ctx)
	if err != nil || len(summaries) != 1 || summaries[0].State != "blocked" {
		t.Fatalf("the change released the schedule: %+v %v", summaries, err)
	}
	s.resume(t, run)
	budget := collectScheduledAttempt(t, s.ctx, s.manager, s.db, run.ID, model.StatusPaused)
	if budget.PauseReason != model.PauseBudget || budget.Pages != 2 || budget.MaxPages != 2 {
		t.Fatalf("the change replaced the budget of a manual import: %+v", budget)
	}
	s.resume(t, run)
	finished := collectScheduledAttempt(t, s.ctx, s.manager, s.db, run.ID, model.StatusSucceeded)
	s.expect(t, finished, []string{"second0", "second1", "second2"}, "first0", "first1", "second0", "second1", "second2")
}
