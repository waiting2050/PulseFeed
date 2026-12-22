import React, { useLayoutEffect, useRef, useState } from 'react'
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

function ClipGrid({ clips, openClip, query, openerId, openerRef }) {
  return (
    <div className="pf-grid pf-profile-grid">
      {clips.map((clip) => {
        const title = clip.title || '未命名内容'
        return (
          <button
            key={clip.clip_id}
            ref={clip.clip_id === openerId ? openerRef : null}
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

export function Collection({ kind, q, feedOwner, userId, days, refine, onResetDays }) {
  const location = useLocation()
  const navigate = useNavigate()
  const key = libraryKey(feedOwner, location.key)
  const source = { kind, q, userId, days }
  const openerRef = useRef(null)
  const [saved] = useState(() => recall(key))
  const result = useApi(() => readLibrary(source), [key], { immediate: !saved, initialData: saved?.page })
  useLayoutEffect(() => {
    if (!saved) return
    openerRef.current?.focus({ preventScroll: true })
    window.scrollTo(0, saved.y)
  }, [saved])
  function openClip(clip) {
    saveLibrary(key, { source, page: result.data, openerId: clip.clip_id, y: window.scrollY })
    const from = location.pathname + location.search
    navigate('/clip/' + clip.clip_id + '?from=' + encodeURIComponent(from), { state: { key: location.key, feedOwner } })
  }
  const items = result.data?.items || []
  const cursor = result.data?.has_more && result.data.next_cursor
  const more = useApi(() => readLibrary(source, cursor), [key], { immediate: false })

  const section = useRef(null)
  const focusAfter = useRef(null)
  useLayoutEffect(() => {
    const pending = focusAfter.current
    if (!pending) return
    focusAfter.current = null
    if (document.activeElement !== document.body && document.activeElement !== pending.trigger) return
    const cards = section.current.querySelectorAll('.pf-profile-clip')
    const target = cards[pending.index] || section.current.querySelector('.pf-collection-more') || section.current.querySelector('.pf-results-head button')
    target?.focus()
  }, [result.data])

  async function appendPage(event) {
    const trigger = event.currentTarget
    const keyboard = event.detail === 0
    if (!cursor || more.loading) return
    const page = await more.retry()
    if (!page) return
    const rows = new Map(items.map(item => [item.clip_id, item]))
    for (const item of page.items) rows.set(item.clip_id, item)
    if (keyboard) focusAfter.current = { trigger, index: items.length }
    result.setData({ ...page, has_more: page.has_more && page.next_cursor !== cursor, items: [...rows.values()] })
  }

  async function refresh() {
    if (more.loading || result.loading) return
    more.setError('')
    const page = await result.retry()
    if (page) remember(key, null)
  }

  if (!result.data && result.loading) return <p role="status">正在加载作品…</p>
  if (!result.data && result.error) return <ErrorBanner message={result.error} onRetry={result.retry} />
  const order = kind === 'search' || kind === 'posts' ? '按发布时间排序' : '按最近操作排序'
  return (
    <section ref={section} className="pf-profile-clips">
      <div className="pf-results-head">
        <span role="status" aria-atomic="true">{result.loading ? '正在刷新…' : order + ' · 已加载 ' + items.length + ' 条'}</span>
        <button type="button" disabled={more.loading || result.loading} onClick={refresh}>
          <Icon name="refresh" size={16} /> 刷新
        </button>
      </div>
      {result.error && <ErrorBanner message={result.error} onRetry={refresh} />}
      {items.length ? (
        <ClipGrid clips={items} openClip={openClip} query={q} openerId={saved?.openerId} openerRef={openerRef} />
      ) : kind === 'posts' ? (
        <EmptyState icon="play" title={userId ? '还没有公开作品' : '发布你的第一条作品'} actionLabel={userId ? undefined : '选择视频'} onAction={() => navigate('/publish')} />
      ) : kind === 'search' && days ? (
        <EmptyState icon="search" title={'近 ' + days + ' 天没有匹配的作品'}
          description="保留关键词，试试更早发布的作品。" actionLabel="查看全部时间" onAction={onResetDays} />
      ) : (
        <EmptyState title={empty[kind]} actionLabel={refine ? '修改关键词' : undefined} onAction={refine} description={kind === 'search' ? '换个标题关键词试试。' : '新记录同步需要几秒，稍后可刷新查看。'} />
      )}
      {more.error && <ErrorBanner message={more.error} onRetry={appendPage} />}
      {cursor && !more.error && !result.error && (
        <button type="button" className="pf-ghost-btn pf-collection-more" disabled={more.loading || result.loading} onClick={appendPage}>
          {more.loading ? '正在加载…' : '加载更多作品'}
        </button>
      )}
    </section>
  )
}

export function SearchPage({ feedOwner }) {
  const [params, setParams] = useSearchParams()
  const q = (params.get('q') || '').trim()
  const field = useRef(null)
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
    <section className="pf-profile-page pf-search-page">
      <h1 className="pf-page-title">搜索作品</h1>
      <form role="search" className="pf-find" onSubmit={event => {
        event.preventDefault()
        if (text.trim()) search(text.trim(), days)
      }}>
        <Icon name="search" size={20} />
        <input ref={field} type="search" aria-label="作品标题" maxLength={128} autoFocus={!q} placeholder="输入作品标题关键词" value={text} onChange={event => {
          setText(event.target.value)
          if (q && !event.target.value) setParams({}, { replace: true })
        }} />
        <button type="submit" className="pf-primary-btn" disabled={!text.trim()}>搜索</button>
      </form>
      {!q && !recent.length && <p className="pf-search-hint">输入标题中的几个字，搜索后可按发布时间筛选。</p>}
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
      {q && <Collection key={location.key} kind="search" days={days} q={q} feedOwner={feedOwner} onResetDays={() => search(q)} refine={() => { field.current.focus(); field.current.select() }} />}
    </section>
  )
}
