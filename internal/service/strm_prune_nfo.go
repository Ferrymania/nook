package service

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Assign each sidecar to its last stale link in removal order. If removing an
// earlier version fails or is canceled, later versions keep the shared NFO.
func (st *strmSyncState) orphanNFOsByLastLink(staleLinks, liveMedia []string) (map[string][]string, error) {
	lastOwner := make(map[string]string)
	affectedDirs := make(map[string]bool)
	for _, link := range staleLinks {
		dir := filepath.Dir(link)
		affectedDirs[dir] = true
		for _, stem := range mediaSidecarBaseVariants(link) {
			lastOwner[filepath.Join(dir, strings.ToLower(stem)+".nfo")] = link
		}
	}

	// Remote versions still own their sidecars if writing a local STRM failed.
	for path := range st.seenVideoTarget {
		liveMedia = append(liveMedia, path)
	}
	hasLiveMedia := make(map[string]bool)
	root := filepath.Clean(st.p.LocalPath)
	for _, path := range liveMedia {
		dir := filepath.Dir(path)
		if affectedDirs[dir] {
			hasLiveMedia[dir] = true
			delete(lastOwner, filepath.Join(dir, "movie.nfo"))
			for _, stem := range mediaSidecarBaseVariants(path) {
				delete(lastOwner, filepath.Join(dir, strings.ToLower(stem)+".nfo"))
			}
		}
		// Series and movie readers also use directory-named NFOs. Series
		// metadata can belong to episodes in a subdirectory.
		for parent := dir; ; parent = filepath.Dir(parent) {
			if affectedDirs[parent] {
				delete(lastOwner, filepath.Join(parent, strings.ToLower(filepath.Base(parent))+".nfo"))
				if _, season := seasonFromDir(filepath.Base(parent)); season {
					delete(lastOwner, filepath.Join(parent, strings.ToLower(filepath.Base(filepath.Dir(parent)))+".nfo"))
				}
			}
			if parent == root || parent == filepath.Dir(parent) {
				break
			}
		}
	}
	result := make(map[string][]string)
	for dir := range affectedDirs {
		if err := st.ctx.Err(); err != nil {
			return nil, err
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, fmt.Errorf("检查同目录的 NFO 失败 %s：%w", dir, err)
		}
		var nfos []os.DirEntry
		for _, entry := range entries {
			if !entry.IsDir() && strings.EqualFold(filepath.Ext(entry.Name()), ".nfo") {
				nfos = append(nfos, entry)
			}
		}
		// In a non-collection movie folder the reader can use its only NFO
		// even for a remaining version with a different release name.
		_, seasonDir := seasonFromDir(filepath.Base(dir))
		if len(nfos) == 1 && hasLiveMedia[dir] && dir != root && !seasonDir && !isMediaCollectionFolder(filepath.Base(dir)) {
			continue
		}
		for _, entry := range nfos {
			name := strings.ToLower(entry.Name())
			switch name {
			case "tvshow.nfo", "series.nfo", "season.nfo":
				continue
			}
			if owner := lastOwner[filepath.Join(dir, name)]; owner != "" && entry.Type().IsRegular() {
				result[owner] = append(result[owner], filepath.Join(dir, entry.Name()))
			}
		}
	}
	return result, nil
}
