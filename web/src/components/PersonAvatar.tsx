import { UserRound } from 'lucide-react'
import { useState } from 'react'

import { ARTWORK, imageURL } from '../api/client'

export function PersonAvatar({ name, src, className, compact }: {
  name: string
  src?: string
  className?: string
  compact?: boolean
}) {
  return (
    <div className={`grid shrink-0 place-items-center overflow-hidden bg-(--app-panel-soft) text-(--app-muted) ${className ?? ''}`}>
      <PersonAvatarImage key={src} name={name} src={src} compact={compact} />
    </div>
  )
}

function PersonAvatarImage({ name, src, compact }: { name: string; src?: string; compact?: boolean }) {
  const [failed, setFailed] = useState(false)
  if (!src || failed) return <UserRound size={compact ? 16 : 36} aria-hidden="true" />
  return (
    <img
      src={imageURL(src, undefined, compact ? ARTWORK.posterTiny : ARTWORK.posterCard)}
      alt={compact ? '' : name}
      loading="lazy"
      className="h-full w-full object-cover"
      onError={() => setFailed(true)}
    />
  )
}
