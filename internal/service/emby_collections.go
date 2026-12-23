package service

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/Ferrymania/nook/internal/model"
	"github.com/Ferrymania/nook/internal/repository"
	"gorm.io/gorm"
)

const EmbyCollectionsFolderID = "nook-collections"
const embyManualCollectionPrefix = "boxset~"
const embyTMDbCollectionPrefix = "boxset~tmdb~"

var ErrCollectionForbidden = errors.New("only administrators can manage manual collections")
var ErrCollectionInvalid = errors.New("invalid movie collection")

const collectionMovieKeySQL = `(CASE WHEN media.tm_db_id > 0 THEN 'tmdb:' || media.tm_db_id ELSE 'media:' || media.id END)`

// Follow an existing local row through a rematch. The original work key
// preserves membership when another playable version replaces a removed file.
const collectionMemberKeySQL = `COALESCE((SELECT ` + collectionMovieKeySQL + ` FROM media WHERE media.id = m.media_id AND media.deleted_at IS NULL), m.movie_key)`

func IsEmbyMovieCollection(id string) bool { return strings.HasPrefix(id, embyManualCollectionPrefix) }

type MovieCollectionSummary struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	PosterURL   string `json:"poster_url,omitempty"`
	BackdropURL string `json:"-"`
	CoverItemID string `json:"-"`
	ChildCount  int    `json:"movie_count"`
	Automatic   bool   `json:"automatic"`
}

func (e *EmbyService) collectionMovieQuery(ctx context.Context, userID string) *gorm.DB {
	return e.visibleCollectionMovies(ctx, e.mediaVisibility(ctx, userID))
}

func (e *EmbyService) visibleCollectionMovies(ctx context.Context, visibility MediaVisibility) *gorm.DB {
	q := e.repo.DB.WithContext(ctx).Model(&model.Media{})
	return e.filterMovieItems(ctx, visibility.applyToMedia(q)).
		Where("media.library_id IN (SELECT id FROM libraries WHERE deleted_at IS NULL AND enabled AND LOWER(type) <> 'music')")
}

func (e *EmbyService) collectionSummaries(ctx context.Context, p ItemsParams) ([]MovieCollectionSummary, error) {
	movies := e.collectionMovieQuery(ctx, p.UserID)
	scoped := p.ParentID != "" && p.ParentID != EmbyCollectionsFolderID
	if scoped {
		movies = movies.Where("media.library_id IN ?", e.mergedLibraryIDs(ctx, p.ParentID))
	}
	db := e.repo.DB.WithContext(ctx)
	query := movieCollectionSummaryQuery(db, movies, nil, !scoped && e.playlistAdmin(ctx, p.UserID))
	if len(p.IDs) > 0 {
		query = query.Where("collections.id IN ?", p.IDs)
	}
	if p.SearchTerm != "" {
		query = query.Where("strpos(lower(collections.name), lower(?)) > 0", p.SearchTerm)
	}
	order := "lower(collections.name), collections.id"
	if strings.EqualFold(firstCSVValue(p.SortOrder), "Descending") {
		order = "lower(collections.name) DESC, collections.id"
	}
	var rows []MovieCollectionSummary
	err := query.Order(order).Scan(&rows).Error
	return rows, err
}

func movieCollectionSummaryQuery(db, movies, matching *gorm.DB, includeEmpty bool) *gorm.DB {
	const columns = "media.id, media.tm_db_id, media.poster_url, " + collectionMovieKeySQL + " AS movie_key"
	visible := movies.Select(columns + ", FALSE AS matches")
	if matching != nil {
		visible = visible.Select(columns+", media.id IN (?) AS matches", matching.Select("media.id"))
	}
	manual, auto := movieCollectionGroups(db, visible, includeEmpty)
	if matching != nil {
		manual = manual.Having("BOOL_OR(v.matches)")
		auto = auto.Having("BOOL_OR(v.matches)")
	}
	manual = manual.Select("'" + embyManualCollectionPrefix + "' || c.id AS id, c.name, '' AS poster_url, '' AS backdrop_url, COALESCE(MIN(v.id) FILTER (WHERE v.poster_url <> ''), '') AS cover_item_id, COUNT(DISTINCT v.movie_key) AS child_count, FALSE AS automatic")
	auto = auto.Select("'" + embyTMDbCollectionPrefix + "' || c.collection_id AS id, MAX(c.name) AS name, MAX(c.poster_url) AS poster_url, MAX(c.backdrop_url) AS backdrop_url, COALESCE(MIN(v.id) FILTER (WHERE v.poster_url <> ''), '') AS cover_item_id, COUNT(DISTINCT c.movie_id) AS child_count, TRUE AS automatic")
	return db.Table("(? UNION ALL ?) AS collections", manual, auto)
}

