package service

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Ferrymania/nook/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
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

func TestPeoplePageUsesOneQuery(t *testing.T) {
	db := newServiceTestDB(t)
	media := []model.Media{
		{Base: model.Base{ID: "one"}, Path: "/one.mkv"},
		{Base: model.Base{ID: "two"}, Path: "/two.mkv"},
	}
	if err := db.Create(&media).Error; err != nil {
		t.Fatal(err)
	}
	actor := map[string]any{"Id": "a", "Name": "Alice"}
	works := []model.EmbyWorkPeople{
		{SourceKey: "media:one", People: []map[string]any{actor, {"Id": "b", "Name": "Alison"}}},
		{SourceKey: "media:two", People: []map[string]any{actor}},
	}
	if err := db.Create(&works).Error; err != nil {
		t.Fatal(err)
	}

	queries := 0
	count := func(tx *gorm.DB) {
		if !tx.DryRun {
			queries++
		}
	}
	if err := db.Callback().Query().After("gorm:query").Register("test:people_query", count); err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Row().After("gorm:row").Register("test:people_row", count); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		search        string
		offset, limit int
		total         int64
		ids           []string
	}{
		{"ALI", 0, 2, 2, []string{"b", "a"}},
		{"ali", 1, 1, 2, []string{"a"}},
		{"ali", 3, 1, 2, nil},
		{"ali", 0, 0, 2, nil},
		{"missing", 0, 1, 0, nil},
	} {
		queries = 0
		credits := indexedCredits(db, db.Model(&model.Media{}), EmbyCatalogueFilter{})
		rows, total, err := queryPeoplePage(db, credits, tc.search, tc.offset, tc.limit, clause.Expr{SQL: "lower(name) DESC, id"})
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, row := range rows {
			ids = append(ids, row.ID)
		}
		if queries != 1 || total != tc.total || !slices.Equal(ids, tc.ids) {
			t.Errorf("%+v: queries=%d total=%d ids=%v", tc, queries, total, ids)
		}
	}
}
