import type { Media } from '../types'
import { continueWatchingCard, type ResumeItem } from './continueWatching'

function check(name: string, condition: boolean) {
  if (!condition) throw new Error('continueWatching: ' + name)
}

function card(media: Partial<Media>, position: number, duration: number) {
  return continueWatchingCard({ media, position_ms: position * 60000, duration_ms: duration * 60000 } as ResumeItem)
}

const episode = {
  title: '嫁金钗', season_num: 1, episode_num: 3, episode_title: '风波再起',
  episode_still_url: 'still', poster_url: 'poster', backdrop_url: 'backdrop',
}
const show = card(episode, 22, 45)
check('season and episode badge', show.badge === '第 1 季 · 第 3 集')
check('episode title and remaining minutes', show.subtitle === '第 3 集 · 风波再起' && show.remaining === '剩余 23 分钟')
check('prefer the still over the series artwork', show.artwork.join() === 'still,backdrop,poster')
check('episode title is not duplicated', card({ ...episode, episode_title: '第03集 风波再起' }, 0, 0).subtitle === '第03集 风波再起')
check('specials and fractional episodes', card({ ...episode, season_num: 0, episode_fraction: 0.5 }, 0, 0).badge === '特别篇 · 第 3.5 集')
const movie = card({ width: 3840, height: 1600, duration_sec: 6300 }, 57, 0)
check('cropped 4K and fallback runtime', movie.badge === '4K' && movie.subtitle === '已播放 57 分钟 · 共 1 小时 45 分钟')
check('progress uses fallback runtime', movie.remaining === '剩余 48 分钟' && movie.percent === 57 / 105 * 100)
check('missing runtime never produces fake progress', !card({}, 5, 0).remaining && !card({}, 5, 0).percent)
check('clamp overruns', card({}, 80, 60).percent === 100 && !card({}, 80, 60).remaining)
check('avoid zero-minute countdown', card({}, 0.5, 1).remaining === '剩余不足 1 分钟')
check('ignore invalid values', card({}, -1, NaN).subtitle === '' && !card({}, Infinity, 60).percent)
console.log('continueWatching tests passed')