// Lists and counts use the same visibility and minimum membership rules.
func movieCollectionGroups(db, visible *gorm.DB, includeEmpty bool) (*gorm.DB, *gorm.DB) {
	manual := db.Table("movie_collections AS c").
		Joins("LEFT JOIN movie_collection_members AS m ON m.collection_id = c.id").
		Joins("LEFT JOIN (?) AS v ON v.movie_key = "+collectionMemberKeySQL, visible).
		Where("c.deleted_at IS NULL").Group("c.id, c.name")
	if !includeEmpty {
		manual = manual.Having("COUNT(v.id) > 0")
	}
	auto := db.Table("tm_db_movie_collections AS c").
		Joins("JOIN (?) AS v ON v.tm_db_id = c.movie_id", visible).
		Where("c.collection_id > 0").Group("c.collection_id").Having("COUNT(DISTINCT c.movie_id) >= 2")
	return manual, auto
}

func (e *EmbyService) collectionCount(ctx context.Context, userID string) (int, error) {
	return cachedEmbyCount(ctx, e, embyCollectionCountPrefix, userID, func(ctx context.Context, scope embyVisibilityCacheEntry) (int, error) {
		db := e.repo.DB.WithContext(ctx)
		visible := e.visibleCollectionMovies(ctx, scope.visibility).Select("media.id, media.tm_db_id, " + collectionMovieKeySQL + " AS movie_key")
		manual, auto := movieCollectionGroups(db, visible, scope.admin)
		var count int64
		err := db.Table("(? UNION ALL ?) AS collections", manual.Select("1"), auto.Select("1")).Count(&count).Error
		return int(count), err
	})
}

func (e *EmbyService) collectionsFolder(ctx context.Context, userID string) (map[string]any, error) {
	count, err := e.collectionCount(ctx, userID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"Id": EmbyCollectionsFolderID, "Name": "合集", "Type": "CollectionFolder", "CollectionType": "boxsets", "IsFolder": true, "ServerId": embyServerID, "ChildCount": count}, nil
}

func (e *EmbyService) collectionList(ctx context.Context, p ItemsParams) (map[string]any, error) {
	rows, err := e.collectionSummaries(ctx, p)
	if err != nil {
		return nil, err
	}
	admin := e.playlistAdmin(ctx, p.UserID)
	items := make([]map[string]any, 0, len(rows))
	for _, row := range pageSlice(rows, p.StartIndex, p.Limit) {
		items = append(items, row.payload(admin))
	}
	return map[string]any{"Items": items, "TotalRecordCount": int64(len(rows)), "StartIndex": p.StartIndex}, nil
}

func (e *EmbyService) collectionItem(ctx context.Context, userID, id string) (map[string]any, error) {
	rows, err := e.collectionSummaries(ctx, ItemsParams{UserID: userID, IDs: []string{id}})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0].payload(e.playlistAdmin(ctx, userID)), nil
}

func (r MovieCollectionSummary) payload(admin bool) map[string]any {
	editable := admin && !r.Automatic
	item := map[string]any{
		"Id": r.ID, "Name": r.Name, "SortName": r.Name, "Type": "BoxSet", "MediaType": "Video", "IsFolder": true,
		"ServerId": embyServerID, "ParentId": EmbyCollectionsFolderID, "ChildCount": r.ChildCount, "RecursiveItemCount": r.ChildCount,
		"CanDelete": editable, "CanEditItems": editable, "UserData": emptyUserData(),
	}
	if r.PosterURL != "" {
		item["ImageTags"] = map[string]string{"Primary": embySeriesArtworkTag(r.ID, "-collection", r.PosterURL)}
	} else if r.CoverItemID != "" {
		item["PrimaryImageItemId"] = r.CoverItemID
		item["ImageTags"] = map[string]string{"Primary": r.CoverItemID}
	}
	if r.BackdropURL != "" {
		item["BackdropImageTags"] = []string{embySeriesArtworkTag(r.ID, "-collection-backdrop", r.BackdropURL)}
	}
	return item
}

