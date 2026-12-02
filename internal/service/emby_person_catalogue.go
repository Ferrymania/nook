package service

import (
	"context"
	"sort"
	"strings"

	"github.com/Ferrymania/nook/internal/model"
	"gorm.io/gorm"
)

func embyIsPersonID(id string) bool {
	return strings.HasPrefix(id, tmdbPersonIDPrefix) || strings.HasPrefix(id, "person-")
}

func (e *EmbyService) Persons(ctx context.Context, p ItemsParams) (map[string]any, error) {
	q := e.creditQuery(ctx, p)
	if p.SearchTerm != "" {
		q = q.Where("strpos(lower(credit->>'Name'),lower(?)) > 0", p.SearchTerm)
	}
	q = q.Select("credit->>'Id' AS id, min(credit->>'Name') AS name, max(credit->>'PrimaryImageTag') AS image_tag").Group("credit->>'Id'")
	list := e.repo.DB.WithContext(ctx).Table("(?) AS persons", q)
	var total int64
	if err := list.Count(&total).Error; err != nil {
		return nil, err
	}
	order := "lower(name), id"
	if strings.EqualFold(p.SortOrder, "Descending") {
		order = "lower(name) DESC, id"
	}
	var rows []catalogueCredit
	limit := p.Limit
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	if err := list.Order(order).Offset(max(0, p.StartIndex)).Limit(limit).Scan(&rows).Error; err != nil {
		return nil, err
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
	return map[string]any{"Items": items, "TotalRecordCount": total, "StartIndex": max(0, p.StartIndex)}, nil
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
