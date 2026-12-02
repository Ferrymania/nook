package service

import (
	"context"
	"slices"
	"strings"

	"github.com/Ferrymania/nook/internal/model"
	"gorm.io/gorm"
)

// These filters narrow the visible catalogue; they never replace user policy.
type EmbyCatalogueFilter struct {
	OfficialRatings   []string
	HasOfficialRating *bool
	Person            string
	PersonIDs         []string
	PersonTypes       []string
	workKeys          map[string]bool
}

func (f EmbyCatalogueFilter) hasPerson() bool {
	return f.Person != "" || len(f.PersonIDs) > 0 || len(f.PersonTypes) > 0
}
func (f EmbyCatalogueFilter) catalogueFiltered() bool {
	return f.HasOfficialRating != nil || len(f.OfficialRatings) > 0 || f.hasPerson()
}
func (f EmbyCatalogueFilter) matchesRating(raw string) bool {
	value := strings.TrimSpace(raw)
	return (f.HasOfficialRating == nil || *f.HasOfficialRating == (value != "")) && (len(f.OfficialRatings) == 0 || containsItemType(f.OfficialRatings, value))
}

func (f EmbyCatalogueFilter) applyRating(q *gorm.DB) *gorm.DB {
	const rating = "UPPER(TRIM(COALESCE(media.official_rating, '')))"
	if f.HasOfficialRating != nil {
		if *f.HasOfficialRating {
			q = q.Where(rating + " <> ''")
		} else {
			q = q.Where(rating + " = ''")
		}
	}
	if len(f.OfficialRatings) > 0 {
		values := make([]string, 0, len(f.OfficialRatings))
		for _, v := range f.OfficialRatings {
			values = append(values, strings.ToUpper(strings.TrimSpace(v)))
		}
		q = q.Where(rating+" IN ?", values)
	}
	return q
}

func (f EmbyCatalogueFilter) applyMedia(q *gorm.DB) *gorm.DB {
	q = f.applyRating(q)
	if f.hasPerson() {
		keys := make([]string, 0, len(f.workKeys))
		for key := range f.workKeys {
			keys = append(keys, key)
		}
		q = q.Where(embyIndexedKeySQL+" IN ?", keys)
	}
	return q
}

func (f EmbyCatalogueFilter) matchesMedia(m *model.Media) bool {
	return f.matchesRating(m.OfficialRating) && (!f.hasPerson() || f.matchesWork(m))
}

func (f EmbyCatalogueFilter) matchesWork(m *model.Media) bool {
	return f.workKeys[embyMediaPeopleCacheKey(m)] || f.workKeys[localPeopleKey(m)]
}

func (f EmbyCatalogueFilter) matchesSeries(group embySeriesGroup) bool {
	if !f.matchesRating(group.OfficialRating) {
		return false
	}
	if !f.hasPerson() {
		return true
	}
	return slices.ContainsFunc(group.Episodes, func(m model.Media) bool { return f.matchesWork(&m) })
}

func (f EmbyCatalogueFilter) filterSeries(groups []embySeriesGroup) []embySeriesGroup {
	if !f.catalogueFiltered() {
		return groups
	}
	return slices.DeleteFunc(groups, func(g embySeriesGroup) bool { return !f.matchesSeries(g) })
}

func (f EmbyCatalogueFilter) matchesItem(item map[string]any) bool {
	if !f.matchesRating(anyString(item["OfficialRating"])) {
		return false
	}
	if !f.hasPerson() {
		return true
	}
	people, _ := item["People"].([]map[string]any)
	return slices.ContainsFunc(people, f.matchesPerson)
}
func (f EmbyCatalogueFilter) matchesPerson(person map[string]any) bool {
	return (f.Person == "" || strings.EqualFold(f.Person, anyString(person["Name"]))) &&
		(len(f.PersonIDs) == 0 || containsItemType(f.PersonIDs, anyString(person["Id"]))) &&
		(len(f.PersonTypes) == 0 || containsItemType(f.PersonTypes, anyString(person["Type"])))
}

