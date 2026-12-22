import React, { useLayoutEffect, useRef, useState } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import ClipCover from './ClipCover.jsx'
import EmptyState from './EmptyState.jsx'
import ErrorBanner from './ErrorBanner.jsx'
import Icon from './Icon.jsx'
import useApi from '../hooks/useApi.js'
import { api } from '../lib/api.js'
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
            onClick={() => openClip(clip, clips.map(row => row.clip_id))}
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

export function Collection({ kind, q, openClip, refine }) {
  const result = useApi(() => api.collection(kind, q), [kind, q])
  const items = result.data?.items || []
  const cursor = result.data?.next_cursor
  const more = useApi(() => api.collection(kind, q, cursor), [kind, q], { immediate: false })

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
    if (keyboard) {
      focusAfter.current = { trigger, index: items.length }
    }
    result.setData({ ...page, items: [...rows.values()] })
  }

  if (result.loading) return <p role="status">正在加载作品…</p>
  if (result.error) return <ErrorBanner message={result.error} onRetry={result.retry} />
  return (
    <section ref={section} className="pf-profile-clips">
      <div className="pf-results-head">
        <span role="status" aria-atomic="true">{kind === 'search' ? '按发布时间排序' : '按最近操作排序'} · 已加载 {items.length} 条</span>
        <button type="button" disabled={more.loading} onClick={() => { more.setError(''); result.retry() }}><Icon name="refresh" size={16} /> 刷新</button>
      </div>
      {items.length ? <ClipGrid clips={items} openClip={openClip} query={q} /> :
        <EmptyState title={empty[kind]} actionLabel={refine ? '修改关键词' : undefined} onAction={refine} description={kind === 'search' ? '换个标题关键词试试。' : '新记录同步需要几秒，稍后可刷新查看。'} />}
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
  const navigate = useNavigate()
  const q = (params.get('q') || '').trim()
  const field = useRef(null)
  const [text, setText] = useState(q)
  const from = '/search?' + params.toString()
  return (
    <section className="pf-profile-page">
      <h1 className="pf-page-title">搜索作品</h1>
      <form role="search" className="pf-find" onSubmit={event => {
        event.preventDefault()
        if (text.trim()) setParams({ q: text.trim() })
      }}>
        <Icon name="search" size={20} />
        <input ref={field} type="search" aria-label="作品标题" maxLength={128} autoFocus placeholder="输入作品标题关键词" value={text} onChange={e => setText(e.target.value)} />
        <button type="submit" className="pf-primary-btn" disabled={!text.trim()}>搜索</button>
      </form>
      {!q && <p className="pf-page-hint">输入标题中的几个字，搜索公开作品。</p>}
      {q && <Collection key={q} kind="search" q={q} refine={() => {
        field.current.focus()
        field.current.select()
      }} openClip={(clip, queue) => navigate('/clip/' + clip.clip_id + '?from=' + encodeURIComponent(from), { state: { queue, feedOwner } })} />}
    </section>
  )
}
