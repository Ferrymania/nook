import { useCallback, useEffect, useState } from 'react'
import toast from 'react-hot-toast'

import type { QueueKind, QueuePage } from '../hooks/queueRefresh'
import { useQueuePage } from '../hooks/useQueuePage'

/** 复制文本到剪贴板并提示（Strm/Scraper 队列页共用）。 */
export function copyToClipboard(text: string, label: string) {
  navigator.clipboard.writeText(text)
  toast.success(`已复制${label}`)
}

interface TaskPage extends QueuePage {
  tasks: (QueuePage['tasks'][number] & { id: string })[]
}
type TaskList<T> = (status: string | undefined, q: string | undefined, page: number, pageSize: number, signal: AbortSignal) => Promise<T>

/** 搜索、分页与勾选共用一个范围，批量操作只能作用于当前可见行。 */
export function useTaskQueue<T extends TaskPage>(kind: QueueKind, filter: string, list: TaskList<T>) {
  const [search, setSearch] = useState('')
  const [query, setQuery] = useState('')
  const [page, setPage] = useState(1)
  const [checked, setChecked] = useState<Set<string>>(new Set())
  const term = search.trim()
  const pending = term !== query

  useEffect(() => {
    if (!pending) return
    const timer = window.setTimeout(() => {
      setQuery(term)
      setPage(1)
    }, 250)
    return () => window.clearTimeout(timer)
  }, [pending, term])

  const load = useCallback((signal: AbortSignal) => (
    list(filter === 'all' ? undefined : filter, query || undefined, page, 50, signal)
  ), [list, filter, query, page])
  const result = useQueuePage(kind, load, page, setPage)
  const snapshot = pending ? null : result.snapshot
  const visibleIds = snapshot?.tasks.map(task => task.id) ?? []
  const selectedIds = new Set(visibleIds.filter(id => checked.has(id)))

  // 切换查询时立即清空；后台刷新只保留仍在本页的勾选项。
  useEffect(() => {
    setChecked(prev => {
      if (!prev.size) return prev
      const next = new Set(snapshot?.tasks.filter(task => prev.has(task.id)).map(task => task.id))
      return next.size === prev.size ? prev : next
    })
  }, [snapshot])

  const allCurrentChecked = visibleIds.length > 0 && visibleIds.length === selectedIds.size
  const clearSelection = () => setChecked(new Set())
  const toggleSelectAll = () => setChecked(new Set(allCurrentChecked ? [] : visibleIds))
  const toggleSelectRow = (id: string) => {
    setChecked(prev => {
      const next = new Set(prev)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  }

  return {
    ...result, snapshot, loading: pending || result.loading, search, setSearch, page, setPage,
    selectedIds, clearSelection, allCurrentChecked, toggleSelectAll, toggleSelectRow,
  }
}
