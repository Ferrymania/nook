import { api, LONG_REQUEST_TIMEOUT } from './client'
import type { Media } from '../types'

export interface LibraryPerson {
  id: string
  name: string
  image_url?: string
}

export interface PersonWorks {
  person: LibraryPerson
  items: Media[]
  total: number
  page: number
  page_size: number
}

export const peopleAPI = {
  works: (id: string, page: number, signal: AbortSignal) =>
    api.get<PersonWorks>(`/people/${encodeURIComponent(id)}`, { params: { page }, signal, timeout: LONG_REQUEST_TIMEOUT })
      .then(response => response.data),
}
