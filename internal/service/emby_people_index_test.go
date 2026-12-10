package service

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Ferrymania/nook/internal/model"
)

func TestEmbyIndexBackfillsExistingPeopleAndKeepsLocalCreditsFileSpecific(t *testing.T) {
	e := newTestEmbyService(t)
	dir := t.TempDir()
	makeFile := func(id, name string, tmdb int) model.Media {
		m := model.Media{Base: model.Base{ID: id}, Title: id, Path: filepath.Join(dir, id+".mkv"), TMDbID: tmdb}
		if err := e.repo.DB.Create(&m).Error; err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, id+".nfo"), []byte("<movie><actor><name>"+name+"</name></actor></movie>"), 0600); err != nil {
			t.Fatal(err)
		}
		return m
	}
	a := makeFile("edition-a", "Alice", 20)
	b := makeFile("edition-b", "Bob", 20)
	c := makeFile("old-nfo", "Carol", 0)
	for _, want := range []int{2, 2, 0} {
		n, err := e.indexPeoplePage(t.Context(), catalogueIndexScope{}, false)
		if err != nil || n != want {
			t.Fatalf("indexed %d want %d: %v", n, want, err)
		}
	}
	p := ItemsParams{EmbyCatalogueFilter: EmbyCatalogueFilter{Person: "Alice"}}
	if err := e.resolvePersonFilter(t.Context(), &p); err != nil {
		t.Fatal(err)
	}
	if !p.matchesMedia(&a) || p.matchesMedia(&b) || p.matchesMedia(&c) {
		t.Fatalf("file credits leaked across versions: %v", p.workKeys)
	}
	// After restart, a detail click and the filmography must use the same IDs
	// even when the original NFO is no longer available.
	if err := os.Remove(filepath.Join(dir, "edition-a.nfo")); err != nil {
		t.Fatal(err)
	}
	fresh := NewEmbyService(e.cfg, e.log, e.repo)
	people := fresh.resolveMediaPeople(t.Context(), &a)
	if len(people) != 1 || people[0]["Id"] != embyPersonID("Alice", "Actor") {
		t.Fatal(people)
	}
	remote := []map[string]any{newTMDbPerson(77, "New Actor", "Actor", "Lead", "")}
	if err := e.saveWorkPeople(t.Context(), model.EmbyWorkPeople{SourceKey: embyMediaPeopleCacheKey(&a), People: remote, CheckedAt: time.Now(), RefreshAt: time.Now()}, false); err != nil {
		t.Fatal(err)
	}
	if err := e.saveWorkPeople(t.Context(), model.EmbyWorkPeople{SourceKey: embyMediaPeopleCacheKey(&a), CheckedAt: time.Now(), RefreshAt: time.Now().Add(time.Minute)}, true); err != nil {
		t.Fatal(err)
	}
	if err := e.resolvePersonFilter(t.Context(), &p); err != nil || len(p.workKeys) != 0 {
		t.Fatalf("obsolete local credits still visible: %v %v", p.workKeys, err)
	}
	people = fresh.resolveMediaPeople(t.Context(), &a)
	if len(people) != 1 || people[0]["Id"] != tmdbPersonID(77) {
		t.Fatalf("detail must prefer the newly indexed provider credits: %v", people)
	}
	p.Person = "New Actor"
	if err := e.resolvePersonFilter(t.Context(), &p); err != nil || !p.matchesMedia(&a) || !p.matchesMedia(&b) {
		t.Fatalf("canonical credits lost on retry: %v %v", p.workKeys, err)
	}
}
