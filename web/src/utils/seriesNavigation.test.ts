import { groupLibraryEpisodes, seriesCardLink, type SeriesCard } from './groupSeries'
import { continueWatchingLink, favouriteMediaLink } from './mediaNavigation'
import { hasDetailEpisodes } from '../pages/MediaDetailPageModel'
import type { Media } from '../types'

function check(name: string, condition: boolean) {
  if (!condition) throw new Error(`seriesNavigation: ${name}`)
}

const episode = {
  id: 'episode & 24', library_id: 'anime', title: '甲贺忍法帖',
  path: '/media/番剧/Basilisk/S01E24.strm', season_num: 1, episode_num: 24,
} as Media
const card: SeriesCard = { key: 'series:canonical', rep: episode, count: 24 }
const link = new URL(seriesCardLink(card), 'http://localhost')
check('preview opens its library', link.pathname === '/library/anime')
check('preview keeps server key', link.searchParams.get('series') === card.key)
check('preview carries stable ID with correct encoding', link.searchParams.get('media_id') === episode.id)

const favourite = new URL(favouriteMediaLink(episode), 'http://localhost')
check('favourites carry stable media ID too', favourite.searchParams.get('media_id') === episode.id)

const movie = { id: 'movie', library_id: 'movies', title: '电影', path: '/media/movies/movie.mkv' } as Media
check('movie links remain media detail links', seriesCardLink({ key: 'movie', rep: movie, count: 1 }) === '/media/movie')

const alternate = { ...movie, id: 'alternate' }
const grouped = { ...movie, versions: [movie, alternate] }
check('raw movie versions are not episodes', !hasDetailEpisodes(grouped, [movie, alternate]))
check('a representative version is not an episode', !hasDetailEpisodes(alternate, [grouped]))
check('separate episodes still appear', hasDetailEpisodes(movie, [episode]))
check('unnumbered series entries remain playable together', hasDetailEpisodes({ ...grouped, series_id: 'show' }, [movie, alternate]))
check('unnumbered episodes in a TV directory are retained', hasDetailEpisodes({ ...grouped, path: '/series/show/a.mkv' }, [movie, alternate]))

const resume = continueWatchingLink(episode.id)
check('resume plays the exact episode', resume.to === '/play/episode%20%26%2024')
check('resume returns to the home shelf', resume.state.from === '/')

const special = { ...episode, id: 'special', season_num: 0, episode_num: 1, path: '/series/S00E01.mkv' }
const first = { ...episode, id: 'first', episode_num: 1, path: '/series/S01E01.mkv' }
const later = { ...episode, id: 'later', season_num: 2, episode_num: 1, path: '/series/S02E01.mkv' }
const ordered = groupLibraryEpisodes([special, later, episode, first]).flatMap(group => group.episodes)
check('playback starts with regular episodes before season zero', ordered[0] === first && ordered[3] === special)
check('a specials-only series remains playable', groupLibraryEpisodes([special])[0].episodes[0] === special)

console.log('seriesNavigation tests passed')
