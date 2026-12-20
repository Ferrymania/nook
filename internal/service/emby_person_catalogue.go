package service

import (
	"context"
	"sort"
	"strings"

	"github.com/Ferrymania/nook/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func embyIsPersonID(id string) bool {
	return strings.HasPrefix(id, tmdbPersonIDPrefix) || strings.HasPrefix(id, "person-")
}

func (e *EmbyService) Persons(ctx context.Context, p ItemsParams) (map[string]any, error) {
	if p.Limit <= 0 || p.Limit > 500 {
		p.Limit = 50
	}
	p.StartIndex = max(0, p.StartIndex)
	items, total, err := e.listPersons(ctx, p)
	if err != nil {
		return nil, err
	}
	return map[string]any{"Items": items, "TotalRecordCount": total, "StartIndex": p.StartIndex}, nil
}

func (p ItemsParams) isMixedPersonSearch() bool {
	return p.SearchTerm != "" && len(p.IncludeItemTypes) > 1 && containsItemType(p.IncludeItemTypes, "Person") &&
		len(p.IDs) == 0 && p.AnyProviderIDEquals == "" && len(p.Filters) == 0
}

func (e *EmbyService) withPersonSearchResults(ctx context.Context, p ItemsParams, media map[string]any) (map[string]any, error) {
	mediaItems, _ := media["Items"].([]map[string]any)
	mediaTotal := len(mediaItems)
	switch count := media["TotalRecordCount"].(type) {
	case int:
		mediaTotal = count
	case int64:
		mediaTotal = int(count)
	}

	// People follow the media results in the same pagination window. Use the
	// full visible cast catalogue because Person is its own result type.
	peoplePage := p
	peoplePage.IncludeItemTypes = []string{"Person"}
	peoplePage.StartIndex = max(0, p.StartIndex-mediaTotal)
	peoplePage.Limit = max(0, p.Limit-len(mediaItems))
	people, peopleTotal, err := e.listPersons(ctx, peoplePage)
	if err != nil {
		return nil, err
	}
	items := make([]map[string]any, 0, len(mediaItems)+len(people))
	items = append(items, mediaItems...)
	items = append(items, people...)
	return map[string]any{"Items": items, "TotalRecordCount": int64(mediaTotal) + peopleTotal, "StartIndex": p.StartIndex}, nil
}

func (e *EmbyService) listPersons(ctx context.Context, p ItemsParams) ([]map[string]any, int64, error) {
	order := "lower(name), id"
	if strings.EqualFold(p.SortOrder, "Descending") {
		order = "lower(name) DESC, id"
	}
	rows, total, err := queryPeoplePage(e.repo.DB.WithContext(ctx), e.creditQuery(ctx, p), p.SearchTerm, p.StartIndex, p.Limit, clause.Expr{SQL: order})
	if err != nil {
		return nil, 0, err
	}
	items := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		person := map[string]any{"Id": row.ID, "Name": row.Name, "Type": "Person", "ServerId": embyServerID, "IsFolder": false}
		if row.ImageTag != "" {
			person["PrimaryImageTag"] = row.ImageTag
			person["ImageTags"] = map[string]string{"Primary": row.ImageTag}
		}
		items = append(items, person)
	}
	return items, total, nil
}

func queryPeoplePage(db, credits *gorm.DB, search string, offset, limit int, order clause.Expr) ([]catalogueCredit, int64, error) {
	if search != "" {
		credits = credits.Where("strpos(lower(credit->>'Name'), lower(?)) > 0", search)
	}
	grouped := credits.Select("credit->>'Id' AS id, min(credit->>'Name') AS name, max(credit->>'PrimaryImageTag') AS image_tag").
		Group("credit->>'Id'")
	// Expand and group the visible credits once. Anchor the join on the count
	// so an empty page (including a media-only mixed page) still has a total.
	var page []struct {
		Person catalogueCredit `gorm:"embedded"`
		Total  int64
	}
	err := db.Raw(`
		WITH persons AS MATERIALIZED (?)
		SELECT page.*, counts.total
		FROM (SELECT count(*) AS total FROM persons) AS counts
		LEFT JOIN (SELECT * FROM persons ORDER BY ? LIMIT ? OFFSET ?) AS page ON true
		ORDER BY ?`, grouped, order, limit, offset, order).Scan(&page).Error
	if err != nil || len(page) == 0 {
		return nil, 0, err
	}
	total := page[0].Total
	if limit == 0 || int64(offset) >= total {
		return nil, total, nil
	}
	rows := make([]catalogueCredit, len(page))
	for i := range page {
		rows[i] = page[i].Person
	}
	return rows, total, nil
}

