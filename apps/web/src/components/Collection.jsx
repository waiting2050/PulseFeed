import React, { useLayoutEffect, useState } from 'react'
import { useLocation, useNavigate, useSearchParams } from 'react-router-dom'
import ClipCover from './ClipCover.jsx'
import EmptyState from './EmptyState.jsx'
import ErrorBanner from './ErrorBanner.jsx'
import Icon from './Icon.jsx'
import useApi from '../hooks/useApi.js'
import { recall, remember } from '../lib/reading.js'
import { libraryKey, readLibrary, saveLibrary } from '../lib/library.js'
import { formatDuration, formatTime } from '../lib/format.js'

function Highlight({ title, query }) {
  const at = query ? title.indexOf(query) : -1
  if (at < 0) return title
  return <>{title.slice(0, at)}<mark>{query}</mark>{title.slice(at + query.length)}</>
}

export function ClipGrid({ clips, openClip, query }) {
  return (
    <div className="pf-grid pf-profile-grid">
      {clips.map((clip) => {
        const title = clip.title || '未命名内容'
        return (
          <button
            key={clip.clip_id}
            type="button"
            className="pf-profile-clip"
            onClick={() => openClip(clip)}
            aria-label={`查看作品：${title}`}
          >
            <ClipCover clipId={clip.clip_id} title={title} coverUrl={clip.cover_url}>
              {clip.duration_ms > 0 && <span className="pf-cover-badge">{formatDuration(clip.duration_ms)}</span>}
            </ClipCover>
            <span className="pf-profile-clip-title"><Highlight title={title} query={query} /></span>
            <span className="pf-collection-byline">
              {clip.creator?.nickname && <span>{clip.creator.nickname}</span>}
              {clip.published_at && <span>{formatTime(clip.published_at)}</span>}
            </span>
          </button>
        )
      })}
    </div>
  )
}

const empty = { likes: '还没有点赞的作品', saves: '还没有收藏的作品', history: '还没有播放记录', search: '没有找到相关作品' }

export function Collection({ kind, q, feedOwner, userId, days }) {
  const location = useLocation()
  const navigate = useNavigate()
  const key = libraryKey(feedOwner, location.key)
  const source = { kind, q, userId, days }
  const [saved] = useState(() => recall(key))
  const result = useApi(() => readLibrary(source), [key], { immediate: !saved, initialData: saved?.page })
  useLayoutEffect(() => {
    if (saved) window.scrollTo(0, saved.y)
  }, [saved])
  function openClip(clip) {
    saveLibrary(key, { source, page: result.data, y: window.scrollY })
    const from = location.pathname + location.search
    navigate('/clip/' + clip.clip_id + '?from=' + encodeURIComponent(from), { state: { key: location.key, feedOwner } })
  }
  const items = result.data?.items || []
  const cursor = result.data?.has_more && result.data.next_cursor
  const more = useApi(() => readLibrary(source, cursor), [key], { immediate: false })

  async function appendPage() {
    if (!cursor || more.loading) return
    const page = await more.retry()
    if (!page) return
    const rows = new Map(items.map(item => [item.clip_id, item]))
    for (const item of page.items) rows.set(item.clip_id, item)
    result.setData({ ...page, has_more: page.has_more && page.next_cursor !== cursor, items: [...rows.values()] })
  }

  if (result.loading) return <p role="status">正在加载作品…</p>
  if (result.error) return <ErrorBanner message={result.error} onRetry={result.retry} />
  return (
    <section className="pf-profile-clips">
      <div className="pf-results-head">
        <span>{kind === 'search' || kind === 'posts' ? '按发布时间排序' : '按最近操作排序'} · 已加载 {items.length} 条</span>
        <button type="button" disabled={more.loading} onClick={() => { remember(key, null); more.setError(''); result.retry() }}><Icon name="refresh" size={16} /> 刷新</button>
      </div>
      {items.length ? <ClipGrid clips={items} openClip={openClip} query={q} /> : kind === 'posts' ? (
        <EmptyState icon="play" title={userId ? '还没有公开作品' : '发布你的第一条作品'} actionLabel={userId ? undefined : '选择视频'} onAction={() => navigate('/publish')} />
      ) :
        <EmptyState title={empty[kind]} description={kind === 'search' ? '换个标题关键词试试。' : '新记录同步需要几秒，稍后可刷新查看。'} />}
      {more.error ? <ErrorBanner message={more.error} onRetry={appendPage} /> : cursor && (
        <button type="button" className="pf-ghost-btn pf-collection-more" disabled={more.loading} onClick={appendPage}>
          {more.loading ? '正在加载…' : '加载更多作品'}
        </button>
      )}
    </section>
  )
}

export function SearchPage({ feedOwner }) {
  const [params, setParams] = useSearchParams()
  const q = (params.get('q') || '').trim()
  const [text, setText] = useState(q)
  const historyKey = 'recent-search:' + feedOwner
  const [recent, setRecent] = useState(() => recall(historyKey) || [])
  const days = ['7', '30'].includes(params.get('days')) ? params.get('days') : undefined
  function search(value, period) {
    const next = [value, ...recent.filter(word => word !== value)].slice(0, 8)
    remember(historyKey, next)
    setParams(period ? { q: value, days: period } : { q: value })
  }
  const location = useLocation()
  return (
    <section className="pf-profile-page">
      <h1 className="pf-page-title">搜索作品</h1>
      <form role="search" className="pf-find" onSubmit={event => {
        event.preventDefault()
        if (text.trim()) search(text.trim(), days)
      }}>
        <Icon name="search" size={20} />
        <input type="search" aria-label="作品标题" maxLength={128} autoFocus={!q} placeholder="输入作品标题关键词" value={text} onChange={e => setText(e.target.value)} />
        <button type="submit" className="pf-primary-btn" disabled={!text.trim()}>搜索</button>
      </form>
      {!q && recent.length > 0 && (
        <section aria-label="最近搜索">
          <div className="pf-results-head">最近搜索
            <button type="button" onClick={() => { setRecent([]); remember(historyKey, null) }}>清空记录</button>
          </div>
          <div className="pf-search-options">
            {recent.map(word => <button key={word} type="button" onClick={() => search(word)}>{word}</button>)}
          </div>
        </section>
      )}
      {q && (
        <div role="group" className="pf-search-options" aria-label="按发布时间筛选">
          {[undefined, '7', '30'].map(period => (
            <button type="button" key={period || 'all'} aria-pressed={period === days}
              onClick={() => { if (period !== days) search(q, period) }}>
              {period ? '近 ' + period + ' 天' : '全部时间'}
            </button>
          ))}
        </div>
      )}
      {q && <Collection key={location.key} kind="search" days={days} q={q} feedOwner={feedOwner} />}
    </section>
  )
}
