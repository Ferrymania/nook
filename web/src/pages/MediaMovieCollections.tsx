import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { Layers } from 'lucide-react'

import { libraryCollectionPath, movieCollectionsAPI, type MovieCollection } from '../api/movieCollections'
import type { Media } from '../types'
import { isEpisodeLike } from '../utils/groupSeries'
import { MovieCollectionDialog } from './MovieCollectionDialog'

export function MediaMovieCollections({ media, isAdmin }: { media: Media; isAdmin: boolean }) {
  const libraryID = media.display_library_id || media.library_id
  const enabled = Boolean(libraryID && !media.series_id && !isEpisodeLike(media))
  const [collections, setCollections] = useState<MovieCollection[]>()
  const [editing, setEditing] = useState(false)
  const [revision, setRevision] = useState(0)

  useEffect(() => {
    if (!enabled) return
    const controller = new AbortController()
    movieCollectionsAPI.list(libraryID, { mediaID: media.id, signal: controller.signal }).then(setCollections)
      .catch(() => { if (!controller.signal.aborted) setCollections(undefined) })
    return () => controller.abort()
  }, [enabled, libraryID, media.id, revision])

  if (!enabled || !collections || (!isAdmin && collections.length === 0)) return null

  return (
    <>
      {isAdmin && (
        <button type="button" className="btn-outline min-h-11 gap-2" onClick={() => setEditing(true)} aria-haspopup="dialog" aria-label="加入合集" title="加入合集">
          <Layers size={16} aria-hidden="true" /><span>加入合集</span>
        </button>
      )}
      {collections.length > 0 && (
        <div className="col-span-full flex basis-full flex-wrap items-center gap-2 pt-1">
          <h2 className="text-sm font-semibold text-(--app-text)">所属合集</h2>
          {collections.map(collection => (
            <Link key={collection.id} to={libraryCollectionPath(libraryID, collection.id)} className="btn-outline min-h-9 gap-1.5 text-xs">
              <Layers size={14} />{collection.name}
            </Link>
          ))}
        </div>
      )}
      {editing && isAdmin && (
        <MovieCollectionDialog
          libraryID={libraryID} movie={media} memberships={collections}
          onClose={() => setEditing(false)} onSaved={() => setRevision(value => value + 1)}
        />
      )}
    </>
  )
}