func (e *EmbyService) Person(ctx context.Context, nameOrID, userID string) (map[string]any, error) {
	p := ItemsParams{UserID: userID, Limit: 1}
	if embyIsPersonID(nameOrID) {
		p.PersonIDs = []string{nameOrID}
	} else {
		p.Person = nameOrID
	}
	out, err := e.Persons(ctx, p)
	if err != nil {
		return nil, err
	}
	items := out["Items"].([]map[string]any)
	if len(items) == 0 {
		return nil, nil
	}
	return items[0], nil
}

type embyCreditList struct {
	PersonType string
	Items      []map[string]any
}

func (e *EmbyService) PersonCredits(ctx context.Context, id, userID string) ([]embyCreditList, error) {
	p := ItemsParams{UserID: userID}
	p.PersonIDs = []string{id}
	credits, err := e.catalogueCredits(ctx, p)
	if err != nil {
		return nil, err
	}
	if len(credits) == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	byKey := map[string][]catalogueCredit{}
	for _, credit := range credits {
		byKey[credit.SourceKey] = append(byKey[credit.SourceKey], credit)
	}
	keys := make([]string, 0, len(byKey))
	for key := range byKey {
		keys = append(keys, key)
	}
	var rows []struct {
		model.Media
		SourceKey string
	}
	if err := e.catalogueMedia(ctx, p).Select("media.*, "+embyIndexedKeySQL+" AS source_key").Where(embyIndexedKeySQL+" IN ?", keys).Order("media.title,media.id").Find(&rows).Error; err != nil {
		return nil, err
	}
	ctx = e.withPayloadCache(ctx)
	mediaRows := make([]model.Media, 0, len(rows))
	for _, row := range rows {
		mediaRows = append(mediaRows, row.Media)
	}
	e.prefetchPayloadCache(ctx, mediaRows)
	byType := map[string][]map[string]any{}
	type creditID struct{ kind, work string }
	seen := map[creditID]bool{}
	for i := range rows {
		m := &rows[i].Media
		kind, name, itemID, key := "Movie", m.Title, m.ID, embyMediaPeopleCacheKey(m)
		if e.mediaShouldBeEpisode(ctx, m) {
			kind, name = "Series", e.seriesNameForMedia(ctx, m)
			itemID = e.seriesIDForMedia(ctx, m)
			key = itemID
		} else if m.TMDbID <= 0 {
			key = e.mediaVersionKey(ctx, m)
		}
		for _, credit := range byKey[rows[i].SourceKey] {
			identity := creditID{credit.PersonType, key}
			if seen[identity] {
				continue
			}
			seen[identity] = true
			byType[credit.PersonType] = append(byType[credit.PersonType], map[string]any{
				"Name": name, "Id": itemID, "Type": kind, "ProductionYear": m.Year, "ProviderIds": embyMediaProviderIDs(m),
				"PersonType": credit.PersonType, "Role": credit.Role,
			})
		}
	}
	lists := make([]embyCreditList, 0, len(byType))
	for kind, items := range byType {
		sort.SliceStable(items, func(i, j int) bool { return anyString(items[i]["Name"]) < anyString(items[j]["Name"]) })
		lists = append(lists, embyCreditList{kind, items})
	}
	sort.Slice(lists, func(i, j int) bool { return lists[i].PersonType < lists[j].PersonType })
	return lists, nil
}