// Limit the outer credits query to work keys belonging to visible library items.
func (e *EmbyService) catalogueMedia(ctx context.Context, p ItemsParams) *gorm.DB {
	q := e.applyUserMediaVisibility(ctx, e.repo.DB.WithContext(ctx).Model(&model.Media{}), p.UserID)
	if p.ParentID != "" {
		q = q.Where("media.library_id IN ? OR media.series_id = ? OR media.id = ?", e.mergedLibraryIDs(ctx, p.ParentID), p.ParentID, p.ParentID)
	}
	movies := containsItemType(p.IncludeItemTypes, "Movie")
	series := containsItemType(p.IncludeItemTypes, "Series") || containsItemType(p.IncludeItemTypes, "Episode")
	if movies && !series {
		q = e.filterMovieItems(ctx, q)
	}
	if series && !movies {
		q = q.Where("media.season_num > 0 OR media.episode_num > 0")
	}
	return q
}

func (e *EmbyService) resolvePersonFilter(ctx context.Context, p *ItemsParams) error {
	if !p.hasPerson() {
		return nil
	}
	scope := ItemsParams{UserID: p.UserID, EmbyCatalogueFilter: EmbyCatalogueFilter{Person: p.Person, PersonIDs: p.PersonIDs, PersonTypes: p.PersonTypes}}
	var keys []string
	err := e.creditQuery(ctx, scope).Distinct("w.source_key").Pluck("w.source_key", &keys).Error
	if err != nil {
		return err
	}
	p.workKeys = make(map[string]bool, len(keys))
	for _, key := range keys {
		p.workKeys[key] = true
	}
	return nil
}

func (e *EmbyService) OfficialRatings(ctx context.Context, p ItemsParams) (map[string]any, error) {
	ctx = WithContentRatingPolicy(ctx, e.mediaVisibility(ctx, p.UserID).ContentRatingPolicy)
	if err := e.resolvePersonFilter(ctx, &p); err != nil {
		return nil, err
	}

	names := map[string]bool{}
	if len(p.IncludeItemTypes) == 0 || !containsItemType(p.IncludeItemTypes, "Series") ||
		containsItemType(p.IncludeItemTypes, "Movie") || containsItemType(p.IncludeItemTypes, "Episode") {
		const rating = "UPPER(TRIM(media.official_rating))"
		var mediaNames []string
		if err := p.applyMedia(e.catalogueMedia(ctx, p)).Where("TRIM(media.official_rating) <> ''").
			Distinct(rating).Pluck(rating, &mediaNames).Error; err != nil {
			return nil, err
		}
		for _, name := range mediaNames {
			names[name] = true
		}
	}
	if len(p.IncludeItemTypes) == 0 || containsItemType(p.IncludeItemTypes, "Series") {
		var rows []model.Media
		if err := e.catalogueMedia(ctx, p).
			Where("(media.season_num > 0 OR media.episode_num > 0)").
			Select("media.id, media.library_id, media.series_id, media.title, media.original_name, media.path, media.scrape_status, media.tm_db_id, media.season_num, media.episode_num, media.episode_fraction, media.created_at, media.official_rating, media.content_rating_level").
			Order("media.id").Limit(embySeriesGroupingLimit).Find(&rows).Error; err != nil {
			return nil, err
		}
		ctx = e.withPayloadCache(ctx)
		e.prefetchPayloadCache(ctx, rows)
		for _, group := range p.filterSeries(e.seriesGroupsFromMedia(ctx, rows)) {
			if name := strings.ToUpper(strings.TrimSpace(group.OfficialRating)); name != "" {
				names[name] = true
			}
		}
	}
	search := strings.ToLower(p.SearchTerm)
	ordered := make([]string, 0, len(names))
	for name := range names {
		if strings.Contains(strings.ToLower(name), search) {
			ordered = append(ordered, name)
		}
	}
	slices.Sort(ordered)
	if strings.EqualFold(firstCSVValue(p.SortOrder), "Descending") {
		slices.Reverse(ordered)
	}

	items := make([]map[string]any, 0, len(ordered))
	for _, name := range pageSlice(ordered, p.StartIndex, p.Limit) {
		items = append(items, map[string]any{"Name": name})
	}
	return map[string]any{"Items": items, "TotalRecordCount": len(ordered), "StartIndex": max(0, p.StartIndex)}, nil
}