func (e *EmbyService) collectionMembers(ctx context.Context, p ItemsParams) (map[string]any, error) {
	item, err := e.collectionItem(ctx, p.UserID, p.ParentID)
	if err != nil {
		return nil, err
	}
	if item == nil {
		return emptyItemsEnvelope(p.StartIndex), nil
	}
	if len(p.IncludeItemTypes) > 0 && !containsItemType(p.IncludeItemTypes, "Movie") && !containsItemType(p.IncludeItemTypes, "Video") {
		return emptyItemsEnvelope(p.StartIndex), nil
	}
	q := withCollectionMembers(e.collectionMovieQuery(ctx, p.UserID), p.ParentID)
	if len(p.IDs) > 0 {
		q = q.Where("media.id IN ?", p.IDs)
	}
	if p.SearchTerm != "" {
		op := repository.LikeOperator(e.repo.DB)
		term := "%" + p.SearchTerm + "%"
		q = q.Where("(media.title "+op+" ? OR media.original_name "+op+" ?)", term, term)
	}
	q = p.applyMedia(parseEmbyProviderIDFilter(p.AnyProviderIDEquals).applyToMedia(q))
	var rows []model.Media
	desc := strings.EqualFold(firstCSVValue(p.SortOrder), "Descending")
	order := mediaReleaseOrderSQL(desc)
	if sort := primarySupportedEmbySort(p.SortBy, false); sort == "sortname" || sort == "name" {
		order = "lower(media.title)"
		if desc {
			order += " DESC"
		}
	}
	if err := q.Order(order).Order("media.id").Find(&rows).Error; err != nil {
		return nil, err
	}
	rows = distinctCollectionMovies(rows)
	items, err := e.payloadsForDistinctMedia(ctx, pageSlice(rows, p.StartIndex, p.Limit), p.UserID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"Items": items, "TotalRecordCount": int64(len(rows)), "StartIndex": p.StartIndex}, nil
}

func withCollectionMembers(q *gorm.DB, collectionID string) *gorm.DB {
	if auto, ok := strings.CutPrefix(collectionID, embyTMDbCollectionPrefix); ok {
		id, _ := strconv.Atoi(auto)
		return q.Where("media.tm_db_id IN (SELECT movie_id FROM tm_db_movie_collections WHERE collection_id = ?)", id)
	}
	id := strings.TrimPrefix(collectionID, embyManualCollectionPrefix)
	return q.Where(collectionMovieKeySQL+" IN (SELECT "+collectionMemberKeySQL+" FROM movie_collection_members AS m WHERE m.collection_id = ?)", id)
}

func collectionMovieKey(m model.Media) string {
	if m.TMDbID > 0 {
		return "tmdb:" + strconv.Itoa(m.TMDbID)
	}
	return "media:" + m.ID
}

func distinctCollectionMovies(rows []model.Media) []model.Media {
	seen := make(map[string]int, len(rows))
	out := make([]model.Media, 0, len(rows))
	for _, row := range rows {
		key := collectionMovieKey(row)
		if i, ok := seen[key]; ok {
			if preferMediaVersion(row, out[i]) {
				out[i] = row
			}
			continue
		}
		seen[key] = len(out)
		out = append(out, row)
	}
	return out
}

func (e *EmbyService) collectionArtwork(ctx context.Context, id, imageType string) (string, error) {
	raw, ok := strings.CutPrefix(id, embyTMDbCollectionPrefix)
	if !ok {
		return "", nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return "", nil
	}
	var art struct{ PosterURL, BackdropURL string }
	err = e.repo.DB.WithContext(ctx).Model(&model.TMDbMovieCollection{}).Select("MAX(poster_url) AS poster_url, MAX(backdrop_url) AS backdrop_url").Where("collection_id = ?", n).Scan(&art).Error
	if strings.EqualFold(imageType, "Backdrop") {
		return firstText(art.BackdropURL, art.PosterURL), err
	}
	return firstText(art.PosterURL, art.BackdropURL), err
}

func collectionName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 128 {
		return "", ErrCollectionInvalid
	}
	return name, nil
}

func cleanCollectionIDs(ids []string) ([]string, error) {
	ids = deduplicateNonEmpty(ids)
	if len(ids) > 1000 || slices.ContainsFunc(ids, func(id string) bool { return len(id) > 128 }) {
		return nil, ErrCollectionInvalid
	}
	return ids, nil
}
