import type { Media } from '../types/media'
import { mergeSearchPage, recentSearches, searchHasMore } from './headerSearch'

function check(name: string, condition: boolean) {
  if (!condition) throw new Error('headerSearch: ' + name)
}

const movie = { id: 'movie', title: '跨界任务 2', original_name: 'Mission Cross 2', path: '/movie.mkv' } as Media
const series = { id: 'episode', title: '跨界任务', path: '/series/show/S01E01.mkv', library_id: 'tv', season_num: 1, episode_num: 1 } as Media
const people = [{ id: 'movie', name: '跨界任务 2' }, { id: 'name & 2', name: '其他人物' }]
const query = ' 跨界任务 ２ '
const first = mergeSearchPage([], query, [series, movie], people)
check('exact media title outranks a person and partial series matches', first[0].kind === 'movie' && first[1].kind === 'person')
check('original titles match case-insensitively', mergeSearchPage([], 'mission cross 2', [movie], [])[0].exact)
check('a partial name does not become an exact match', !first[2].exact && !first[3].exact)
check('series uses the library deep link', first[2].kind === 'series' && first[2].to.startsWith('/library/tv?media_id=episode'))
check('person links are escaped', first[3].to === '/people/name%20%26%202')
const next = mergeSearchPage(first, query, [movie, series, { ...movie, id: 'new' }], people)
check('only append new rows, with separate media and person IDs', next.length === 5 && next[1].item.id === 'new')
check('people can have more pages than media', searchHasMore('all', 12, 12, 13) && searchHasMore('person', 12, 12, 13))
check('media filters ignore unrelated people pages', !searchHasMore('movie', 12, 12, 13))
check('do not stop early when the first page has no episodes', searchHasMore('series', 12, 13, 0))
check('recent searches are deduplicated and bounded', recentSearches([' Q ', 'q', '', null, '1', '2', '3', '4', '5', '6']).join(',') === 'Q,1,2,3,4,5')
check('corrupt history becomes empty', !recentSearches({}).length)
console.log('headerSearch tests passed')
